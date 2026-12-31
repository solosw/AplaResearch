package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

type profile struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type params struct {
	Kind, ID, Folder, Window, Text, Region, Instance string
	Action, Value, Draft, Token                      string
	AutoApprove                                      bool
	Agent                                            profile
	Agents                                           []profile
	Skills                                           []string
	References                                       []string
	Images                                           []imageAttachment
	imagesChecked                                    bool
	NativePrompt                                     bool `json:"-"`
	After                                            int
	Thread                                           string
	Revision, Offset, QueueID                        int
	Archived                                         bool
	Before                                           int64
	Refresh                                          bool
}

const configFile = "agents.json"

var defaultAgent = profile{"SolCode", "solcode", []string{"--acp"}}

func (p profile) matches(other profile) bool {
	return p.Name == other.Name && p.Command == other.Command && slices.Equal(p.Args, other.Args)
}

func (p profile) executable() (string, error) {
	path, err := agentPath(p.Command)
	if err != nil && p.matches(defaultAgent) {
		return solCodePath()
	}
	return path, err
}

func profiles() ([]profile, error) {
	data, err := os.ReadFile(configFile)
	if os.IsNotExist(err) {
		return []profile{defaultAgent}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []profile
	if json.Unmarshal(data, &list) != nil || len(list) == 0 {
		return nil, errors.New("Agent 配置文件无效。请备份并修复插件数据目录中的 agents.json，或移走该文件后重新打开设置以恢复预设。")
	}
	// Older versions saved all four presets when adding a custom agent.
	// Only drop unedited presets from that exact layout.
	if len(list) >= 4 && list[0].Name == "Claude Code" && list[1].Name == "Codex" && list[2].Name == "Gemini CLI" && list[3].Name == "OpenCode" {
		updated := []profile{list[3]}
		for i, preset := range []profile{{"Claude Code", "claude-agent-acp", nil}, {"Codex", "codex-acp", nil}, {"Gemini CLI", "gemini", []string{"--acp"}}} {
			if !list[i].matches(preset) {
				updated = append(updated, list[i])
			}
		}
		list = append(updated, list[4:]...)
	}
	// Preserve names used by history. Only migrate the exact built-in profile,
	// and reuse an existing SolCode profile without changing its command.
	if list[0].matches(profile{"OpenCode", "opencode", []string{"acp"}}) {
		list[0] = defaultAgent
		for i := 1; i < len(list); i++ {
			if list[i].Name == defaultAgent.Name {
				list[0] = list[i]
				list = slices.Delete(list, i, i+1)
				break
			}
		}
	}
	return list, nil
}

func saveProfile(p profile) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Command = strings.TrimSpace(p.Command)
	for _, arg := range p.Args {
		if strings.TrimSpace(arg) == "-- acp" {
			return errors.New("请使用 --acp，横线与 acp 之间不要留空格")
		}
	}
	if credential.MatchString(p.Name) || credential.MatchString(p.Command) || credential.MatchString(strings.Join(p.Args, " ")) {
		return errors.New("配置中不能包含密码或密钥，请使用 Agent 自身的登录工具")
	}
	if p.Name == "" || len(p.Name) > 120 || p.Command == "" || (!filepath.IsAbs(p.Command) && (strings.ContainsAny(p.Command, "/\\:") || p.Command == "." || p.Command == "..")) {
		return errors.New("请填写 Agent 名称和程序绝对路径或命令名")
	}
	return updateProfiles(func(list []profile) ([]profile, error) {
		for i := range list {
			if list[i].Name == p.Name {
				list[i] = p
				return list, nil
			}
		}
		return append(list, p), nil
	})
}

func deleteProfiles(targets []profile) error {
	if len(targets) == 0 {
		return errors.New("请选择要删除的 Agent 配置")
	}
	return updateProfiles(func(list []profile) ([]profile, error) {
		// Only remove the exact profiles shown in the confirmation dialog.
		pending := make(map[string]profile, len(targets))
		for _, target := range targets {
			if target.Name == defaultAgent.Name {
				return nil, errors.New("默认 Agent 不可删除")
			}
			if _, exists := pending[target.Name]; exists || target.Name == "" {
				return nil, errors.New("删除列表无效")
			}
			pending[target.Name] = target
		}
		kept := list[:0]
		for _, p := range list {
			if target, ok := pending[p.Name]; ok && p.matches(target) {
				delete(pending, p.Name)
			} else {
				kept = append(kept, p)
			}
		}
		if len(pending) != 0 {
			return nil, errors.New("Agent 配置已变更，请重新打开设置后再试")
		}
		if len(kept) == 0 {
			kept = []profile{defaultAgent}
		}
		return kept, nil
	})
}

func updateProfiles(update func([]profile) ([]profile, error)) error {
	// The open file holds an OS lock across the entire read-modify-write.
	lock, err := os.OpenFile("agents.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = lockFile(lock); err != nil {
		return errors.New("另一个窗口正在修改配置，请稍后保存")
	}
	list, err := profiles()
	if err != nil {
		return err
	}
	list, err = update(list)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > 64<<10 {
		return errors.New("Agent 配置超过 64 KiB")
	}
	return writePrivate(configFile, data)
}

func writePrivate(name string, data []byte) error {
	f, err := os.CreateTemp(".", ".acp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), name)
}

// Resolve only against the same absolute directories used to launch Agents.
// A settings check must never run the program or consult the ambient PATH.
func agentPath(program string) (string, error) {
	paths := []string{program}
	if !filepath.IsAbs(program) {
		if program == "" || program == "." || program == ".." || strings.ContainsAny(program, "/\\:") {
			return "", errors.New("请在 Agent 设置中填写启动程序的绝对路径或命令名，参数另填。")
		}
		if runtime.GOOS == "windows" && filepath.Ext(program) == "" {
			program += ".exe"
		}
		env := agentEnv("")
		paths = nil
		for _, dir := range filepath.SplitList(strings.TrimPrefix(env[len(env)-1], "PATH=")) {
			if filepath.IsAbs(dir) {
				paths = append(paths, filepath.Join(dir, program))
			}
		}
	}
	unusable := false
	for _, path := range paths {
		resolved, err := exec.LookPath(path)
		if err == nil {
			if info, err := os.Stat(resolved); err == nil && info.Mode().IsRegular() {
				return resolved, nil
			}
			unusable = true
		} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, exec.ErrNotFound) {
			unusable = true
		}
	}
	if unusable {
		return "", errors.New("启动程序不可执行。请在当前内核主机检查文件类型和执行权限，或在 Agent 设置中更换程序。")
	}
	return "", errors.New("未找到启动程序。请在当前内核主机安装 Agent，或在 Agent 设置中填写可执行文件的绝对路径。")
}

func configuredAgent(name string) (profile, string, error) {
	list, err := profiles()
	if err != nil {
		return profile{}, "", err
	}
	for _, a := range list {
		if name != "" && a.Name == name {
			path, err := a.executable()
			return a, path, err
		}
	}
	return profile{}, "", errors.New("未找到 Agent 配置。请在 Agent 设置中新建配置，或选择已保存的 Agent。")
}

// One chat owns one active session. The cursor acknowledges events only after
// the page received them, so retrying a failed poll never loses a chunk.
type chat struct {
	worker    *pluginworker.Worker
	workspace string
	mu        sync.Mutex
	running   *session
}
type session struct {
	thread       string
	agentID      string
	changes      *changeSnapshot
	stopTracking func()
	revision     int
	log          *turnLog
	negotiating  *turnLog
	pendingUsage contextUsage
	usageTimer   *time.Timer
	sent         bool
	profile      profile
	actions      chan agentAction
	cancel       context.CancelFunc
	exited       chan struct{}
	events       []event
	base, bytes  int
	delivered    int
	busy, dead   bool
	ended        time.Time
	stopping     bool
	queue        []params
	queueFrom    int // first revision in the current uninterrupted chain of prompts
	lastQueueID  int
	changed      chan struct{}
}

func (c *chat) close() {
	c.mu.Lock()
	s := c.running
	c.running = nil
	if s != nil {
		s.queue = nil
	}
	c.mu.Unlock()
	if s != nil {
		s.cancel()
		<-s.exited
	}
}

func (s *session) endNegotiation() {
	if s.negotiating != nil {
		s.negotiating.close()
		s.negotiating = nil
	}
}

// A suspended document cannot acknowledge events. Never rewrite a batch
// already offered to it: the response may still be in flight or retried.
// History is independent of this bounded live preview. Keep permissions,
// handshake, configuration and completion events intact.
func (s *session) compact() {
	start := s.delivered - s.base
	// Usage, configuration and slash commands are snapshots. Retain only
	// the latest unoffered snapshot of each type.
	latest := map[string]int{}
	for i := start; i < len(s.events); i++ {
		switch kind := s.events[i].Kind; kind {
		case "usage", "config", "commands":
			latest[kind] = i
		}
	}
	kept := s.events[:start]
	omitted := false
	for i := start; i < len(s.events); i++ {
		e := s.events[i]
		if latest[e.Kind] > i {
			continue
		}
		switch e.Kind {
		case "text", "thought", "tool", "plan", "subagent", "media":
			if !omitted {
				kept = append(kept, event{Kind: "notice", Text: "后台输出过多，部分实时内容已省略。回复结束后可从历史记录查看已保存的消息。"})
				omitted = true
			}
		default:
			kept = append(kept, e)
		}
	}
	clear(s.events[len(kept):])
	s.events = kept
	s.bytes = 0
	for _, e := range kept {
		s.bytes += eventSize(e)
	}
}

func (s *session) add(e event) {
	if s.dead {
		return
	}
	size := eventSize(e)
	if s.bytes+size > 4<<20 || len(s.events) >= 32768 {
		s.compact()
	}
	if size > 128<<10 || s.bytes+size > 4<<20 || len(s.events) >= 32768 {
		e = event{Kind: "error", Text: "Agent 输出过大，已断开连接，请新建对话。"}
		s.dead = true
		s.cancel()
	}
	if s.log == nil && e.Kind == "usage" {
		s.pendingUsage.update(e)
	}
	if s.log != nil {
		if err := s.log.record(e); err != nil {
			e = event{Kind: "error", Text: "对话记录写入失败，已断开连接。请检查磁盘空间与权限。"}
			s.dead = true
			s.cancel()
		}
		if e.Kind == "done" || e.Kind == "error" {
			if s.changes != nil {
				s.stopTracking()
				if err := s.changes.finish(); err != nil {
					warning := event{Kind: "config_error", Text: "本轮文件变更对比失败。"}
					s.events = append(s.events, warning)
					s.bytes += eventSize(warning)
				}
				s.changes = nil
			}
			s.log.close()
			s.log = nil
		}
	}
	if e.Kind == "done" || e.Kind == "error" || s.log == nil && (e.Kind == "ready" || e.configured) {
		if e.Kind == "error" || s.stopping || e.Kind == "done" && e.Text != "end_turn" {
			s.queue, s.queueFrom = nil, 0
		}
		s.endNegotiation()
		s.busy, s.stopping = false, false
	}
	// Avoid spending the event budget on individual streamed tokens while
	// the page is asleep. Do not change events already seen by a poll.
	n := len(s.events)
	if (e.Kind == "text" || e.Kind == "thought") && s.base+n > s.delivered && s.events[n-1].Kind == e.Kind && len(s.events[n-1].Text)+len(e.Text) <= 1024 {
		last := &s.events[n-1]
		s.bytes -= eventSize(*last)
		last.Text += e.Text
		s.bytes += eventSize(*last)
		return
	}
	e.image = nil
	s.events = append(s.events, e)
	s.bytes += eventSize(e)
	close(s.changed)
	s.changed = make(chan struct{})
}

func eventSize(e event) int { b, _ := json.Marshal(e); return len(b) + 1 }

func (c *chat) submit(p params) (any, error) {
	if strings.TrimSpace(p.Text) == "" || len(p.Text) > 96<<10 {
		return nil, errors.New("请输入 96 KiB 以内的消息")
	}
	return c.start(p, false)
}

// Connecting for the option picker must not create or advance history.
func (c *chat) start(p params, connect bool) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p.QueueID = 0
	return c.startLocked(p, connect)
}

func (c *chat) startLocked(p params, connect bool) (any, error) {
	s := c.running
	if connect && (s != nil || p.After != 0 || p.Thread == "" && p.Revision != 0) {
		return nil, errors.New("请重新打开对话后连接 Agent")
	}
	var cmd *exec.Cmd
	var ctx context.Context
	var cfg extensionConfig
	if s == nil {
		chosen, path, err := configuredAgent(p.Agent.Name)
		if err != nil {
			return nil, err
		}
		cfg, err = loadExtensions(c.workspace, chosen.Name)
		if err != nil {
			return nil, err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(context.Background())
		cmd = exec.CommandContext(ctx, path, chosen.Args...)
		cmd.Dir = c.workspace
		cmd.Env = agentEnv(filepath.Dir(path))
		s = &session{profile: chosen, actions: make(chan agentAction, 16), cancel: cancel, exited: make(chan struct{}), changed: make(chan struct{})}
	} else {
		if s.busy {
			return nil, errors.New("请等待当前回复结束")
		}
		if s.dead || s.profile.Name != p.Agent.Name || !s.validCursor(p) {
			return nil, errors.New("对话已更新，请重新打开历史记录")
		}
		p.Thread, p.Revision = s.thread, s.revision
	}
	resume := &agentResume{}
	if connect && p.Thread != "" {
		guard, prior, err := prepareTurn(c.workspace, p, true)
		if err != nil {
			s.cancel()
			return nil, err
		}
		s.thread, s.revision, s.negotiating = p.Thread, p.Revision, guard
		resume = prior
	} else if !connect {
		log, prior, err := beginTurn(c.workspace, p)
		if err != nil {
			if cmd != nil {
				s.cancel()
			}
			return nil, err
		}
		resume = prior
		p.imagesChecked = true // beginTurn verified the exact payload stored in history.
		s.thread, s.revision, s.log = log.id, log.revision, log
		s.sent = true
		if p.QueueID == 0 {
			s.queueFrom = s.revision
		}
		log.usage, s.pendingUsage = s.pendingUsage, contextUsage{}
		s.changes, err = beginChanges(c.workspace, log.id, log.revision)
		if err != nil {
			s.add(event{Kind: "config_error", Text: "本轮无法建立文件快照，变更列表将不可用。"})
		} else {
			s.stopTracking = trackChanges(s.changes, 3*time.Second)
		}
		if cmd == nil && s.agentID != prior.SessionID {
			s.saveSession(s.agentID)
		}
	}
	s.busy = true
	if cmd != nil {
		c.running = s
		resume.Servers, resume.SystemPrompt, resume.Override = cfg.servers(), cfg.systemPrompt(c.workspace), cfg.Override
		resume.OnSession = func(id string) { c.mu.Lock(); defer c.mu.Unlock(); s.saveSession(id) }
		go c.run(ctx, s, cmd, resume)
	}
	if connect {
		return map[string]int{"after": 0}, nil
	}
	select {
	case s.actions <- agentAction{Kind: "prompt", Text: p.Text, Prompt: &p}:
		if p.QueueID != 0 {
			// The page already has the text and references. Only return the
			// committed turn identity and image handles, never the payload.
			s.add(event{Kind: "queued", QueueID: p.QueueID, Revision: s.revision, sentAttachments: sentAttachments{Images: s.log.images}})
			return true, nil
		}
		return map[string]any{"thread": s.thread, "revision": s.revision, "after": p.After, "title": s.log.title, "images": s.log.images}, nil
	default:
		s.add(event{Kind: "error", Text: "请求繁忙，请稍后重试"})
		return nil, errors.New("请求繁忙，请稍后重试")
	}
}

// Queue writes and end_turn run under the same lock. If the last prompt
// finishes while the RPC is in transit, start immediately on that session.
// An explicit send, cancellation, failure or reconnect ends the old chain.
func (c *chat) changeQueue(p params) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.running
	if s == nil || s.dead || s.stopping || s.queueFrom == 0 || p.Thread != s.thread || p.Revision < s.queueFrom || p.Revision > s.revision || p.QueueID <= 0 {
		return nil, errors.New("对话已更新或队列已暂停，请确认待发送消息")
	}
	if p.Action == "remove" {
		for i, q := range s.queue {
			if q.QueueID == p.QueueID {
				s.queue = slices.Delete(s.queue, i, i+1)
				return true, nil
			}
		}
		return nil, errors.New("消息已开始发送或已移除")
	}
	if p.Action != "add" || p.Agent.Name != s.profile.Name || p.QueueID <= s.lastQueueID {
		return nil, errors.New("请勿重复加入队列")
	}
	if len(s.queue) >= 16 || strings.TrimSpace(p.Text) == "" || len(p.Text) > 96<<10 {
		return nil, errors.New("队列最多 16 条，每条消息正文须在 96 KiB 以内")
	}
	s.lastQueueID = p.QueueID
	s.queue = append(s.queue, params{QueueID: p.QueueID, Text: p.Text, Skills: p.Skills, References: p.References, Images: p.Images, AutoApprove: p.AutoApprove})
	c.advanceQueue(s)
	return true, nil
}

// Only the session worker advances the queue. Polls can be suspended or
// repeated without sending prompts. No additional worker or timer is needed.
func (c *chat) advanceQueue(s *session) {
	if s.busy || s.dead || len(s.queue) == 0 || c.worker != nil && c.worker.Context().Err() != nil {
		return
	}
	p := s.queue[0]
	s.queue = slices.Delete(s.queue, 0, 1)
	p.Thread, p.Revision, p.Agent, p.After = s.thread, s.revision, s.profile, s.base+len(s.events)
	if _, err := c.startLocked(p, false); err != nil {
		s.queue, s.queueFrom = nil, 0
		s.add(event{Kind: "config_error", Text: "队列已暂停。" + err.Error()})
	}
}

func (s *session) saveSession(id string) {
	if id == "" || archiveText(id) != id || len(id) > 4096 {
		return
	}
	s.agentID = id
	if s.log != nil {
		if _, err := s.log.db.Exec("UPDATE chats SET session=? WHERE id=?", id, s.thread); err != nil {
			s.add(event{Kind: "config_error", Text: "无法保存 Agent 会话标识，历史记录只能用文字恢复。"})
		}
	}
}

func (s *session) validCursor(p params) bool {
	if p.Thread != "" && (s.thread != p.Thread || s.revision != p.Revision) || p.After < s.base || p.After > s.base+len(s.events) {
		return false
	}
	// Agents can post capability notifications after the response to a request.
	for _, e := range s.events[p.After-s.base:] {
		switch e.Kind {
		case "commands", "config", "usage":
		default:
			return false
		}
	}
	return true
}

func (c *chat) configure(p params) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.running
	if s == nil || s.dead || s.busy || !s.validCursor(p) || s.thread != p.Thread || p.ID == "" {
		return nil, errors.New("请连接 Agent 并等待当前操作完成")
	}
	if s.thread != "" {
		p.Agent = s.profile
		guard, _, err := prepareTurn(c.workspace, p, true)
		if err != nil {
			return nil, err
		}
		s.negotiating = guard
	}
	select {
	case s.actions <- agentAction{Kind: "configure", ID: p.ID, Text: p.Value}:
		s.busy = true
		s.queueFrom = 0
		return true, nil
	default:
		s.endNegotiation()
		return nil, errors.New("请求繁忙，请稍后重试")
	}
}

func (c *chat) run(ctx context.Context, s *session, cmd *exec.Cmd, resume *agentResume) {
	defer close(s.exited)
	defer s.cancel()
	// Some peers report final usage after session/prompt returns. Coalesce
	// those updates too, but never write for a connection that only negotiated.
	flushUsage := func() {
		if !s.sent || s.pendingUsage.size == 0 {
			return
		}
		if db, err := historyDB(c.workspace); err == nil {
			s.pendingUsage.save(db, s.thread, s.revision)
			db.Close()
		}
		s.pendingUsage = contextUsage{}
	}
	if c.worker != nil {
		resume.OnProcess = c.worker.SetChild
		resume.OnExit = c.worker.ChildDone
	}
	emit := func(e event) {
		c.mu.Lock()
		defer c.mu.Unlock()
		s.add(e)
		if e.Kind == "done" && c.running == s && ctx.Err() == nil {
			c.advanceQueue(s)
		}
		if s.sent && s.pendingUsage.size > 0 && s.usageTimer == nil {
			s.usageTimer = time.AfterFunc(time.Second, func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				s.usageTimer = nil
				flushUsage()
			})
		}
		if log := s.log; log != nil && log.buffered.Len() > 0 && log.timer == nil {
			log.timer = time.AfterFunc(300*time.Millisecond, func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				if s.log != log {
					return
				}
				log.timer = nil
				if err := log.flush(); err != nil {
					s.cancel()
					s.add(event{Kind: "error", Text: "保存回复失败"})
				}
			})
		}
	}
	var err error
	if s.profile.matches(defaultAgent) {
		err = ensureSolCode(ctx, cmd.Path, func(text string) { emit(event{Kind: "install", Text: text}) })
		if err == nil {
			emit(event{Kind: "install", Text: "正在连接 SolCode…"})
		}
	}
	if err == nil && solCodeACP(s.profile) {
		var gateway *runningGateway
		gateway, err = startGateway(cmd)
		if gateway != nil {
			defer gateway.Close()
		}
	}
	if err == nil {
		err = runAgent(ctx, cmd, s.actions, emit, resume)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.log != nil || err != nil && ctx.Err() == nil {
		msg := "回复中断"
		if err != nil {
			msg = err.Error()
		}
		s.add(event{Kind: "error", Text: msg})
	}
	s.endNegotiation()
	if s.usageTimer != nil {
		s.usageTimer.Stop()
	}
	flushUsage()
	s.ended = time.Now()
	s.dead = true
}

func (c *chat) poll(ctx context.Context, after int) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.running
	if s == nil || after < s.base || after > s.base+len(s.events) {
		return nil, errors.New("会话已失效，请新建对话")
	}
	n := after - s.base
	for _, e := range s.events[:n] {
		s.bytes -= eventSize(e)
	}
	if n == len(s.events) {
		// A zero-length tail still pins the whole backlog after acknowledgement.
		s.events = nil
	} else {
		clear(s.events[:n])
		s.events = s.events[n:]
	}
	s.base = after
	s.delivered = max(s.delivered, after)
	if len(s.events) == 0 && s.busy {
		changed := s.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		case <-time.After(2 * time.Second):
		}
		c.mu.Lock()
		if c.running != s || s.base != after {
			return nil, errors.New("会话已切换")
		}
	}
	n = 0
	size := 0
	for _, e := range s.events {
		size += eventSize(e)
		if size > 256<<10 {
			break
		}
		n++
	}
	s.delivered = max(s.delivered, after+n)
	return map[string]any{"events": append([]event{}, s.events[:n]...), "after": after + n, "busy": s.busy || n < len(s.events), "stopping": s.stopping, "dead": s.dead}, nil
}

func (c *chat) call(ctx context.Context, method string, p params) (any, error) {
	switch method {
	case "chat.gatewayModels":
		return gatewayModels(ctx, c.workspace, p)
	case "chat.gateway", "chat.saveGateway":
		return gatewaySettings(c.workspace, p, method == "chat.saveGateway")
	case "chat.extensions", "chat.saveExtensions":
		return extensions(c.workspace, p, method == "chat.saveExtensions")
	case "chat.references":
		return listReferences(c.workspace, p)
	case "chat.reviewChange":
		return reviewChange(c.workspace, p)
	case "chat.changes":
		if p.Kind == "conversation" {
			return conversationChanges(c.workspace, p)
		}
		return readChanges(c.workspace, p)
	case "chat.info", "chat.save", "chat.deleteAgents":
		if method == "chat.deleteAgents" {
			if p.Folder != c.workspace || c.workspace == "" {
				return nil, errors.New("工作区不匹配")
			}
			if err := deleteProfiles(p.Agents); err != nil {
				return nil, err
			}
		} else if method == "chat.save" {
			if err := saveProfile(p.Agent); err != nil {
				return nil, err
			}
		}
		list, err := profiles()
		if err != nil {
			return nil, err
		}
		// Keep machine-specific diagnostics out of agents.json.
		type checkedProfile struct {
			profile
			Problem string `json:"problem,omitempty"`
			Managed bool   `json:"managed,omitempty"`
			Builtin bool   `json:"builtin,omitempty"`
		}
		agents := make([]checkedProfile, len(list))
		var preferred string
		for i, a := range list {
			agents[i].profile = a
			agents[i].Managed = a.matches(defaultAgent)
			agents[i].Builtin = a.Name == defaultAgent.Name
			if _, err := a.executable(); err != nil {
				agents[i].Problem = err.Error()
			} else if preferred == "" {
				preferred = a.Name
			}
		}
		return map[string]any{"agents": agents, "preferred": preferred, "workspace": c.workspace}, nil
	case "chat.connect":
		return c.start(p, true)
	case "chat.configure":
		return c.configure(p)
	case "chat.queue":
		return c.changeQueue(p)
	case "chat.send":
		return c.submit(p)
	case "chat.action":
		return changeChat(c.workspace, p)
	case "chat.state":
		return chatState(c.workspace, p.ID)
	case "chat.history":
		return listChats(c.workspace, p.Offset, 21, p.Archived)
	case "chat.read":
		return readChat(c.workspace, p.Thread, p.Before)
	case "chat.media":
		return readMedia(c.workspace, p.Thread, p.ID)
	case "chat.ping":
		c.mu.Lock()
		defer c.mu.Unlock()
		s := c.running
		// Offer the last batch before dropping the lease. A suspended page
		// must not keep a dead worker alive indefinitely.
		return s != nil && (!s.dead || s.delivered < s.base+len(s.events) && time.Since(s.ended) < workerIdle), nil
	case "chat.poll":
		return c.poll(ctx, p.After)
	case "chat.reset":
		c.close()
		return true, nil
	case "chat.cancel", "chat.permission":
		c.mu.Lock()
		defer c.mu.Unlock()
		s := c.running
		if s == nil || s.dead || !s.busy || s.log == nil || s.thread != p.Thread || s.revision != p.Revision {
			return nil, errors.New("当前没有进行中的请求")
		}
		if s.stopping {
			if method == "chat.cancel" {
				return true, nil
			}
			return nil, errors.New("本轮正在取消")
		}
		select {
		case s.actions <- agentAction{Kind: strings.TrimPrefix(method, "chat."), ID: p.ID, Text: p.Text}:
			s.stopping = method == "chat.cancel"
			if s.stopping {
				s.queue, s.queueFrom = nil, 0
			}
			return true, nil
		default:
			return nil, errors.New("请求繁忙，请稍后重试")
		}
	}
	return nil, errors.New("未知的对话方法")
}

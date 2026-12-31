package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type planEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
}

type event struct {
	sentAttachments
	Media      *mediaItem `json:"media,omitempty"`
	image      []byte     // Only between ACP decoding and the SQLite transaction.
	ParentID   string     `json:"parentId,omitempty"`
	configured bool
	QueueID    int             `json:"queueId,omitempty"`
	Revision   int             `json:"revision,omitempty"`
	Detail     string          `json:"detail,omitempty"`
	Entries    []planEntry     `json:"entries,omitempty"`
	Config     []sessionOption `json:"config,omitempty"`
	Commands   []slashCommand  `json:"commands,omitempty"`
	Used       int64           `json:"used"`
	Size       int64           `json:"size,omitempty"`
	Kind       string          `json:"kind"`
	Text       string          `json:"text,omitempty"`
	ID         string          `json:"id,omitempty"`
	Status     string          `json:"status,omitempty"`
	Options    []option        `json:"options,omitempty"`
}

type option struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type agentAction struct {
	Kind, Text, ID string
	Prompt         *params
}

type agentResume struct {
	SessionID    string
	Context      string
	OnProcess    func(int)
	OnExit       func(int, error)
	OnSession    func(string)
	Servers      []map[string]any
	SystemPrompt string
	Override     bool
}

// Retain only a bounded first line of diagnostics. Never log stderr or expose
// command arguments from usage output in a saved transcript.
type startupLine struct{ buf []byte }

func (line *startupLine) Write(p []byte) (int, error) {
	if len(line.buf) < 512 {
		line.buf = append(line.buf, p[:min(512-len(line.buf), len(p))]...)
	}
	return len(p), nil
}

type acpMessage struct {
	RequestParams json.RawMessage `json:"-"`
	JSONRPC       string
	ID            json.RawMessage
	Method        string
	Params        struct {
		SessionID string
		Update    sessionUpdate
		ToolCall  sessionUpdate
		Options   []struct{ OptionID, Name, Kind string }
	}
	Result *struct {
		sessionConfig
		ProtocolVersion       int
		AgentInfo             struct{ Name string }
		AgentCapabilities     agentCapabilities
		SessionID, StopReason string
	}
	Error *struct{ Message string }
}

const maxAgentLine = 16 << 20

// Keep the reader small across turns. Only a line spanning multiple reads
// needs temporary storage. Its final fragment may arrive with the exit error.
func readAgentLine(r *bufio.Reader) ([]byte, error) {
	var large bytes.Buffer
	for {
		part, err := r.ReadSlice('\n')
		// Match Scanner's limit, which includes the newline when present.
		n := large.Len() + len(part)
		if n > maxAgentLine || n == maxAgentLine && err != nil {
			return nil, bufio.ErrTooLong
		}
		if err == bufio.ErrBufferFull {
			large.Write(part)
			continue
		}
		if large.Len() != 0 {
			large.Write(part)
			part = large.Bytes()
		}
		_, line, _ := bufio.ScanLines(part, true)
		return line, err
	}
}

// runAgent owns the process. Keep both pipes off the session loop so a blocked
// write (including a large prompt) cannot prevent cancellation or shutdown.
func runAgent(ctx context.Context, cmd *exec.Cmd, actions <-chan agentAction, emit func(event), resume *agentResume) error {
	cwd, err := filepath.Abs(cmd.Dir)
	if err != nil {
		return err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer stdin.Close()
	// Let os/exec drain stdout before Wait returns, even on an immediate exit.
	// Bound the drain if a descendant inherited the agent's output descriptor.
	stdout, output := io.Pipe()

	cmd.Stdout = output
	var diagnostic startupLine
	if cmd.Stderr == nil {
		cmd.Stderr = &diagnostic
	}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = time.Second
	}
	if err := cmd.Start(); err != nil {
		stdout.Close()
		output.Close()
		return fmt.Errorf("Agent 启动失败（%w）。请检查当前内核主机上的程序格式、执行权限和所需解释器。", err)
	}
	if resume != nil && resume.OnProcess != nil {
		resume.OnProcess(cmd.Process.Pid)
	}
	var workers sync.WaitGroup
	workers.Go(func() {
		err := cmd.Wait()
		if resume != nil && resume.OnExit != nil {
			resume.OnExit(cmd.Process.Pid, err)
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		hint := ""
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 2 {
			hint = "，请检查启动参数（例如 --acp 中间没有空格）"
			first, _, _ := strings.Cut(string(diagnostic.buf), "\n")
			if strings.HasPrefix(first, "flag provided but not defined:") || strings.HasPrefix(first, "unknown option") {
				hint += " · " + archiveText(strings.TrimSpace(first))
			}
		}
		output.CloseWithError(fmt.Errorf("Agent 已退出: %w%s", err, hint))
	})
	stop := make(chan struct{})
	defer func() {
		close(stop)
		stdout.Close()
		_ = cmd.Process.Kill()
		workers.Wait()
	}()

	incoming := make(chan acpMessage)
	outgoing := make(chan map[string]any, 32)
	failures := make(chan error, 2)
	workers.Go(func() {
		reader := bufio.NewReader(stdout)
		var readErr error
		for readErr == nil {
			var line []byte
			line, readErr = readAgentLine(reader)
			if line == nil {
				break
			}
			var msg acpMessage
			if err := json.Unmarshal(line, &msg); err != nil {
				failures <- fmt.Errorf("ACP 消息无效: %w", err)
				return
			}
			if msg.ID != nil && (strings.HasPrefix(msg.Method, "fs/") || strings.HasPrefix(msg.Method, "terminal/")) {
				var raw struct{ Params json.RawMessage }
				if err := json.Unmarshal(line, &raw); err != nil {
					failures <- err
					return
				}
				msg.RequestParams = raw.Params
			}
			select {
			case incoming <- msg:
			case <-stop:
				return
			}
		}
		if readErr == io.EOF {
			readErr = nil
		}
		failures <- readErr
	})
	workers.Go(func() {
		enc := json.NewEncoder(stdin)
		for {
			select {
			case msg := <-outgoing:
				if err := enc.Encode(msg); err != nil {
					failures <- fmt.Errorf("写入 ACP 消息失败: %w", err)
					return
				}
			case <-stop:
				return
			}
		}
	})
	return acpLoop(ctx, cwd, actions, emit, incoming, outgoing, failures, resume)
}

func acpLoop(ctx context.Context, cwd string, actions <-chan agentAction, emit func(event), incoming <-chan acpMessage, outgoing chan<- map[string]any, failures <-chan error, resume *agentResume) error {
	// There is at most one client request in flight. Agent requests use an
	// independent ID space and must retain their original JSON number/string.
	var seq int
	var method, session, name string
	var priorID, prefix string
	var caps agentCapabilities
	var state sessionState
	early := make(map[string]sessionState)
	var pending agentAction
	var autoApprove bool
	var updates updateRouter
	var client *clientRequests
	var results <-chan map[string]any
	closeClient := func() { client.close(); client = nil; results = nil }
	defer closeClient()
	var setupTimeout <-chan time.Time
	var nativePrompt bool
	if resume != nil && resume.Context != "" {
		priorID, prefix = resume.SessionID, resume.Context
	}
	var queued *agentAction
	var cancelling bool
	// Never pin a potentially multi-MiB tool payload while awaiting approval.
	type permission struct {
		id      json.RawMessage
		choices []string
	}
	permissions := make(map[string]permission)
	var sendErr error
	send := func(msg map[string]any) {
		msg["jsonrpc"] = "2.0"
		select {
		case outgoing <- msg:
		default:
			sendErr = errors.New("Agent 未及时读取 ACP 消息")
		}
	}
	request := func(next string, params map[string]any) {
		seq++
		method = next
		setupTimeout = nil
		if next != "session/prompt" {
			setupTimeout = time.After(45 * time.Second)
		}
		send(map[string]any{"id": seq, "method": next, "params": params})
	}
	answer := func(id, choice string) {
		msg, ok := permissions[id]
		if !ok {
			return
		}
		outcome := map[string]string{"outcome": "cancelled"}
		for _, optionID := range msg.choices {
			if choice != "" && choice == optionID {
				outcome = map[string]string{"outcome": "selected", "optionId": choice}
				break
			}
		}
		delete(permissions, id)
		send(map[string]any{"id": msg.id, "result": map[string]any{"outcome": outcome}})
	}
	request("initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"session":   map[string]any{"configOptions": map[string]any{"boolean": map[string]any{}}},
			"subagents": map[string]any{},
			"_meta":     map[string]bool{"subagent-transcript": true},
			"fs":        map[string]bool{"readTextFile": true, "writeTextFile": runtime.GOOS != "windows"},
			"terminal":  clientTerminalSupported,
		},
		"clientInfo": map[string]string{"name": "AplaResearch", "version": "1"},
	})
	for sendErr == nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		if queued != nil && session != "" && method == "" {
			blocks, err := caps.blocks(cwd, *queued, state.AvailableCommands, nativePrompt)
			if err == nil && queued.Prompt != nil {
				blocks, err = attachBlocks(cwd, *queued.Prompt, caps.PromptCapabilities.Image, blocks)
			}
			if err != nil {
				queued = nil
				emit(event{Kind: "error", Text: err.Error()})
				continue
			}
			// Keep the prefix until a prompt actually goes out, even if the first
			// queued turn was cancelled while the handshake was in progress.
			if prefix != "" {
				emit(event{Kind: "notice", Text: "未能恢复原会话，已新建会话并使用有限的历史消息作为上下文。"})
				if blocks[0]["type"] == "text" && !strings.HasPrefix(blocks[0]["text"], "/") {
					blocks[0]["text"] = prefix + blocks[0]["text"]
				} else {
					blocks = append(blocks, map[string]string{"type": "text", "text": prefix})
				}
				prefix = ""
			}
			updates = updateRouter{}
			autoApprove = queued.Prompt != nil && queued.Prompt.AutoApprove
			client = newClientRequests(ctx)
			results = client.results
			request("session/prompt", map[string]any{
				"sessionId": session,
				"prompt":    blocks,
			})
			queued = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failures:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		case reply := <-results:
			delete(client.waiting, string(reply["id"].(json.RawMessage)))
			send(reply)
		case <-setupTimeout:
			return fmt.Errorf("%s 超时，请检查 Agent 连接与登录状态", method)
		case a, ok := <-actions:
			if !ok {
				return nil
			}
			switch a.Kind {
			case "prompt":
				if queued == nil && method != "session/prompt" {
					queued = &a
				}
			case "configure":
				next, args := optionRequest(state.options(), session, a)
				if method != "" || session == "" || next == "" {
					emit(event{Kind: "config_error", Text: "该选项已不可用，请重新选择。", configured: true})
					continue
				}
				pending = a
				request(next, args)
			case "permission":
				if !client.answer(a.ID, a.Text, send) {
					answer(a.ID, a.Text)
				}
			case "cancel":
				if queued != nil {
					// No prompt went out. The handshake keeps its own deadline.
					queued = nil
					emit(event{Kind: "done", Text: "cancelled"})
				} else if method == "session/prompt" && !cancelling {
					// Cancellation is a notification. Keep routing output until the
					// matching prompt response, even while the peer finishes a tool.
					cancelling = true
					send(map[string]any{"method": "session/cancel", "params": map[string]string{"sessionId": session}})
					// The peer may be waiting for a client permission or terminal.
					for id := range client.waiting {
						send(clientError(json.RawMessage(id), "本轮已请求取消"))
					}
					closeClient()
					for id := range permissions {
						answer(id, "")
					}
				}
			}
		case msg := <-incoming:
			if msg.JSONRPC != "2.0" {
				return errors.New("ACP 消息缺少 JSON-RPC 2.0 标识")
			}
			if msg.Method != "" {
				child := updates.children[msg.Params.SessionID]
				active := method == "session/prompt" && (msg.Params.SessionID == session || child != nil && !child.terminal)
				if msg.ID == nil {
					if msg.Method != "session/update" {
						continue
					}
					sid, u := msg.Params.SessionID, msg.Params.Update
					if session == "" {
						// Only retain metadata until the handshake confirms the root
						// session. Never replay messages or permission requests.
						if sid != "" && (method == "session/new" || method == "session/load") {
							cached, ok := early[sid]
							if (ok || len(early) < 4) && cached.update(u).Kind != "" {
								early[sid] = cached
							}
						}
						continue
					}
					if sid == session {
						if e := state.update(u); e.Kind != "" {
							emit(e)
							continue
						}
					}
					updates.route(msg, session, method == "session/prompt", emit)
					continue
				}
				if strings.HasPrefix(msg.Method, "fs/") || strings.HasPrefix(msg.Method, "terminal/") {
					if !active || cancelling || msg.Params.SessionID != session {
						send(clientError(msg.ID, "请求不属于当前主会话"))
					} else {
						client.request(cwd, msg, autoApprove, emit, send)
					}
					continue
				}
				if msg.Method != "session/request_permission" {
					send(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32601, "message": "Method not found"}})
					continue
				}
				id := string(msg.ID)
				if msg.ID[0] == '"' {
					json.Unmarshal(msg.ID, &id)
				}
				if _, exists := permissions[id]; exists || strings.HasPrefix(id, "client-") {
					return errors.New("Agent 重复请求权限")
				}
				// Leave space in the outgoing queue for cancelling every pending request.
				if len(permissions) >= 24 || len(msg.ID) > 4096 || len(msg.Params.Options) > 64 {
					send(clientError(msg.ID, "权限请求过多或过大"))
					continue
				}
				approval := permission{id: msg.ID}
				for _, o := range msg.Params.Options {
					if len(o.OptionID) > 512 {
						break
					}
					approval.choices = append(approval.choices, o.OptionID)
				}
				if len(approval.choices) != len(msg.Params.Options) {
					send(clientError(msg.ID, "权限选项标识过长"))
					continue
				}
				permissions[id] = approval
				if !active || cancelling {
					answer(id, "")
					continue
				}
				if autoApprove {
					if choice := singleUsePermission(msg); choice != "" {
						answer(id, choice)
						continue
					}
				}
				e := event{Kind: "permission", ID: id, Text: msg.Params.ToolCall.Title, Detail: msg.Params.ToolCall.detail()}
				if child != nil {
					e.Text = "子会话 · " + child.title + " · " + e.Text
				}
				for _, o := range msg.Params.Options {
					e.Options = append(e.Options, option{ID: o.OptionID, Name: o.Name, Kind: o.Kind})
				}
				emit(e)
				continue
			}
			if method == "" || string(msg.ID) != strconv.Itoa(seq) {
				continue
			}
			if (msg.Result == nil) == (msg.Error == nil) {
				return errors.New("ACP 响应无效")
			}
			setupTimeout = nil
			if msg.Error != nil && method == "session/load" {
				clear(early)
				request("session/new", caps.sessionParams(cwd, resume))
				continue
			}
			if strings.HasPrefix(method, "session/set_") {
				legacyMode := method == "session/set_mode"
				methodIsModel := method == "session/set_model"
				method = ""
				if msg.Error != nil {
					emit(event{Kind: "config_error", Text: msg.Error.Message, configured: true})
					continue
				}
				if legacyMode || methodIsModel {
					state.setCurrent(pending.ID, pending.Text)
				}
				state.apply(msg.Result.sessionConfig)
				emit(event{Kind: "config", Config: state.options(), configured: true})
				continue
			}
			if msg.Error != nil && method != "session/prompt" {
				return fmt.Errorf("%s: %s", method, msg.Error.Message)
			}
			switch method {
			case "initialize":
				if msg.Result.ProtocolVersion != 1 {
					return fmt.Errorf("不支持 ACP 版本 %d", msg.Result.ProtocolVersion)
				}
				name = msg.Result.AgentInfo.Name
				caps = msg.Result.AgentCapabilities
				params := caps.sessionParams(cwd, resume)
				nativePrompt = params["systemPrompt"] != nil
				if resume != nil {
					if resume.Override && !caps.canOverride() {
						reason := "已改为追加提示词。"
						if !nativePrompt {
							reason = "提示词将随普通消息发送。"
						}
						emit(event{Kind: "config_error", Text: "Agent 不支持替换系统提示词，" + reason})
					}
					if len(params["mcpServers"].([]map[string]any)) < len(resume.Servers) {
						emit(event{Kind: "config_error", Text: "Agent 未声明所选的 HTTP 或 SSE 能力，已跳过不支持的 MCP 服务。"})
					}
				}
				if priorID != "" && msg.Result.AgentCapabilities.LoadSession {
					params["sessionId"] = priorID
					request("session/load", params)
				} else {
					request("session/new", params)
				}
			case "session/new", "session/load":
				session = msg.Result.SessionID
				if method == "session/load" {
					prefix = ""
					if session == "" {
						session = priorID
					}
				}
				if session == "" {
					return errors.New("Agent 未返回 sessionId")
				}
				if resume != nil && resume.OnSession != nil {
					resume.OnSession(session)
				}
				method = ""
				state = early[session]
				clear(early)
				state.apply(msg.Result.sessionConfig)
				if options := state.options(); len(options) > 0 {
					emit(event{Kind: "config", Config: options})
				}
				if state.AvailableCommands != nil {
					emit(commandEvent(state.AvailableCommands))
				}
				if state.usage.Size > 0 {
					emit(state.usage)
				}
				emit(event{Kind: "ready", Text: name})
			case "session/prompt":
				closeClient()
				for id := range permissions {
					answer(id, "")
				}
				method, cancelling = "", false
				if msg.Error != nil {
					emit(event{Kind: "error", Text: msg.Error.Message})
				} else {
					emit(event{Kind: "done", Text: msg.Result.StopReason})
				}
			}
		}
	}
	return sendErr
}

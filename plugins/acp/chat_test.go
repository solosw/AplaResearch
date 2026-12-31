package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSolCodeProfiles(t *testing.T) {
	t.Chdir(t.TempDir())
	info, err := (&chat{}).call(t.Context(), "chat.info", params{})
	if err != nil || info.(map[string]any)["preferred"] != "SolCode" {
		t.Fatal(info, err)
	}
	list, err := profiles()
	if err != nil || len(list) != 1 || !list[0].matches(profile{"SolCode", "solcode", []string{"--acp"}}) {
		t.Fatal(list, err)
	}
	want, err := agentPath("solcode")
	if err != nil {
		want, err = solCodePath()
	}
	if got, lookupErr := defaultAgent.executable(); err != nil || lookupErr != nil || got != want {
		t.Fatal("wrong SolCode executable", got, want, err, lookupErr)
	}
	if _, err := os.Stat("solcode"); !os.IsNotExist(err) {
		t.Fatal("reading settings must not install SolCode", err)
	}
	legacy := []profile{{"Claude Code", "claude-agent-acp", nil}, {"Codex", "my-codex", []string{"custom"}}, {"Gemini CLI", "gemini", []string{"--acp"}}, {"OpenCode", "opencode", []string{"acp"}}, {"Local", "my-agent", nil}}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	list, err = profiles()
	if err != nil || len(list) != 3 || !list[0].matches(defaultAgent) || !list[1].matches(legacy[1]) || !list[2].matches(legacy[4]) {
		t.Fatal(list, err)
	}
	if got, err := os.ReadFile(configFile); err != nil || !bytes.Equal(data, got) {
		t.Fatal("reading profiles changed the file", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	custom := profile{"OpenCode", exe, []string{"acp"}}
	if err := saveProfile(custom); err != nil {
		t.Fatal(err)
	}
	if p, path, err := configuredAgent(custom.Name); err != nil || path != exe || !p.matches(custom) {
		t.Fatal(p, path, err)
	}
}

func TestSolCodeMigration(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	old := profile{"OpenCode", "opencode", []string{"acp"}}
	other := profile{"Other", "other", nil}
	sol := profile{"SolCode", "custom-solcode", []string{"--acp", "--standalone"}}
	log, _, err := beginTurn(work, params{Text: "old chat", Agent: old})
	if err != nil {
		t.Fatal(err)
	}
	log.close()
	for _, tc := range []struct{ from, want []profile }{
		{[]profile{old, other}, []profile{defaultAgent, other}},
		{[]profile{old, other, sol}, []profile{sol, other}},
		{[]profile{{"OpenCode", "custom", old.Args}}, []profile{{"OpenCode", "custom", old.Args}}},
	} {
		data, err := json.Marshal(tc.from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(configFile, data, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := profiles()
		if err != nil || len(got) != len(tc.want) {
			t.Fatal(got, err)
		}
		for i, want := range tc.want {
			if !got[i].matches(want) {
				t.Fatal(got, tc.want)
			}
		}
	}
	record, err := readChat(work, log.id, 0)
	if err != nil || record.(map[string]any)["agent"] != old.Name || record.(map[string]any)["messages"].([]event)[0].Text != "old chat" {
		t.Fatal(record, err)
	}
}

func TestSolCodeConnect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix test peer wrapper")
	}
	t.Chdir(t.TempDir())
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	peer, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "solcode")
	if err := saveProfile(profile{defaultAgent.Name, path, defaultAgent.Args}); err != nil {
		t.Fatal(err)
	}
	wrapper := fmt.Sprintf(`#!/bin/sh
[ "$#" = 1 ] && [ "$1" = --acp ] || exit 1
exec %q '-test.run=^TestChatPeer$' -- %q
`, peer, filepath.Base(workspace))
	if err = os.WriteFile(path, []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	c := &chat{workspace: workspace}
	defer c.close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err = c.call(ctx, "chat.connect", params{Agent: profile{Name: "SolCode"}}); err != nil {
		t.Fatal(err)
	}
	for after := 0; ctx.Err() == nil; {
		result, err := c.poll(ctx, after)
		if err != nil {
			t.Fatal(err)
		}
		r := result.(map[string]any)
		after = r["after"].(int)
		for _, e := range r["events"].([]event) {
			if e.Kind == "ready" && e.Text == "test peer" {
				return
			}
			if e.Kind == "error" || strings.Contains(e.Text, "下载") {
				t.Fatal(e.Text)
			}
		}
	}
	t.Fatal(ctx.Err())
}

func TestPreferredInstalledAgent(t *testing.T) {
	t.Chdir(t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	list := []profile{{Name: "Unavailable", Command: exe + "-missing"}, {Name: "Local", Command: exe}}
	data, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := (&chat{}).call(t.Context(), "chat.info", params{})
	if err != nil || info.(map[string]any)["preferred"] != "Local" {
		t.Fatalf("preferred agent: %v, %v", info, err)
	}
}

func TestAgentProgramChecks(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	program := filepath.Join(dir, "local agent.exe")
	p := params{Agent: profile{Name: "Local", Command: program}, Window: "missing-agent-window", Text: "hello"}
	c := chat{workspace: t.TempDir()}
	check := func(method, want string) {
		t.Helper()
		result, err := c.call(t.Context(), method, p)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(result)
		var info struct {
			Agents    []struct{ Name, Command, Problem string }
			Preferred string
		}
		if err != nil || json.Unmarshal(data, &info) != nil || len(info.Agents) != 1 {
			t.Fatalf("%s: %s %v", method, data, err)
		}
		a := info.Agents[0]
		if a.Command != program || a.Name != "Local" || (want == "" && (a.Problem != "" || info.Preferred != "Local")) ||
			(want != "" && (!strings.Contains(a.Problem, want) || info.Preferred != "")) {
			t.Fatalf("%s: %+v", method, info)
		}
	}
	if err := os.WriteFile(configFile, []byte(`[{"name":"Local","command":"previous"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	check("chat.save", "绝对路径")
	if data, err := os.ReadFile(configFile); err != nil || bytes.Contains(data, []byte("problem")) {
		t.Fatalf("unexpected saved profile: %s %v", data, err)
	}
	for _, method := range []string{"chat.connect", "chat.send"} {
		if _, err := relay(c.workspace, method, p); err == nil || !strings.Contains(err.Error(), "未找到启动程序") {
			t.Fatalf("%s missing worker preflight: %v", method, err)
		}
	}
	if _, err := c.call(t.Context(), "chat.connect", params{Agent: profile{Name: "Removed"}}); err == nil || !strings.Contains(err.Error(), "新建配置") {
		t.Fatalf("missing profile: %v", err)
	}
	if _, err := agentPath(dir); err == nil {
		t.Fatal("directory accepted as a program")
	}
	if runtime.GOOS == "windows" {
		return // Unix executable bits and shebangs below.
	}
	if err := os.WriteFile(program, []byte("#!/bin/sh\n: > started\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("chat.info", "执行权限")
	if err := os.Chmod(program, 0700); err != nil {
		t.Fatal(err)
	}
	check("chat.info", "")
	if _, err := os.Stat("started"); !os.IsNotExist(err) {
		t.Fatal("inspecting profiles ran the Agent")
	}
	t.Setenv("PATH", dir)
	for _, name := range []string{filepath.Base(program), "./local agent.exe", ".."} {
		if path, err := agentPath(name); err == nil {
			t.Fatalf("accepted untrusted or invalid program %q as %q", name, path)
		}
	}
	if err := os.Chmod(program, 0600); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"chat.connect", "chat.send"} {
		if _, err := c.call(t.Context(), method, p); err == nil || !strings.Contains(err.Error(), "执行权限") || c.running != nil {
			t.Fatalf("%s did not recheck permissions: %v", method, err)
		}
	}
}

func TestPluginRPC(t *testing.T) {
	t.Setenv("APLA_WORKSPACE", t.TempDir())
	var out bytes.Buffer
	err := serve(strings.NewReader(`{"jsonrpc":"2.0","method":"plugin.initialize","id":1}
{"jsonrpc":"2.0","method":"chat.info","params":{},"id":"info"}
{"jsonrpc":"2.0","method":"sidebar.activate","params":{"kind":"button","id":"chat","folder":"other"},"id":3}
{"jsonrpc":"2.0","method":"unknown","id":4}
`), &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"sidebar.activate"`, `"chat.send"`, `"id":"info"`, `"agents"`, `"code":-32602`, `"code":-32601`} {
		if !strings.Contains(out.String(), part) {
			t.Fatal(out.String())
		}
	}
}

// The client launches its own test executable as a stand-in for two different
// installed ACP programs. Each one validates its actual workspace.
func TestChatPeer(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	dir, err := os.Getwd()
	if err != nil || filepath.Base(dir) != os.Args[len(os.Args)-1] {
		os.Exit(3)
	}
	os.Setenv("APLA_TEST_ACP_PEER", "chat")
	os.Setenv("APLA_TEST_ACP_CWD", dir)
	TestACPStdioPeer(t)
}

func TestCancelBoundToActiveTurn(t *testing.T) {
	s := &session{thread: "chat", revision: 2, busy: true, log: &turnLog{}, actions: make(chan agentAction, 2)}
	c := chat{running: s}
	for _, stale := range []params{{}, {Thread: "chat", Revision: 1}, {Thread: "another", Revision: 2}} {
		if _, err := c.call(t.Context(), "chat.cancel", stale); err == nil {
			t.Fatal("accepted stale cancellation", stale)
		}
	}
	turn := params{Thread: "chat", Revision: 2}
	for range 3 {
		if _, err := c.call(t.Context(), "chat.cancel", turn); err != nil {
			t.Fatal(err)
		}
	}
	if !s.busy || !s.stopping || len(s.actions) != 1 || (<-s.actions).Kind != "cancel" {
		t.Fatal("cancel must be delivered once and keep the turn active")
	}
	if _, err := c.call(t.Context(), "chat.permission", turn); err == nil {
		t.Fatal("accepted permission while cancelling")
	}
	if _, err := c.submit(params{Text: "next"}); err == nil {
		t.Fatal("accepted overlapping turn")
	}
}

func TestWindowIsolation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	a, b := &chat{}, &chat{}
	for name, c := range map[string]*chat{"Alpha": a, "Beta": b} {
		c.workspace = filepath.Join(root, name)
		if err := os.Mkdir(c.workspace, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.close)
		if err := saveProfile(profile{name, exe, []string{"-test.run=^TestChatPeer$", "--", name}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveProfile(profile{"Bad", "./workspace-agent", nil}); err == nil {
		t.Fatal("relative command accepted")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	after := map[*chat]int{}
	receive := func(c *chat, kind string) string {
		t.Helper()
		var text string
		for ctx.Err() == nil {
			got, err := c.poll(ctx, after[c])
			if err != nil {
				t.Fatal(err)
			}
			r := got.(map[string]any)
			after[c] = r["after"].(int)
			for _, e := range r["events"].([]event) {
				text += fmt.Sprintf("%s:%s;", e.Kind, e.Text)
				if e.Kind == kind {
					return text
				}
			}
			if r["busy"] == false {
				break
			}
		}
		t.Fatalf("missing %s, got %s", kind, text)
		return ""
	}
	send := func(c *chat, text string) {
		t.Helper()
		if _, err := c.submit(params{Text: text, Agent: profile{Name: filepath.Base(c.workspace)}, After: after[c]}); err != nil {
			t.Fatal(err)
		}
	}
	send(a, "cancel")
	send(b, "first\n第一轮")
	if msg := receive(a, "permission"); msg != "ready:test peer;permission:Write;" {
		t.Fatal(msg)
	}
	if _, err := a.submit(params{Text: "overlap", Agent: profile{Name: "Alpha"}}); err == nil {
		t.Fatal("overlapping prompt")
	}
	a.mu.Lock()
	turn := params{Thread: a.running.thread, Revision: a.running.revision}
	a.mu.Unlock()
	if _, err := a.call(ctx, "chat.cancel", turn); err != nil {
		t.Fatal(err)
	}
	if msg := receive(b, "done"); !strings.Contains(msg, "text:你好;done:end_turn;") {
		t.Fatal(msg)
	}
	if msg := receive(a, "done"); msg != "done:cancelled;" {
		t.Fatal(msg)
	}
	a.close()
	beta, _, err := configuredAgent("Beta")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.call(ctx, "chat.deleteAgents", params{Folder: a.workspace, Agents: []profile{beta}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := configuredAgent("Beta"); err == nil {
		t.Fatal("removed profile remained available to new connections")
	}
	send(b, "again")
	if msg := receive(b, "done"); msg != "done:end_turn;" {
		t.Fatal(msg)
	}
	b.mu.Lock()
	thread := b.running.thread
	b.mu.Unlock()
	record, err := readChat(b.workspace, thread, 0)
	if err != nil || record.(map[string]any)["agent"] != "Beta" || record.(map[string]any)["revision"] != 2 {
		t.Fatal("removing a profile changed history or broke a live session", record, err)
	}
	if _, err := b.submit(params{Agent: profile{Name: "Alpha"}, Text: "switch"}); err == nil {
		t.Fatal("changed live agent")
	}
}

func TestHistoryConnectPeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "history-connect-peer" {
		return
	}
	in := json.NewDecoder(os.Stdin)
	read := func(method string) map[string]any {
		var req struct {
			Method string
			Params map[string]any
		}
		if in.Decode(&req) != nil || req.Method != method {
			os.Exit(3)
		}
		return req.Params
	}
	read("initialize")
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`)
	if read("session/load")["sessionId"] != "old-id" {
		os.Exit(4)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"expired"}}`)
	read("session/new")
	fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"new-id","update":{"sessionUpdate":"usage_update","used":0,"size":1024}}}`)
	fmt.Println(`{"jsonrpc":"2.0","id":3,"result":{"sessionId":"new-id","modes":{"currentModeId":"plan","availableModes":[{"id":"plan","name":"Plan"},{"id":"ask","name":"Ask"}]}}}`)
	if change := read("session/set_mode"); change["modeId"] != "ask" || change["sessionId"] != "new-id" {
		os.Exit(5)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":4,"result":{}}`)
	turn := read("session/prompt")
	text := turn["prompt"].([]any)[0].(map[string]any)["text"].(string)
	if turn["sessionId"] != "new-id" || !strings.Contains(text, "历史答复") || !strings.HasSuffix(text, "继续") {
		os.Exit(6)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":5,"result":{"stopReason":"end_turn"}}`)
	if read("session/set_mode")["modeId"] != "plan" {
		os.Exit(7)
	}
	fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"new-id","update":{"sessionUpdate":"usage_update","used":512,"size":1024}}}`)
	fmt.Println(`{"jsonrpc":"2.0","id":6,"result":{}}`)
	in.Decode(new(any))
	os.Exit(0)
}

func TestHistoryConnect(t *testing.T) {
	t.Chdir(t.TempDir())
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Demo", "Other"} {
		if err = saveProfile(profile{Name: name, Command: exe, Args: []string{"-test.run=^TestHistoryConnectPeer$", "--", "history-connect-peer"}}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	work := t.TempDir()
	p := params{Agent: profile{Name: "Demo"}, Text: "历史问题"}
	log, _, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Thread, p.Revision, p.Text = log.id, 1, "继续"
	c := &chat{workspace: work}
	defer c.close()
	reject := func(method string, q params) {
		t.Helper()
		if _, err := c.call(ctx, "chat."+method, q); err == nil {
			t.Fatal("accepted", method, q)
		}
	}
	reject("connect", p)
	if _, err = log.db.Exec("UPDATE chats SET session='old-id' WHERE id=?", log.id); err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "text", Text: "历史答复"}); err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	for _, bad := range []params{
		{Thread: p.Thread, Revision: 2, Agent: p.Agent}, {Thread: p.Thread, Agent: p.Agent},
		{Thread: p.Thread, Revision: 1, Agent: profile{Name: "Other"}}, {Thread: newThreadID(), Revision: 1, Agent: p.Agent},
		{Revision: 1, Agent: p.Agent}, {Thread: p.Thread, Revision: 1, Agent: p.Agent, After: 1},
	} {
		reject("connect", bad)
	}
	db, err := historyDB(work)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var updated int64
	if err = db.QueryRow("SELECT updated FROM chats WHERE id=?", p.Thread).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	call := func(method string) map[string]event {
		t.Helper()
		if _, err := c.call(ctx, "chat."+method, p); err != nil {
			t.Fatal(method, err)
		}
		seen := map[string]event{}
		for ctx.Err() == nil {
			v, err := c.poll(ctx, p.After)
			if err != nil {
				t.Fatal(err)
			}
			r := v.(map[string]any)
			p.After = r["after"].(int)
			for _, e := range r["events"].([]event) {
				seen[e.Kind] = e
			}
			if r["dead"] == true || seen["error"].Kind != "" {
				t.Fatal(method, seen)
			}
			if r["busy"] == false {
				return seen
			}
		}
		t.Fatal(ctx.Err())
		return nil
	}
	if events := call("connect"); events["ready"].Kind == "" || len(events["config"].Config) != 1 || events["usage"].Size != 1024 {
		t.Fatal(events)
	}
	p.ID, p.Value = "mode", "ask"
	if cfg := call("configure")["config"].Config; len(cfg) != 1 || cfg[0].CurrentValue != "ask" {
		t.Fatal(cfg)
	}
	var unchanged bool
	err = db.QueryRow("SELECT session='old-id' AND revision=1 AND active=0 AND updated=? AND (SELECT count(*) FROM messages WHERE chat=chats.id)=2 AND NOT EXISTS(SELECT 1 FROM chat_usage) FROM chats WHERE id=?", updated, p.Thread).Scan(&unchanged)
	if err != nil || !unchanged {
		t.Fatal("negotiation changed history", err)
	}
	if events := call("send"); events["done"].Text != "end_turn" {
		t.Fatal(events)
	}
	var id string
	if err = db.QueryRow("SELECT session FROM chats WHERE id=?", p.Thread).Scan(&id); err != nil || id != "new-id" {
		t.Fatal(id, err)
	}
	page, err := c.call(ctx, "chat.read", p)
	if err != nil {
		t.Fatal(err)
	}
	if usage, _ := json.Marshal(page.(map[string]any)["usage"]); string(usage) != `{"size":1024,"used":0}` {
		t.Fatal(string(usage))
	}
	p.Revision++
	p.Value = "plan"
	if events := call("configure"); events["usage"].Used != 512 {
		t.Fatal(events)
	}
	log, _, err = beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	reject("configure", p)
	reject("send", p)
	if err = log.record(event{Kind: "usage", Used: 800, Size: 1024}); err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	reject("configure", p)
	reject("send", p)
	c.close()
	var used int64
	if err = db.QueryRow("SELECT used FROM chat_usage WHERE id=?", p.Thread).Scan(&used); err != nil || used != 800 {
		t.Fatal("stale session replaced usage", used, err)
	}
}

func TestDeadWorkerLease(t *testing.T) {
	s := &session{changed: make(chan struct{})}
	c := chat{running: s}
	ping := func(want bool) {
		t.Helper()
		if alive, err := c.call(t.Context(), "chat.ping", params{}); err != nil || alive != want {
			t.Fatalf("alive=%v, want %v, err=%v", alive, want, err)
		}
	}
	ping(true)
	s.add(event{Kind: "error", Text: "interrupted"})
	s.dead, s.ended = true, time.Now()
	ping(true)
	if _, err := c.poll(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	ping(false)
	s.delivered = 0
	s.ended = time.Now().Add(-workerIdle)
	ping(false)
}

func TestSuspendedWorker(t *testing.T) {
	t.Chdir(t.TempDir())
	c := chat{running: &session{busy: true}}
	if workerIdle < 6*time.Minute || !c.busy() || workerLifetimeWithoutCalls != 8*time.Hour {
		t.Fatal("busy worker lost its background grace or cannot be reaped")
	}
	c.running.busy = false
	if c.busy() {
		t.Fatal("abandoned idle worker survived")
	}
	result, err := relay(t.TempDir(), "chat.poll", params{Window: "acp-workbench-chat-right", Instance: strings.Repeat("b", 32)})
	var reply struct{ Expired, Dead bool }
	if err != nil || json.Unmarshal(result.(json.RawMessage), &reply) != nil || !reply.Expired || !reply.Dead {
		t.Fatal("missing worker must be distinguishable from a transient RPC failure", result, err)
	}
}

func TestSuspendedReplyBacklog(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	log, _, err := beginTurn(workspace, params{Text: "question", Agent: profile{Name: "Test"}})
	if err != nil {
		t.Fatal(err)
	}
	s := &session{changed: make(chan struct{}), log: log, busy: true, cancel: func() { t.Fatal("burst cancelled worker") }}
	c := chat{running: s}
	s.add(event{Kind: "text", Text: "start"})
	if _, err := c.poll(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	s.add(event{Kind: "text", Text: "middle"})
	s.add(event{Kind: "permission", ID: "opaque"})
	for range 45 {
		s.add(event{Kind: "thought", Text: strings.Repeat("x", 100000)})
	}
	if s.dead || !s.busy || s.bytes > 4<<20 {
		t.Fatal("invalid backlog state", s.bytes)
	}
	// Retry the original poll as though the response was lost while hidden.
	r, err := c.poll(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	batch := r.(map[string]any)["events"].([]event)
	if len(batch) < 3 || batch[0].Text != "start" || batch[1].Kind != "notice" || batch[2].ID != "opaque" {
		t.Fatal("rewrote offered events or lost permission")
	}
	s.add(event{Kind: "text", Text: "end"})
	s.add(event{Kind: "done", Text: "end_turn"})
	got, err := readChat(workspace, log.id, 0)
	if err != nil {
		t.Fatal(err)
	}
	messages := got.(map[string]any)["messages"].([]event)
	if len(messages) != 2 || messages[1].Text != "startmiddleend" || s.busy || s.dead {
		t.Fatal("background transcript was lost", len(messages))
	}
}

func TestPollReleasesBacklog(t *testing.T) {
	s := &session{changed: make(chan struct{})}
	c := chat{running: s}
	for range 10000 {
		s.add(event{Kind: "tool", Text: "read"})
	}
	after := 0
	for len(s.events) > 0 {
		result, err := c.poll(t.Context(), after)
		if err != nil {
			t.Fatal(err)
		}
		next := result.(map[string]any)["after"].(int)
		if next == after && len(s.events) > 0 {
			t.Fatal("poll did not advance")
		}
		after = next
	}
	if s.events != nil || s.bytes != 0 || s.base != 10000 || s.delivered != after {
		t.Fatalf("drained backlog: capacity %d, bytes %d, cursor %d", cap(s.events), s.bytes, s.base)
	}
	s.add(event{Kind: "text", Text: "next"})
	result, err := c.poll(t.Context(), after)
	if err != nil || result.(map[string]any)["after"] != after+1 {
		t.Fatal("failed to resume after draining backlog", err)
	}
}

func TestPollCursor(t *testing.T) {
	s := &session{changed: make(chan struct{})}
	c := chat{running: s}
	for i := 0; i < 4; i++ {
		s.add(event{Kind: "text", Text: strings.Repeat("x", 100000)})
	}
	for i, after := range []int{0, 0, 2} {
		r, err := c.poll(t.Context(), after)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(r)
		if len(b) > 1<<20 || r.(map[string]any)["after"] != after+2 {
			t.Fatalf("page %d: %d", i, len(b))
		}
	}
	if _, err := c.poll(t.Context(), 0); err == nil {
		t.Fatal("old cursor accepted")
	}
}

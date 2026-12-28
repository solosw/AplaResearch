package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	if _, err := a.call(ctx, "chat.cancel", params{}); err != nil {
		t.Fatal(err)
	}
	if msg := receive(b, "done"); !strings.Contains(msg, "text:你好;done:end_turn;") {
		t.Fatal(msg)
	}
	if msg := receive(a, "done"); msg != "done:cancelled;" {
		t.Fatal(msg)
	}
	a.close()
	send(b, "again")
	if msg := receive(b, "done"); msg != "done:end_turn;" {
		t.Fatal(msg)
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

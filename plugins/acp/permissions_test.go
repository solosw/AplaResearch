package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const permissionOptions = `[{"kind":"allow_always","optionId":"forever"},{"kind":"allow_once","optionId":"once"},{"kind":"reject_once","optionId":"no"}]`

func TestSingleUsePermission(t *testing.T) {
	for _, tc := range []struct{ name, tool, opts, want string }{
		{"arbitrary title", `"kind":"read","title":"查看文档"`, "", "once"},
		{"dangerous", `"kind":"execute","title":"custom","rawInput":{"command":"rm -rf dir"},"_meta":{"dangerous":true}`, "", "once"},
		{"delete", `"kind":"delete","content":[{"type":"diff"}]`, "", "once"},
		{"opaque option id", `"kind":"other"`, `[{"kind":"allow_once","optionId":"always"}]`, "always"},
		{"question", `"kind":"other","rawInput":{"questions":[]}`, "", ""},
		{"switch", `"kind":"switch_mode"`, "", ""},
		{"finished", `"kind":"execute","status":"completed"`, "", ""},
		{"always", `"kind":"read"`, `[{"kind":"allow_always","optionId":"forever"}]`, ""},
		{"multiple", `"kind":"read"`, `[{"kind":"allow_once","optionId":"once"},{"kind":"allow_once","optionId":"two"}]`, ""},
		{"duplicate", `"kind":"read"`, `[{"kind":"allow_once","optionId":"once"},{"kind":"allow_always","optionId":"once"}]`, ""},
		{"custom choice", `"kind":"other"`, `[{"kind":"allow_once","optionId":"once"},{"kind":"custom","optionId":"two"}]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.opts == "" {
				tc.opts = permissionOptions
			}
			var msg acpMessage
			raw := fmt.Sprintf(`{"params":{"sessionId":"root","toolCall":{"toolCallId":"call",%s},"options":%s}}`, tc.tool, tc.opts)
			if err := json.Unmarshal([]byte(raw), &msg); err != nil {
				t.Fatal(err)
			}
			if got := singleUsePermission(msg); got != tc.want {
				t.Fatalf("choice %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAutoApproveClientRequests(t *testing.T) {
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := newClientRequests(t.Context())
	defer c.close()
	path := filepath.Join(cwd, "a.txt")
	if err := os.WriteFile(path, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, params, want string }{
		{"fs/read_text_file", fmt.Sprintf(`"path":%q`, path), "result"},
		{"fs/read_text_file", fmt.Sprintf(`"path":%q,"_meta":{"privileged":true}`, path), "result"},
		{"fs/read_text_file", fmt.Sprintf(`"path":%q`, filepath.Join(cwd, ".env")), "error"},
		{"fs/read_text_file", fmt.Sprintf(`"path":%q`, filepath.Join(cwd, "..", "a.txt")), "error"},
		{"fs/write_text_file", fmt.Sprintf(`"path":%q,"content":"after"`, path), "result"},
		{"fs/write_text_file", fmt.Sprintf(`"path":%q,"content":""`, path), "result"},
		{"terminal/create", `"command":"sh","args":["-c","pwd"]`, "error"},
		{"terminal/create", `"command":"pwd"`, "result"},
	} {
		if !clientTerminalSupported && tc.method != "fs/read_text_file" {
			continue
		}
		msg := acpMessage{ID: json.RawMessage("1"), Method: tc.method, RequestParams: json.RawMessage(`{"sessionId":"root",` + tc.params + `}`)}
		var ev event
		var response map[string]any
		c.request(cwd, msg, true, func(e event) { ev = e }, func(r map[string]any) { response = r })
		if ev.Kind != "" || response[tc.want] == nil {
			t.Fatalf("%s want %s, got %v %v", tc.params, tc.want, ev, response)
		}
	}
	if text, err := os.ReadFile(path); clientTerminalSupported && (err != nil || string(text) != "") {
		t.Fatalf("file = %q, err %v", text, err)
	}
}

func TestApprovalPerPrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cwd := t.TempDir()
	path := filepath.Join(cwd, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	actions := make(chan agentAction, 4)
	incoming := make(chan acpMessage, 4)
	outgoing := make(chan map[string]any, 8)
	events := make(chan event, 8)
	done := make(chan error, 1)
	go func() {
		done <- acpLoop(ctx, cwd, actions, func(e event) { events <- e }, incoming, outgoing, nil, nil)
	}()
	t.Cleanup(func() { cancel(); <-done })
	reply := func(raw string) {
		t.Helper()
		var m acpMessage
		var wire struct{ Params json.RawMessage }
		if json.Unmarshal([]byte(raw), &m) != nil || json.Unmarshal([]byte(raw), &wire) != nil {
			t.Fatal(raw)
		}
		m.JSONRPC = "2.0"
		m.RequestParams = wire.Params
		incoming <- m
	}
	next := func(method string) map[string]any {
		t.Helper()
		select {
		case msg := <-outgoing:
			if got, _ := msg["method"].(string); got != method {
				t.Fatalf("want %q, got %v", method, msg)
			}
			return msg
		case <-ctx.Done():
			t.Fatal("no message for " + method)
		}
		return nil
	}
	expect := func(kind string) event {
		t.Helper()
		select {
		case e := <-events:
			if e.Kind != kind {
				t.Fatalf("want %s got %+v", kind, e)
			}
			return e
		case <-ctx.Done():
			t.Fatal("missing event " + kind)
		}
		return event{}
	}
	config := func(mode string) string {
		return fmt.Sprintf(`"configOptions":[{"type":"select","id":"mode","currentValue":%q,"options":[{"value":"bypass"},{"value":"bypassPermissions"},{"value":"plan"},{"value":"bot"},{"value":"ultra"},{"value":"goal","name":"Bypass"},{"value":"opaque-42","name":"自定义"}]}]`, mode)
	}
	next("initialize")
	reply(`{"id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"other"}}}`)
	next("session/new")
	reply(`{"id":2,"result":{"sessionId":"root",` + config("bypass") + `}}`)
	expect("config")
	expect("ready")
	configure := func(mode, response string) {
		t.Helper()
		actions <- agentAction{Kind: "configure", ID: "mode", Text: mode}
		id := next("session/set_config_option")["id"]
		if response == "error" {
			reply(fmt.Sprintf(`{"id":%d,"error":{"message":"failed"}}`, id))
			expect("config_error")
			return
		}
		reply(fmt.Sprintf(`{"id":%d,"result":{%s}}`, id, response))
		expect("config")
	}
	turn := func(auto bool) {
		t.Helper()
		actions <- agentAction{Kind: "prompt", Text: "test", Prompt: &params{Agent: profile{Name: "test"}, Text: "test", AutoApprove: auto}}
		id := next("session/prompt")["id"]
		reply(`{"id":32,"method":"session/request_permission","params":{"sessionId":"root","toolCall":{"toolCallId":"r","kind":"execute","title":"命令","rawInput":{"command":"rm -rf dir"}},"options":` + permissionOptions + `}}`)
		if !auto {
			e := expect("permission")
			actions <- agentAction{Kind: "permission", ID: e.ID, Text: "no"}
		}
		outcome := next("")["result"].(map[string]any)["outcome"].(map[string]string)
		if auto && outcome["optionId"] != "once" || !auto && outcome["optionId"] != "no" {
			t.Fatal(outcome)
		}
		if auto {
			reply(`{"method":"session/update","params":{"sessionId":"root","update":{"sessionUpdate":"subagent_update","sessionId":"child","title":"Worker"}}}`)
			expect("subagent")
			reply(`{"id":"child-tool","method":"session/request_permission","params":{"sessionId":"child","toolCall":{"toolCallId":"d","kind":"delete"},"options":` + permissionOptions + `}}`)
			if next("")["result"].(map[string]any)["outcome"].(map[string]string)["optionId"] != "once" {
				t.Fatal("missing child permission")
			}
		}
		reply(fmt.Sprintf(`{"id":"read","method":"fs/read_text_file","params":{"sessionId":"root","path":%q}}`, path))
		if !auto {
			e := expect("permission")
			actions <- agentAction{Kind: "permission", ID: e.ID, Text: "reject"}
		}
		if r := next(""); (r["error"] == nil) != auto {
			t.Fatal(r)
		}
		reply(fmt.Sprintf(`{"id":%d,"result":{"stopReason":"end_turn"}}`, id))
		expect("done")
	}
	turn(false)
	turn(true)
	configure("opaque-42", config("opaque-42"))
	turn(true)
	configure("plan", "error")
	turn(true)
	for _, mode := range []string{"plan", "ultra"} {
		reply(fmt.Sprintf(`{"method":"session/update","params":{"sessionId":"root","update":{"sessionUpdate":"current_mode_update","currentModeId":%q}}}`, mode))
		expect("config")
	}
	turn(true)
	turn(false)
	for _, mode := range []string{"bypass", "goal", "bypassPermissions", "bot"} {
		configure(mode, config(mode))
		turn(false)
	}
	// Legacy set_mode uses an empty result on success.
	reply(`{"method":"session/update","params":{"sessionId":"root","update":{"sessionUpdate":"config_option_update","configOptions":[],"modes":{"currentModeId":"plan","availableModes":[{"id":"plan"},{"id":"bypass"}]}}}}`)
	expect("config")
	actions <- agentAction{Kind: "configure", ID: "mode", Text: "bypass"}
	id := next("session/set_mode")["id"]
	reply(fmt.Sprintf(`{"id":%d,"result":{}}`, id))
	expect("config")
	turn(true)
	turn(false)

	actions <- agentAction{Kind: "prompt", Prompt: &params{Agent: profile{Name: "test"}, Text: "many"}, Text: "many"}
	next("session/prompt")
	for i := 0; i < 25; i++ {
		reply(fmt.Sprintf(`{"id":%d,"method":"session/request_permission","params":{"sessionId":"root","options":%s}}`, i, permissionOptions))
		if i < 24 {
			expect("permission")
		}
	}
	if r := next(""); r["error"] == nil {
		t.Fatal("excess permission queued")
	}
	actions <- agentAction{Kind: "permission", ID: "0", Text: "unknown"}
	r := next("")
	if string(r["id"].(json.RawMessage)) != "0" || r["result"].(map[string]any)["outcome"].(map[string]string)["outcome"] != "cancelled" {
		t.Fatal(r)
	}
}

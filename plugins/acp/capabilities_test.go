package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A separate stdio peer checks actual request bodies and writes a temporary
// workspace file so the same test exercises protocol, history and review.
func TestCapabilityPeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "apla-capability-peer" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	read := func(method string) map[string]any {
		var req map[string]any
		if !scan.Scan() || json.Unmarshal(scan.Bytes(), &req) != nil || req["method"] != method {
			os.Exit(3)
		}
		return req["params"].(map[string]any)
	}
	respond := func(id int, body string) { fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", id, body) }
	read("initialize")
	respond(1, `{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"systemPrompt":{}},"promptCapabilities":{"skill":true},"mcpCapabilities":{"http":true}}}`)
	setup := read("session/new")
	blob, _ := json.Marshal(setup)
	if !strings.Contains(string(blob), `"mode":"append"`) || !strings.Contains(string(blob), "standing instruction") || len(setup["mcpServers"].([]any)) != 2 {
		os.Exit(4)
	}
	fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"id","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"skill","type":"skill","input":{"hint":"target"}}]}}}`)
	fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"id","update":{"sessionUpdate":"usage_update","used":0,"size":128000}}}`)
	fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"other","update":{"sessionUpdate":"usage_update","used":1,"size":4}}}`)
	respond(2, `{"sessionId":"id","configOptions":[{"id":"picker","category":"model","type":"select","currentValue":"one","options":[{"group":"models","options":[{"value":"one","name":"First"},{"value":"two","name":"Second"}]}]}],"modes":{"currentModeId":"plan","availableModes":[{"id":"plan","name":"Plan"},{"id":"ask","name":"Ask"}]}}`)
	change := read("session/set_config_option")
	if change["value"] != "two" || change["configId"] != "picker" || change["sessionId"] != "id" {
		os.Exit(5)
	}
	// Refreshing the model picker must leave the legacy mode picker available.
	respond(3, `{"configOptions":[{"id":"picker","category":"model","type":"select","currentValue":"two","options":[{"value":"two","name":"Second"}]}]}`)
	if read("session/set_mode")["modeId"] != "ask" {
		os.Exit(6)
	}
	respond(4, "{}")
	turn := read("session/prompt")
	data, _ := json.Marshal(turn["prompt"])
	if !strings.Contains(string(data), "expanded sample") || strings.Contains(string(data), "standing instruction") || !strings.Contains(string(data), "fixture body") {
		os.Exit(7)
	}
	cwd := setup["cwd"].(string)
	file := filepath.Join(cwd, "example.txt")
	if os.WriteFile(file, []byte("agent edit\n"), 0600) != nil {
		os.Exit(8)
	}
	for _, id := range []int{91, 92} {
		fmt.Printf(`{"jsonrpc":"2.0","id":%d,"method":"fs/read_text_file","params":{"sessionId":"id","path":%q}}`+"\n", id, file)
		var response map[string]any
		if !scan.Scan() || json.Unmarshal(scan.Bytes(), &response) != nil || response["id"] != float64(id) || id == 91 && response["error"] == nil || id == 92 && !strings.Contains(scan.Text(), "agent edit") {
			os.Exit(9)
		}
	}
	fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"id","update":{"sessionUpdate":"usage_update","used":3,"size":100}}}`)
	respond(5, `{"stopReason":"end_turn"}`)
	blocks := read("session/prompt")["prompt"].([]any)
	if len(blocks) != 2 || blocks[0].(map[string]any)["type"] != "skill" || blocks[1].(map[string]any)["text"] != "arg" {
		os.Exit(10)
	}
	respond(6, `{"stopReason":"end_turn"}`)
	scan.Scan()
	os.Exit(0)
}

func TestCapabilitiesEndToEnd(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if err = os.WriteFile(filepath.Join(workspace, "example.txt"), []byte("fixture body\n"), 0600); err != nil {
		t.Fatal(err)
	}
	agent := profile{Name: "Test", Command: exe, Args: []string{"-test.run=^TestCapabilityPeer$", "--", "apla-capability-peer"}}
	if err = saveProfile(agent); err != nil {
		t.Fatal(err)
	}
	c := &chat{workspace: workspace}
	defer c.close()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	p := params{Agent: agent, Folder: workspace}
	call := func(method string) any {
		t.Helper()
		v, err := c.call(ctx, "chat."+method, p)
		if err != nil {
			t.Fatal(method, err)
		}
		return v
	}
	p.Value = `{"prompt":"standing instruction","commands":[{"name":"expand","text":"expanded $ARGUMENTS"}],"mcpServers":[{"name":"local","command":"local-test","args":[]},{"name":"docs","type":"http","url":"http://127.0.0.1:9876/mcp"}]}`
	call("saveExtensions")
	call("connect")
	grants := 0
	poll := func() map[string]event {
		t.Helper()
		seen := map[string]event{}
		for ctx.Err() == nil {
			r := call("poll").(map[string]any)
			p.After = r["after"].(int)
			for _, ev := range r["events"].([]event) {
				seen[ev.Kind] = ev
				if ev.Kind == "error" || r["dead"] == true {
					t.Fatal(ev.Kind, ev.Text)
				}
				if ev.Kind == "permission" {
					grants++
					p.ID = ev.ID
					p.Text = "reject"
					if grants == 2 {
						p.Text = "allow"
					}
					call("permission")
				}
			}
			if r["busy"] == false {
				return seen
			}
		}
		t.Fatal("poll timed out")
		return nil
	}
	first := poll()
	if usage := first["usage"]; usage.Size != 128000 || usage.Used != 0 {
		t.Fatal(usage)
	}
	if len(first["config"].Config) != 2 || len(first["commands"].Commands) != 1 || first["commands"].Commands[0].Hint != "target" {
		t.Fatal(first)
	}
	if rows, err := listChats(workspace, 0, 10, false); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	p.ID, p.Value = "picker", "bogus"
	call("configure")
	if poll()["config_error"].Text == "" {
		t.Fatal("invalid choice accepted")
	}
	p.Value = "two"
	call("configure")
	if cfg := poll()["config"].Config; len(cfg) != 2 || cfg[0].CurrentValue != "two" || len(cfg[0].Options) != 1 || !cfg[1].legacy {
		t.Fatal(cfg)
	}
	p.ID, p.Value = "mode", "ask"
	call("configure")
	if poll()["config"].Config[1].CurrentValue != "ask" {
		t.Fatal("mode not changed")
	}
	p.Text, p.Value, p.References = "/expand sample", "", []string{"example.txt"}
	sent := call("send").(map[string]any)
	p.Thread = sent["thread"].(string)
	p.Revision = 1
	if events := poll(); events["usage"].Used != 3 || grants != 2 || events["done"].Text != "end_turn" {
		t.Fatal(events, grants)
	}
	p.Value = "example.txt"
	patch := call("changes").(map[string]any)["diff"].(string)
	if !strings.Contains(patch, "-fixture body") || !strings.Contains(patch, "+agent edit") {
		t.Fatal(patch)
	}
	p.Text, p.Value, p.References = "/skill arg", "", nil
	call("send")
	p.Revision++
	if poll()["done"].Text != "end_turn" {
		t.Fatal("skill")
	}
	db, err := historyDB(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var id string
	if err = db.QueryRow("SELECT session FROM chats WHERE id=?", p.Thread).Scan(&id); err != nil || id != "id" {
		t.Fatal(id, err)
	}
}

func TestContextUsage(t *testing.T) {
	for _, tc := range []struct {
		raw        string
		used, size int64
	}{
		{`{"used":0,"size":200000}`, 0, 200000},
		{`{"used":32,"size":16}`, 32, 16},
		{`{"usage":{"used":"300","size":"400"}}`, 300, 400},
		{`{"size":{"current":7,"limit":8}}`, 7, 8},
		{`{"inputTokens":9,"contextWindow":10}`, 9, 10},
		{`{"usage":{"input_tokens":11,"context_window":"12"}}`, 11, 12},
		{`{"used":13,"usage":{"window":14}}`, 13, 14},
		{`{"used":-1,"size":20}`, 0, 0},
		{`{"used":7,"size":0}`, 0, 0},
		{`{"used":"unknown","size":20}`, 0, 0},
		{`{"size":42}`, 0, 0},
		{`{"cost":{"amount":1}}`, 0, 0},
	} {
		var u sessionUpdate
		if err := json.Unmarshal([]byte(tc.raw), &u); err != nil {
			t.Fatal(err)
		}
		u.SessionUpdate = "usage_update"
		s := sessionState{usage: event{Kind: "usage", Used: 1, Size: 2}}
		e := s.update(u)
		if tc.size == 0 {
			if e.Kind != "" || s.usage.Size != 2 || s.usage.Used != 1 {
				t.Fatalf("invalid usage erased previous reading %s: %+v", tc.raw, e)
			}
		} else if e.Kind != "usage" || e.Used != tc.used || e.Size != tc.size {
			t.Fatalf("%s: %+v", tc.raw, e)
		}
	}
}

func TestBooleanConfigOption(t *testing.T) {
	var state sessionState
	if err := json.Unmarshal([]byte(`{"configOptions":[{"id":"agent-setting","description":"Agent policy","type":"boolean","currentValue":false},{"id":"picker","type":"select","category":"mode","currentValue":"ask","options":[{"value":"ask"}]}]}`), &state); err != nil {
		t.Fatal(err)
	}
	options := state.options()
	if len(options) != 2 || options[0].CurrentValue != "false" || options[0].Description != "Agent policy" || len(options[0].Options) != 2 {
		t.Fatal(options)
	}
	for _, choice := range options[0].Options {
		method, args := optionRequest(options, "session", agentAction{ID: "agent-setting", Text: choice.Value})
		if method != "session/set_config_option" || args["type"] != "boolean" || args["value"] != (choice.Value == "true") {
			t.Fatal(method, args)
		}
	}
	if method, _ := optionRequest(options, "session", agentAction{ID: "agent-setting", Text: "yes"}); method != "" {
		t.Fatal(method)
	}
}

func TestMixedSessionPickers(t *testing.T) {
	var state sessionState
	if err := json.Unmarshal([]byte(`{"models":{"currentModelId":"one","availableModels":[{"modelId":"one","name":"First"},{"modelId":"two","name":"Second"}]}}`), &state); err != nil {
		t.Fatal(err)
	}
	update := func(raw string) []sessionOption {
		t.Helper()
		var u sessionUpdate
		if err := json.Unmarshal([]byte(raw), &u); err != nil {
			t.Fatal(err)
		}
		return state.update(u).Config
	}
	initial := update(`{"sessionUpdate":"config_option_update","configOptions":[{"type":"select","category":"mode","id":"permission","currentValue":"ask","options":[{"value":"ask"},{"value":"plan"}]}]}`)
	next := update(`{"sessionUpdate":"current_mode_update","currentModeId":"plan"}`)
	if len(next) != 2 || next[0].CurrentValue != "plan" || initial[0].CurrentValue != "ask" {
		t.Fatal(initial, next)
	}
	method, params := optionRequest(next, "chat", agentAction{ID: "model", Text: "two"})
	if method != "session/set_model" || params["modelId"] != "two" || params["sessionId"] != "chat" {
		t.Fatal(method, params)
	}
	update(`{"sessionUpdate":"config_option_update","configOptions":[]}`)
	next = update(`{"sessionUpdate":"current_mode_update","availableModes":[{"id":"ask","name":"Ask"}],"currentModeId":"ask"}`)
	if len(next) != 2 || !next[0].legacy || next[0].CurrentValue != "ask" || next[0].Options[0].Value != "ask" {
		t.Fatal(next)
	}
}

func TestACPArgumentHint(t *testing.T) {
	t.Chdir(t.TempDir())
	if saveProfile(profile{Name: "bad", Command: "solcode", Args: []string{"-- acp"}}) == nil {
		t.Fatal("invalid ACP argument accepted")
	}
}

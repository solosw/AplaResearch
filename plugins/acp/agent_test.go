package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAgentLines(t *testing.T) {
	large := strings.Repeat("x", 5<<20)
	r := bufio.NewReader(strings.NewReader("one\n" + large + "\r\ntwo\n\nlast\r"))
	initial := r.Size()
	for i, want := range []string{"one", large, "two", "", "last"} {
		line, err := readAgentLine(r)
		if line == nil || string(line) != want || (i < 4 && err != nil) || (i == 4 && err != io.EOF) {
			t.Fatalf("line %d: got %d bytes, error %v", i, len(line), err)
		}
		if r.Size() != initial || i > 1 && cap(line) > initial {
			t.Fatal("retained oversized read buffer")
		}
	}
	if line, err := readAgentLine(r); line != nil || err != io.EOF {
		t.Fatalf("expected EOF, got %d bytes, error %v", len(line), err)
	}
}

func TestAgentLineLimit(t *testing.T) {
	input := strings.Repeat("x", maxAgentLine)
	for _, tc := range []struct {
		n      int
		suffix string
		want   error
	}{
		{maxAgentLine - 1, "\n", nil}, {maxAgentLine - 1, "", io.EOF},
		{maxAgentLine, "\n", bufio.ErrTooLong}, {maxAgentLine, "", bufio.ErrTooLong},
	} {
		r := bufio.NewReader(io.MultiReader(strings.NewReader(input[:tc.n]), strings.NewReader(tc.suffix)))
		line, err := readAgentLine(r)
		if err != tc.want || err == bufio.ErrTooLong && line != nil || err != bufio.ErrTooLong && len(line) != tc.n {
			t.Fatalf("length %d suffix %q: got %d bytes, error %v", tc.n, tc.suffix, len(line), err)
		}
	}
}

// Run the test executable as a separate ACP peer. Check the wire format
// independently of the client's decoder, including the type of each ID.
func TestACPStdioPeer(t *testing.T) {
	mode := os.Getenv("APLA_TEST_ACP_PEER")
	if mode == "" {
		return
	}
	check := func(ok bool, detail any) {
		if !ok {
			fmt.Fprintln(os.Stderr, "unexpected ACP request:", detail)
			os.Exit(2)
		}
	}
	in := bufio.NewScanner(os.Stdin)
	read := func(method string) map[string]any {
		check(in.Scan(), "stdin closed")
		var msg map[string]any
		check(json.Unmarshal(in.Bytes(), &msg) == nil && msg["jsonrpc"] == "2.0", in.Text())
		if method != "" {
			check(msg["method"] == method, msg)
		}
		return msg
	}
	respond := func(id any, result string) {
		check(id != nil, "missing request id")
		raw, _ := json.Marshal(id)
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", raw, result)
	}
	init := read("initialize")
	params := init["params"].(map[string]any)
	check(params["protocolVersion"] == float64(1) && params["clientCapabilities"] != nil, params)
	switch mode {
	case "stalled":
		time.Sleep(time.Minute)
	case "exit":
		os.Exit(7)
	case "invalid":
		fmt.Println("broken")
		time.Sleep(time.Minute)
	case "version":
		respond(init["id"], `{"protocolVersion":2}`)
		time.Sleep(time.Minute)
	}
	if strings.HasPrefix(mode, "resume-") {
		canLoad := mode != "resume-unsupported"
		respond(init["id"], fmt.Sprintf(`{"protocolVersion":1,"agentCapabilities":{"loadSession":%t},"agentInfo":{"name":"test peer"}}`, canLoad))
		session := "new-id"
		if mode == "resume-ok" || mode == "resume-error" {
			load := read("session/load")
			check(reflect.DeepEqual(load["params"], map[string]any{"sessionId": "prior-id", "cwd": os.Getenv("APLA_TEST_ACP_CWD"), "mcpServers": []any{}}), load)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"prior-id","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"old reply"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"prior-id","update":{"sessionUpdate":"usage_update","usage":{"used":21,"size":42}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"prior-id","update":{"sessionUpdate":"current_mode_update","currentModeId":"ask","availableModes":[{"id":"ask","name":"Ask"}]}}}`)
			fmt.Println(`{"jsonrpc":"2.0","id":"replayed","method":"session/request_permission","params":{"sessionId":"prior-id","options":[{"optionId":"allow","kind":"allow_once"}]}}`)
			answer := read("")
			check(answer["id"] == "replayed" && reflect.DeepEqual(answer["result"], map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}), answer)
			if mode == "resume-ok" {
				respond(load["id"], "{}")
				session = "prior-id"
			} else {
				fmt.Printf(`{"jsonrpc":"2.0","id":%v,"error":{"code":-32000,"message":"private error"}}`+"\n", load["id"])
			}
		}
		if session == "new-id" {
			create := read("session/new")
			check(reflect.DeepEqual(create["params"], map[string]any{"cwd": os.Getenv("APLA_TEST_ACP_CWD"), "mcpServers": []any{}}), create)
			respond(create["id"], `{"sessionId":"new-id"}`)
		}
		first := "继续"
		if session == "new-id" && mode != "resume-empty" {
			first = "历史摘要\n继续"
		}
		for _, text := range []string{first, "下一轮"} {
			turn := read("session/prompt")
			check(reflect.DeepEqual(turn["params"], map[string]any{"sessionId": session, "prompt": []any{map[string]any{"type": "text", "text": text}}}), turn)
			respond(turn["id"], `{"stopReason":"end_turn"}`)
		}
		time.Sleep(time.Minute)
	}
	respond(init["id"], `{"protocolVersion":1,"agentCapabilities":{},"agentInfo":{"name":"test peer","version":"1"}}`)
	newSession := read("session/new")
	params = newSession["params"].(map[string]any)
	check(params["cwd"] == os.Getenv("APLA_TEST_ACP_CWD") && reflect.DeepEqual(params["mcpServers"], []any{}), params)
	respond(newSession["id"], `{"sessionId":"chat"}`)
	if mode == "blocked" {
		time.Sleep(time.Minute)
	}
	for {
		msg := read("session/prompt")
		params = msg["params"].(map[string]any)
		prompt := params["prompt"].([]any)
		block := prompt[0].(map[string]any)
		check(params["sessionId"] == "chat" && len(prompt) == 1 && block["type"] == "text", msg)
		if text, ok := block["text"].(string); ok && strings.HasPrefix(text, "以下是之前对话的文字记录") {
			check(strings.Contains(text, "你好") && strings.HasSuffix(text, "继续测试") && !strings.Contains(text, "tool1") && !strings.Contains(text, "plan"), text)
			respond(msg["id"], `{"stopReason":"end_turn"}`)
			continue
		}
		switch block["text"] {
		case "first\n第一轮":
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"other","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ignored"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"chat","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"plan"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"chat","update":{"sessionUpdate":"tool_call","toolCallId":"tool1","title":"Read","status":"pending"}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"chat","update":{"sessionUpdate":"tool_call_update","toolCallId":"tool1","status":"completed","content":[]}}}`)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"你好"}}}}`)
		case "error":
			raw, _ := json.Marshal(msg["id"])
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"retry"}}`+"\n", raw)
			continue
		case "slow-cancel", "exit-on-cancel":
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"}}}}`)
			read("session/cancel")
			if block["text"] == "exit-on-cancel" {
				os.Exit(7)
			}
			// Some agents finish a tool before returning the prompt result.
			time.Sleep(3300 * time.Millisecond)
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"chat","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"finished tool"}}}}`)
			fmt.Println(`{"jsonrpc":"2.0","id":8,"method":"session/request_permission","params":{"sessionId":"chat","options":[{"optionId":"yes","kind":"allow_once"}]}}`)
			answer := read("")
			check(answer["id"] == float64(8) && reflect.DeepEqual(answer["result"], map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}), answer)
			respond(msg["id"], `{"stopReason":"cancelled"}`)
			continue
		case "permission", "cancel":
			fmt.Println(`{"jsonrpc":"2.0","id":3,"method":"session/request_permission","params":{"sessionId":"chat","toolCall":{"toolCallId":"tool2","title":"Write"},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"}]}}`)
			if block["text"] == "cancel" {
				cancel := read("session/cancel")
				_, hasID := cancel["id"]
				check(!hasID && cancel["params"].(map[string]any)["sessionId"] == "chat", cancel)
				answer := read("")
				check(answer["id"] == float64(3) && answer["result"].(map[string]any)["outcome"].(map[string]any)["outcome"] == "cancelled", answer)
				respond(msg["id"], `{"stopReason":"cancelled"}`)
				continue
			}
			answer := read("")
			outcome := answer["result"].(map[string]any)["outcome"]
			check(answer["id"] == float64(3) && reflect.DeepEqual(outcome, map[string]any{"outcome": "selected", "optionId": "yes"}), answer)
			fmt.Println(`{"jsonrpc":"2.0","id":"3","method":"session/request_permission","params":{"sessionId":"chat","toolCall":{"toolCallId":"tool3","title":"Delete"},"options":[{"optionId":"yes","name":"Allow","kind":"allow_once"}]}}`)
			answer = read("")
			outcome = answer["result"].(map[string]any)["outcome"]
			check(answer["id"] == "3" && reflect.DeepEqual(outcome, map[string]any{"outcome": "cancelled"}), answer)
		case "again":
		default:
			check(false, msg)
		}
		respond(msg["id"], `{"stopReason":"end_turn"}`)
	}
}

type acpTestClient struct {
	actions chan agentAction
	events  chan event
	done    chan struct{}
	cancel  context.CancelFunc
	cmd     *exec.Cmd
	err     error
}

func startACPTest(t *testing.T, mode, initial string, resume *agentResume) *acpTestClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestACPStdioPeer$")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "APLA_TEST_ACP_PEER="+mode, "APLA_TEST_ACP_CWD="+cmd.Dir)
	cmd.Stderr = os.Stderr
	c := &acpTestClient{actions: make(chan agentAction, 4), events: make(chan event, 16), done: make(chan struct{}), cancel: cancel, cmd: cmd}
	if initial != "" {
		c.actions <- agentAction{Kind: "prompt", Text: initial}
	}
	go func() {
		defer close(c.done)
		c.err = runAgent(ctx, cmd, c.actions, func(e event) {
			select {
			case c.events <- e:
			case <-ctx.Done():
			}
		}, resume)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-c.done:
			if c.cmd.ProcessState == nil {
				t.Error("agent was not reaped")
			}
		case <-time.After(4 * time.Second):
			t.Error("agent failed to exit")
		}
	})
	return c
}

func (c *acpTestClient) expect(t *testing.T, want event) {
	t.Helper()
	select {
	case got := <-c.events:
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	case <-c.done:
		t.Fatalf("waiting for %+v: %v", want, c.err)
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %+v", want)
	}
}

func TestAgentResume(t *testing.T) {
	for _, tt := range []struct {
		mode, id, prefix, wantID string
		fallback                 bool
	}{
		{"resume-ok", "prior-id", "历史摘要\n", "prior-id", false},
		{"resume-error", "prior-id", "历史摘要\n", "new-id", true},
		{"resume-unsupported", "prior-id", "历史摘要\n", "new-id", true},
		{"resume-missing", "", "历史摘要\n", "new-id", true},
		{"resume-empty", "prior-id", "", "new-id", false},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			var sessions []string
			resume := &agentResume{SessionID: tt.id, Context: tt.prefix, OnSession: func(id string) { sessions = append(sessions, id) }}
			c := startACPTest(t, tt.mode, "继续", resume)
			if tt.mode == "resume-ok" {
				c.expect(t, event{Kind: "config", Config: []sessionOption{{ID: "mode", Name: "mode", Category: "mode", Type: "select", CurrentValue: "ask", Options: []sessionChoice{{Value: "ask", Name: "Ask"}}, legacy: true}}})
				c.expect(t, event{Kind: "usage", Used: 21, Size: 42})
			}
			c.expect(t, event{Kind: "ready", Text: "test peer"})
			if tt.fallback {
				c.expect(t, event{Kind: "notice", Text: "未能恢复原会话，已新建会话并使用有限的历史消息作为上下文。"})
			}
			c.expect(t, event{Kind: "done", Text: "end_turn"})
			c.actions <- agentAction{Kind: "prompt", Text: "下一轮"}
			c.expect(t, event{Kind: "done", Text: "end_turn"})
			if !reflect.DeepEqual(sessions, []string{tt.wantID}) {
				t.Fatalf("session callbacks: %v", sessions)
			}
		})
	}
}

func TestCancelDuringLoad(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	actions := make(chan agentAction, 2)
	incoming := make(chan acpMessage, 3)
	outgoing := make(chan map[string]any, 5)
	events := make(chan event, 5)
	done := make(chan error, 1)
	dir := t.TempDir()
	go func() {
		done <- acpLoop(ctx, dir, actions, func(e event) { events <- e }, incoming, outgoing, nil, &agentResume{SessionID: "old", Context: "recent history\n"})
	}()
	reply := func(raw string) {
		t.Helper()
		var m acpMessage
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		incoming <- m
	}
	request := func(method string) map[string]any {
		t.Helper()
		select {
		case msg := <-outgoing:
			if msg["method"] != method {
				t.Fatalf("want %s, got %v", method, msg)
			}
			return msg
		case <-ctx.Done():
			t.Fatal("waiting for " + method)
		}
		return nil
	}
	request("initialize")
	reply(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`)
	request("session/load")
	actions <- agentAction{Kind: "prompt", Text: "must never be sent"}
	actions <- agentAction{Kind: "cancel"}
	select {
	case e := <-events:
		if e.Kind != "done" || e.Text != "cancelled" {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal("missing cancellation")
	}
	reply(`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"no session"}}`)
	request("session/new")
	reply(`{"jsonrpc":"2.0","id":3,"result":{"sessionId":"replacement"}}`)
	actions <- agentAction{Kind: "prompt", Text: "retry"}
	turn := request("session/prompt")
	blocks := turn["params"].(map[string]any)["prompt"].([]map[string]string)
	if len(blocks) != 1 || blocks[0]["text"] != "recent history\nretry" {
		t.Fatal(turn)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAgentTurns(t *testing.T) {
	c := startACPTest(t, "chat", "first\n第一轮", nil)
	c.expect(t, event{Kind: "ready", Text: "test peer"})
	c.expect(t, event{Kind: "thought", Text: "plan"})
	c.expect(t, event{Kind: "tool", ID: "tool1", Text: "Read", Status: "pending"})
	c.expect(t, event{Kind: "tool", ID: "tool1", Status: "completed"})
	c.expect(t, event{Kind: "text", Text: "你好"})
	c.expect(t, event{Kind: "done", Text: "end_turn"})
	c.actions <- agentAction{Kind: "prompt", Text: "error"}
	c.expect(t, event{Kind: "error", Text: "retry"})
	c.actions <- agentAction{Kind: "prompt", Text: "again"}
	c.expect(t, event{Kind: "done", Text: "end_turn"})
	c.cancel()
	select {
	case <-c.done:
		if !errors.Is(c.err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", c.err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("agent not stopped")
	}
}

func TestAgentPermissionAndCancel(t *testing.T) {
	c := startACPTest(t, "chat", "permission", nil)
	c.expect(t, event{Kind: "ready", Text: "test peer"})
	permission := event{Kind: "permission", ID: "3", Text: "Write", Options: []option{{ID: "yes", Name: "Allow", Kind: "allow_once"}}}
	c.expect(t, permission)
	c.actions <- agentAction{Kind: "permission", ID: "stale", Text: "yes"}
	c.actions <- agentAction{Kind: "permission", ID: "3", Text: "yes"}
	c.expect(t, event{Kind: "permission", ID: "3", Text: "Delete", Options: permission.Options})
	c.actions <- agentAction{Kind: "permission", ID: "3"}
	c.expect(t, event{Kind: "done", Text: "end_turn"})
	c.actions <- agentAction{Kind: "prompt", Text: "cancel"}
	c.expect(t, permission)
	c.actions <- agentAction{Kind: "cancel"}
	c.expect(t, event{Kind: "done", Text: "cancelled"})
	c.actions <- agentAction{Kind: "prompt", Text: "again"}
	c.expect(t, event{Kind: "done", Text: "end_turn"})
}

func TestAgentDelayedCancel(t *testing.T) {
	c := startACPTest(t, "chat", "slow-cancel", nil)
	c.expect(t, event{Kind: "ready", Text: "test peer"})
	c.expect(t, event{Kind: "text", Text: "working"})
	c.actions <- agentAction{Kind: "cancel"}
	c.actions <- agentAction{Kind: "cancel"}
	c.expect(t, event{Kind: "text", Text: "finished tool"})
	c.expect(t, event{Kind: "done", Text: "cancelled"})
	c.actions <- agentAction{Kind: "prompt", Text: "again"}
	c.expect(t, event{Kind: "done", Text: "end_turn"})
}

func TestAgentExitDuringCancel(t *testing.T) {
	c := startACPTest(t, "chat", "exit-on-cancel", nil)
	c.expect(t, event{Kind: "ready", Text: "test peer"})
	c.expect(t, event{Kind: "text", Text: "working"})
	c.actions <- agentAction{Kind: "cancel"}
	select {
	case <-c.done:
		if c.err == nil || !strings.Contains(c.err.Error(), "exit status 7") {
			t.Fatalf("expected agent failure, got %v", c.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing agent exit")
	}
}

func TestAgentCloseDuringCancel(t *testing.T) {
	for _, mode := range []string{"stalled", "blocked"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			c := startACPTest(t, mode, strings.Repeat("x", 4<<20), nil)
			if mode == "blocked" {
				c.expect(t, event{Kind: "ready", Text: "test peer"})
			}
			c.actions <- agentAction{Kind: "cancel"}
			if mode == "stalled" {
				c.expect(t, event{Kind: "done", Text: "cancelled"})
			}
			select {
			case <-c.done:
				t.Fatalf("cancel closed the agent: %v", c.err)
			case <-time.After(3300 * time.Millisecond):
			}
			c.cancel()
			select {
			case <-c.done:
				if !errors.Is(c.err, context.Canceled) {
					t.Fatalf("expected shutdown, got %v", c.err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("shutdown did not reap agent")
			}
		})
	}
}

func TestAgentFailure(t *testing.T) {
	for mode, want := range map[string]string{"exit": "exit status 7", "version": "版本 2", "invalid": "ACP 消息无效"} {
		t.Run(mode, func(t *testing.T) {
			c := startACPTest(t, mode, "", nil)
			select {
			case <-c.done:
				if c.err == nil || !strings.Contains(c.err.Error(), want) {
					t.Fatalf("got %v, want %q", c.err, want)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("agent did not exit")
			}
		})
	}
}

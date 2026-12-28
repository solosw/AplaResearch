package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func updateStream(t *testing.T) func(string, string) []event {
	t.Helper()
	var router updateRouter
	return func(sid, update string) []event {
		t.Helper()
		var msg acpMessage
		wire := fmt.Sprintf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":%s}}`, sid, update)
		if err := json.Unmarshal([]byte(wire), &msg); err != nil {
			t.Fatal(err)
		}
		var events []event
		router.route(msg, "main", sid != "", func(e event) { events = append(events, e) })
		return events
	}
}

func TestUpdateSessionTree(t *testing.T) {
	send := updateStream(t)
	const start = `{"sessionUpdate":"subagent_update","sessionId":"child","title":"Review","state":{"state":"running"}}`
	const stream = `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"work"}}`
	for _, sid := range []string{"", "unrelated", "child"} {
		if len(send(sid, start)) > 0 || len(send(sid, stream)) > 0 {
			t.Fatalf("unrelated session %s accepted", sid)
		}
	}
	first := send("main", start)[0]
	if first.Kind != "subagent" || first.ID == "" || first.Text != "Review" || first.ParentID != "" || first.Status != "in_progress" {
		t.Fatal(first)
	}
	nested := send("child", `{"sessionUpdate":"subagent_spawned","subagentSessionId":"other","name":"Worker","task":"Inspect"}`)[0]
	if nested.ParentID != first.ID || nested.ID == first.ID || !strings.Contains(nested.Detail, "Inspect") {
		t.Fatal(nested)
	}
	if len(send("other", start)) != 0 || len(send("child", start)) != 0 || len(send("main", `{"sessionUpdate":"subagent_update","sessionId":"other"}`)) != 0 {
		t.Fatal("reparented or cyclic session")
	}
	for _, c := range []struct{ sid, id string }{{"child", first.ID}, {"other", nested.ID}} {
		got := send(c.sid, stream)[0]
		if got.Kind != "subagent" || got.ID != c.id || got.Detail != "work" {
			t.Fatal(got)
		}
		if len(send(c.sid, `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"hidden"}}`)) != 0 {
			t.Fatal("stored child thought")
		}
		got = send(c.sid, fmt.Sprintf(`{"sessionUpdate":"tool_call","toolCallId":"t","title":%q}`, c.sid))[0]
		if got.ID != c.id || got.Status != "" {
			t.Fatal(got)
		}
	}
	for _, sid := range []string{"child", "other"} {
		got := send(sid, `{"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed"}`)[0]
		if got.Kind != "subagent" || !strings.Contains(got.Detail, sid) || got.Status != "" {
			t.Fatal(got)
		}
	}
	if got := send("main", stream)[0]; got.Kind != "text" || got.Text != "work" {
		t.Fatal(got)
	}
	if got := send("main", `{"sessionUpdate":"session_message_chunk","messageId":"msg","senderSessionId":"child","content":{"type":"text","text":"report"}}`)[0]; got.ID != first.ID || got.Detail != "report" {
		t.Fatal(got)
	}
	if got := send("main", `{"sessionUpdate":"session_message_chunk","messageId":"msg","content":{"type":"text","text":" continues"}}`)[0]; got.ID != first.ID || got.Detail != " continues" {
		t.Fatal(got)
	}
	if got := send("child", `{"sessionUpdate":"subagent_state_update","subagentSessionId":"other","state":"completed"}`)[0]; got.Status != "completed" || got.ID != nested.ID || len(send("other", stream)) != 0 {
		t.Fatal(got)
	}
	if got := send("child", `{"sessionUpdate":"state_update","state":"idle","stopReason":"cancelled"}`)[0]; got.Status != "failed" {
		t.Fatal(got)
	}
	if got := send("main", start)[0]; got.Status != "in_progress" {
		t.Fatal(got)
	}
	if got := send("main", `{"sessionUpdate":"subagent_update","sessionId":"child","state":{"state":"idle","stopReason":"end_turn"}}`)[0]; got.Status != "completed" || got.Text != "Review" {
		t.Fatal(got)
	}
}

func TestWrappedTaskActivity(t *testing.T) {
	send := updateStream(t)
	got := send("main", `{"sessionUpdate":"tool_call","toolCallId":"t","rawInput":{"name":"functions.Task","arguments":{"description":"Check tests","prompt":"Inspect results"}}}`)
	if len(got) != 1 || got[0].Kind != "subagent" || got[0].Text != "Check tests" || got[0].Status != "in_progress" || !strings.Contains(got[0].Detail, "Inspect results") {
		t.Fatal(got)
	}
}

func TestUpdateClaudeDelegation(t *testing.T) {
	send := updateStream(t)
	first := send("main", `{"sessionUpdate":"tool_call","toolCallId":"task","kind":"other","_meta":{"claudeCode":{"toolName":"Task"}},"rawInput":{"description":"Check","prompt":"Check files"}}`)[0]
	if first.Kind != "subagent" || first.Text != "Check" || !strings.Contains(first.Detail, "Check files") {
		t.Fatal(first)
	}
	worker := send("main", `{"sessionUpdate":"tool_call","toolCallId":"worker","name":"Agent","_meta":{"claudeCode":{"parentToolUseId":"task"}}}`)[0]
	if worker.ParentID != first.ID || worker.ID == first.ID {
		t.Fatal(worker)
	}
	if len(send("main", `{"sessionUpdate":"tool_call","toolCallId":"task","name":"Agent","_meta":{"claudeCode":{"parentToolUseId":"worker"}}}`)) != 0 {
		t.Fatal("cycle accepted")
	}
	for _, s := range []string{
		`{"sessionUpdate":"tool_call","toolCallId":"t","title":"Read","_meta":{"claudeCode":{"parentToolUseId":"worker"}}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"t","status":"completed"}`,
		`{"sessionUpdate":"agent_message_chunk","_meta":{"claudeCode":{"parentToolUseId":"worker"}},"content":{"text":"answer"}}`,
	} {
		if got := send("main", s)[0]; got.Kind != "subagent" || got.ID != worker.ID || got.Status != "" || got.Detail == "" {
			t.Fatal(got)
		}
	}
	if got := send("main", `{"sessionUpdate":"tool_call_update","toolCallId":"worker","rawOutput":"Done","status":"success"}`)[0]; got.ParentID != first.ID || got.Status != "completed" || got.Detail != "Done" {
		t.Fatal(got)
	}
}

func TestUpdatePlanFormats(t *testing.T) {
	send := updateStream(t)
	for _, sample := range []struct{ wire, content, status string }{
		{`{"sessionUpdate":"plan","entries":[{"content":"Review","status":"completed"}]}`, "Review", "completed"},
		{`{"sessionUpdate":"plan_update","plan":{"entries":[{"step":"Inspect","status":"in-progress"}]}}`, "Inspect", "in_progress"},
		{`{"sessionUpdate":"todo_update","todos":["Investigate"]}`, "Investigate", "pending"},
		{`{"sessionUpdate":"tool_call","toolCallId":"x","rawInput":"{\"name\":\"functions.TodoWrite\",\"arguments\":{\"todos\":[{\"title\":\"Check\",\"status\":\"DONE\"}]}}"}`, "Check", "completed"},
		{`{"sessionUpdate":"tool_call_update","toolCallId":"x","raw_output":{"todos":[{"content":"Report","status":"current"}]}}`, "Report", "in_progress"},
		{`{"sessionUpdate":"tool_call_update","toolCallId":"y","content":[{"type":"content","content":{"type":"text","text":"{\"ok\":true,\"todos\":[\"Run tests\"]}"}}]}`, "Run tests", "pending"},
	} {
		es := send("main", sample.wire)
		e := es[len(es)-1]
		if e.Kind != "plan" || !reflect.DeepEqual(e.Entries, []planEntry{{Content: sample.content, Status: sample.status}}) {
			t.Fatalf("%v for %s", es, sample.wire)
		}
	}
	if es := send("main", `{"sessionUpdate":"todo_update","todos":[]}`); len(es) != 1 || es[0].Kind != "plan" || len(es[0].Entries) != 0 {
		t.Fatal(es)
	}
	for _, s := range []string{
		`{"sessionUpdate":"tool_call_update","toolCallId":"x","status":"failed","rawOutput":{"todos":["no"]}}`,
		`{"sessionUpdate":"tool_call_update","toolCallId":"x","rawOutput":{"ok":false,"todos":[]}}`,
		`{"sessionUpdate":"plan","entries":[null,{},4]}`,
	} {
		for _, e := range send("main", s) {
			if e.Kind == "plan" {
				t.Fatal(e)
			}
		}
	}
}

func TestUpdateToolDetails(t *testing.T) {
	send := updateStream(t)
	es := send("main", `{"sessionUpdate":"tool_call","toolCallId":"x","title":"edit","content":[{"type":"diff","path":"example.txt","oldText":"before\n","newText":"after\n"}],"rawInput":{"password":"secret-value","file":"example.txt"},"rawOutput":"bearer abcdefghijkl"}`)
	detail := es[0].Detail
	if strings.Contains(detail, "secret-value") || strings.Contains(detail, "abcdefghijkl") || !strings.Contains(detail, "-before\n+after") || !strings.Contains(detail, "example.txt") {
		t.Fatal(detail)
	}
	text := strings.Repeat("中", 80000)
	raw, _ := json.Marshal(text)
	u := sessionUpdate{RawInput: raw, RawOutput: raw}
	if got := u.detail(); len(got) > 16<<10 || !utf8.ValidString(got) {
		t.Fatal(len(got))
	}
}

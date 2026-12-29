package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Session-specific fields shared by ACP v1, the subagent RFD and older adapters.
type updateFields struct {
	ID, Name, ToolName, SessionID, SubagentSessionID                              string
	Task, Description, MessageID, SenderSessionID, RecipientSessionID, StopReason string
	State, Plan, Todos, Items, TodoItems, Steps, Tasks                            json.RawMessage
	Input                                                                         json.RawMessage
	LegacyInput                                                                   json.RawMessage `json:"raw_input"`
	LegacyOutput                                                                  json.RawMessage `json:"raw_output"`
}

// ACP permits the same tool call ID in different sessions. Only a declaration
// on a known parent can make an independent session part of this conversation.
type updateRouter struct {
	mediaCount, imageCount int
	root                   string
	children               map[string]*childSession
	tools                  map[string]toolRoute
	peers                  map[string]*childSession
}

type childSession struct {
	id, parent, title, status string
	terminal                  bool
}

type toolRoute struct {
	parent, title string
	agent, todo   bool
}

func (r *updateRouter) route(msg acpMessage, session string, active bool, emit func(event)) {
	if !active || session == "" {
		return
	}
	if r.root != session {
		*r = updateRouter{root: session, children: make(map[string]*childSession), tools: make(map[string]toolRoute), peers: make(map[string]*childSession)}
	}
	sid, u := msg.Params.SessionID, msg.Params.Update
	child := r.children[sid]
	if sid != session && (child == nil || child.terminal) {
		return
	}
	var parent string
	if child != nil {
		parent = child.id
	}
	switch u.SessionUpdate {
	case "subagent_update", "subagent_spawned", "subagent_state_update":
		r.declare(parent, u, emit)
		return
	case "state_update":
		if child != nil {
			child.state(u.State, u.StopReason, false)
			emit(child.activity(""))
		}
		return
	}
	var meta struct {
		ClaudeCode struct{ ParentToolUseID, ToolName string }
	}
	json.Unmarshal(u.Meta, &meta)
	if id := meta.ClaudeCode.ParentToolUseID; id != "" {
		if !validUpdateID(id) {
			return
		}
		parent = toolAgentID(sid, id)
	}
	switch u.SessionUpdate {
	case "tool_call", "tool_call_update":
		r.tool(sid, parent, meta.ClaudeCode.ToolName, u, emit)
	case "plan", "plan_update", "todo_update":
		if parent == "" {
			publishPlan(firstPayload(u.Plan, u.Entries, u.Todos, u.Items, u.TodoItems, u.Steps, u.Tasks), emit)
		}
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk", "session_message", "session_message_chunk":
		if u.SessionUpdate == "session_message" || u.SessionUpdate == "session_message_chunk" {
			if !validUpdateID(u.MessageID) {
				return
			}
			if parent == "" {
				peer := r.children[u.SenderSessionID]
				if peer == nil {
					peer = r.children[u.RecipientSessionID]
				}
				if u.SenderSessionID == "" && u.RecipientSessionID == "" {
					peer = r.peers[u.MessageID]
				}
				if peer == nil || peer.terminal || r.peers[u.MessageID] != nil && r.peers[u.MessageID] != peer {
					return
				}
				if len(r.peers) < 1024 {
					r.peers[u.MessageID] = peer
				}
				parent = peer.id
			}
		}
		if u.SessionUpdate == "agent_message_chunk" {
			r.routeContent(u.Content, parent, true, emit)
			return
		}
		text := contentText(u.Content)
		if text == "" {
			return
		}
		if parent != "" {
			// A child transcript is persisted. Do not turn private reasoning into a
			// permanent child message or mix it with the main assistant's stream.
			if u.SessionUpdate == "agent_thought_chunk" {
				return
			}
			if u.SessionUpdate == "user_message_chunk" {
				text = "\n任务 · " + text + "\n"
			}
			emit(event{Kind: "subagent", ID: parent, Detail: updateText(text, 12<<10)})
			return
		}
		if u.SessionUpdate == "agent_thought_chunk" {
			emit(event{Kind: "thought", Text: text})
		}
	}
}

func (c *childSession) activity(detail string) event {
	return event{Kind: "subagent", ID: c.id, ParentID: c.parent, Text: c.title, Status: c.status, Detail: detail}
}

func validUpdateID(id string) bool { return id != "" && len(id) <= 512 && archiveText(id) == id }

func (r *updateRouter) declare(parent string, u sessionUpdate, emit func(event)) {
	id := u.SubagentSessionID
	if u.SessionUpdate == "subagent_update" {
		id = u.SessionID
	}
	if !validUpdateID(id) || id == r.root {
		return
	}
	c := r.children[id]
	legacyState := u.SessionUpdate == "subagent_state_update"
	if c == nil {
		if legacyState || len(r.children) >= 256 {
			return
		}
		c = &childSession{id: "session:" + id, parent: parent, status: "in_progress"}
		r.children[id] = c
	} else if c.parent != parent || c.terminal {
		return
	}
	// A registered session never changes parent, preventing cycles and reparenting.
	title := cmp.Or(u.Title, u.Name, c.title, u.Description)
	c.title = updateText(title, 512)
	if len(u.State) > 0 {
		c.state(u.State, u.StopReason, legacyState)
	}
	detail := cmp.Or(u.Task, u.Description)
	if detail != "" && detail != title {
		detail = updateText(detail, 4096) + "\n"
	} else {
		detail = ""
	}
	emit(c.activity(detail))
}

func (c *childSession) state(raw json.RawMessage, reason string, legacy bool) {
	var state struct{ State, StopReason string }
	if json.Unmarshal(raw, &state) != nil {
		json.Unmarshal(raw, &state.State)
	}
	if state.State == "idle" {
		switch cmp.Or(state.StopReason, reason) {
		case "cancelled", "error", "refusal", "refused":
			c.status = "failed"
		default:
			c.status = "completed"
		}
	} else if status := updateStatus(state.State); status != "" {
		c.status = status
	}
	c.terminal = legacy && (c.status == "failed" || c.status == "completed")
}

func updateStatus(raw string) string {
	switch strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), "-", "_") {
	case "done", "complete", "completed", "success", "succeeded":
		return "completed"
	case "inprogress", "in_progress", "active", "running", "working", "current", "requires_action":
		return "in_progress"
	case "failed", "error", "cancelled", "disconnected":
		return "failed"
	case "pending":
		return "pending"
	}
	return ""
}

func toolAgentID(sid, id string) string {
	return fmt.Sprintf("tool:%d:%s%s", len(sid), sid, id)
}

func (r *updateRouter) tool(sid, parent, metaName string, u sessionUpdate, emit func(event)) {
	id := cmp.Or(u.ToolCallID, u.ID)
	if !validUpdateID(id) {
		return
	}
	key := toolAgentID(sid, id)
	t, known := r.tools[key]
	if known && u.SessionUpdate == "tool_call_update" {
		if strings.HasPrefix(parent, "tool:") && t.parent != parent {
			return
		}
		parent = t.parent
	} else {
		t = toolRoute{parent: parent}
	}
	input := payloadMap(firstPayload(u.RawInput, u.LegacyInput, u.Input))
	name := cmp.Or(u.Name, u.ToolName, metaName, payloadString(input["name"]), u.Title)
	title := updateText(cmp.Or(u.Title, u.Name, u.ToolName, metaName), 512)
	t.title = cmp.Or(title, t.title)
	status := updateStatus(u.Status)
	switch strings.ToLower(strings.NewReplacer("_", "", ".", "", "-", "").Replace(name)) {
	case "todowrite", "functionstodowrite":
		t.todo = true
	case "task", "agent", "subagent", "functionstask", "functionsagent", "functionssubagent":
		t.agent = true
	}
	if strings.EqualFold(u.Kind, "agent") || strings.EqualFold(u.Kind, "task") {
		t.agent = true
	}
	if t.agent {
		// Metadata can reference a delegation before its own tool call arrives.
		for cursor, depth := parent, 0; cursor != ""; depth++ {
			if cursor == key || depth > 32 {
				return
			}
			cursor = r.tools[cursor].parent
		}
		if args := payloadMap(firstPayload(input["arguments"], input["args"])); args != nil {
			input = args
		}
		t.title = cmp.Or(updateText(payloadString(input["description"]), 512), t.title)
		detail := payloadString(input["prompt"])
		if detail != "" {
			detail += "\n"
		}
		if status == "completed" || status == "failed" {
			detail += cmp.Or(contentText(u.Content), payloadString(firstPayload(u.RawOutput, u.LegacyOutput)))
		}
		if status == "" && !known {
			status = "in_progress"
		}
		emit(event{Kind: "subagent", ID: key, ParentID: parent, Text: t.title, Status: status, Detail: updateText(detail, 12<<10)})
	} else if parent != "" {
		// A nested tool's status never finishes the enclosing subagent.
		emit(event{Kind: "subagent", ID: parent, Detail: "\n工具 · " + cmp.Or(t.title, id) + " " + status + "\n"})
	} else {
		emit(event{Kind: "tool", ID: id, Text: title, Status: status, Detail: u.detail()})
		if status != "failed" {
			t.plan(u, input, emit)
		}
	}
	if t.agent {
		parent = key
	}
	r.routeContent(u.Content, parent, false, emit)
	if known || len(r.tools) < 4096 {
		r.tools[key] = t
	}
}

func (t toolRoute) plan(u sessionUpdate, input map[string]json.RawMessage, emit func(event)) {
	if t.todo && u.SessionUpdate == "tool_call" {
		args := payloadMap(firstPayload(input["arguments"], input["args"]))
		publishPlan(firstPayload(args["todos"], input["todos"]), emit)
	}
	if u.SessionUpdate != "tool_call_update" {
		return
	}
	result := payloadMap(firstPayload(u.RawOutput, u.LegacyOutput))
	if result == nil && bytes.Contains(u.Content, []byte("todos")) {
		result = payloadMap(json.RawMessage(contentText(u.Content)))
	}
	if string(result["ok"]) == "false" {
		return
	}
	if nested := payloadMap(result["content"]); nested != nil {
		result = nested
	}
	if ok := string(result["ok"]); ok == "true" || (t.todo && ok != "false") {
		publishPlan(result["todos"], emit)
	}
}

func publishPlan(raw json.RawMessage, emit func(event)) {
	if nested := payloadMap(raw); nested != nil {
		raw = firstPayload(nested["entries"], nested["items"], nested["todos"], nested["todoItems"], nested["steps"], nested["tasks"])
	}
	var rows []json.RawMessage
	if len(raw) > 1<<20 || json.Unmarshal(raw, &rows) != nil || rows == nil {
		return
	}
	e := event{Kind: "plan"}
	remaining := 12 << 10
	for _, row := range rows {
		var item struct{ Content, Title, Text, Description, Name, Task, Step, Summary, Priority, Status string }
		if json.Unmarshal(row, &item) != nil {
			json.Unmarshal(row, &item.Content)
		}
		text := strings.TrimSpace(cmp.Or(item.Content, item.Title, item.Text, item.Description, item.Name, item.Task, item.Step, item.Summary))
		if text == "" {
			continue
		}
		status := updateStatus(item.Status)
		if status != "completed" && status != "in_progress" {
			status = "pending"
		}
		if item.Priority != "high" && item.Priority != "medium" && item.Priority != "low" {
			item.Priority = ""
		}
		text = updateText(text, min(remaining, 2048))
		e.Entries = append(e.Entries, planEntry{Content: text, Status: status, Priority: item.Priority})
		remaining -= len(text)
		if remaining <= 0 || len(e.Entries) >= 128 {
			break
		}
	}
	if len(rows) == 0 || len(e.Entries) > 0 {
		emit(e)
	}
}

func firstPayload(values ...json.RawMessage) json.RawMessage {
	for _, v := range values {
		if len(v) > 0 && string(v) != "null" {
			return v
		}
	}
	return nil
}

func payloadString(raw json.RawMessage) string {
	var text string
	json.Unmarshal(raw, &text)
	return text
}

func payloadMap(raw json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return nil
	}
	if raw[0] == '"' {
		raw = json.RawMessage(payloadString(raw))
	}
	var obj map[string]json.RawMessage
	json.Unmarshal(raw, &obj)
	return obj
}

func updateText(text string, limit int) string {
	if len(text) > limit {
		for !utf8.RuneStart(text[limit]) {
			limit--
		}
		text = text[:limit] + "…"
	}
	return archiveText(text)
}

func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var blocks []json.RawMessage
	if raw[0] == '[' {
		if json.Unmarshal(raw, &blocks) != nil {
			return ""
		}
	} else {
		blocks = []json.RawMessage{raw}
	}
	var out strings.Builder
	budget := changeDiffBudget
	for _, block := range blocks {
		var b struct {
			Type, Text, Path, OldText, NewText string
			Content                            struct{ Type, Text string }
		}
		if json.Unmarshal(block, &b) != nil {
			continue
		}
		switch b.Type {
		case "diff":
			if len(b.OldText)+len(b.NewText) > 256<<10 {
				out.WriteString("[差异过大]")
				continue
			}
			patch := changeDiff(changeFile{Path: b.Path}, b.OldText, b.NewText, &budget, true)
			out.WriteString(patch.text)
		case "content", "text", "":
			if b.Content.Type == "text" || b.Content.Type == "" {
				out.WriteString(cmp.Or(b.Content.Text, b.Text))
			}
		}
		if out.Len() > 128<<10 {
			break
		}
	}
	return out.String()
}

func (u sessionUpdate) detail() string {
	var parts []string
	for i, raw := range []json.RawMessage{firstPayload(u.RawInput, u.LegacyInput, u.Input), firstPayload(u.RawOutput, u.LegacyOutput)} {
		if len(raw) == 0 {
			continue
		}
		text := payloadString(raw)
		if raw[0] != '"' {
			var pretty bytes.Buffer
			if len(raw) <= 16<<10 && bytes.Count(raw, []byte("{"))+bytes.Count(raw, []byte("[")) < 128 && json.Indent(&pretty, raw, "", "  ") == nil {
				text = pretty.String()
			} else {
				text = string(raw)
			}
		}
		if text != "" {
			parts = append(parts, []string{"输入", "输出"}[i]+"\n"+updateText(text, 4096))
		}
	}
	if content := contentText(u.Content); content != "" {
		parts = append(parts, updateText(content, 8192))
	}
	return strings.Join(parts, "\n\n")
}

package main

import "encoding/json"

// Authorize only the requested action. Never pick a lasting grant, answer a
// question, or let a tool change the mode on the user's behalf.
func singleUsePermission(msg acpMessage) string {
	t := msg.Params.ToolCall
	if t.ToolCallID == "" || t.Kind == "switch_mode" || t.Status != "" && t.Status != "pending" && t.Status != "in_progress" {
		return ""
	}
	for _, raw := range []json.RawMessage{t.RawInput, t.Input, t.LegacyInput, t.Meta} {
		var fields struct{ Question, Questions json.RawMessage }
		if len(raw) > 0 && json.Unmarshal(raw, &fields) == nil && (fields.Question != nil || fields.Questions != nil) {
			return ""
		}
	}
	choice := ""
	seen := make(map[string]bool)
	for _, o := range msg.Params.Options {
		if o.OptionID == "" || seen[o.OptionID] {
			return ""
		}
		seen[o.OptionID] = true
		switch o.Kind {
		case "allow_once":
			if choice != "" {
				return ""
			}
			choice = o.OptionID
		case "reject_once", "allow_always", "reject_always":
		default:
			return ""
		}
	}
	return choice
}

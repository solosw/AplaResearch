package gatewaywire

import "strconv"

func (s *stream) responseItem(key string, item object, done bool) error {
	switch item["type"] {
	case "reasoning":
		return nil
	case "function_call":
		if !id(item["call_id"]) || !id(item["name"]) {
			return invalid
		}
		text, ok := item["arguments"].(string)
		if !ok && item["arguments"] != nil {
			return invalid
		}
		return s.add(key, part{kind: "call", name: str(item["name"]), callID: str(item["call_id"]), text: text}, true, done)
	case "message":
		if item["role"] != nil && item["role"] != "assistant" {
			return unsupported
		}
		if item["content"] != nil && list(item["content"]) == nil {
			return invalid
		}
		for j, raw := range list(item["content"]) {
			p, e := parsePart(responses, obj(raw))
			if e != nil {
				return e
			}
			if p.kind != "text" {
				return unsupported
			}
			if err := s.add(key+"/"+strconv.Itoa(j), p, true, done); err != nil {
				return err
			}
		}
		return nil
	default:
		return unsupported
	}
}
func (s *stream) responsesFrame(event string, m object) error {
	key, e := index(m["output_index"])
	if e != nil {
		return e
	}
	ci, e := index(m["content_index"])
	if e != nil {
		return e
	}
	r := obj(m["response"])
	switch event {
	case "response.reasoning_summary_part.added", "response.reasoning_summary_part.done",
		"response.reasoning_summary_text.delta", "response.reasoning_summary_text.done",
		"response.reasoning_text.delta", "response.reasoning_text.done":
		return nil
	case "response.created", "response.in_progress", "response.queued":
		if !s.started && r != nil {
			if e := s.r.meta(r); e != nil {
				return e
			}
			if e := s.r.usage.read(responses, r["usage"]); e != nil {
				return e
			}
			return s.start()
		}
		return nil
	case "response.output_item.added", "response.output_item.done":
		return s.responseItem(key, obj(m["item"]), event == "response.output_item.done")
	case "response.content_part.added", "response.content_part.done":
		p, e := parsePart(responses, obj(m["part"]))
		if e != nil {
			return e
		}
		if p.kind != "text" {
			return unsupported
		}
		return s.add(key+"/"+ci, p, true, event == "response.content_part.done")
	case "response.output_text.delta", "response.output_text.done":
		full := event == "response.output_text.done"
		field := "delta"
		if full {
			field = "text"
		}
		text, ok := m[field].(string)
		if !ok {
			return invalid
		}
		return s.add(key+"/"+ci, part{kind: "text", text: text}, full, full)
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		full := event == "response.function_call_arguments.done"
		field := "delta"
		if full {
			field = "arguments"
		}
		text, ok := m[field].(string)
		if !ok {
			return invalid
		}
		// Release the next queued Anthropic block as soon as arguments
		// finish. Some sources only supply call metadata on output_item.done.
		b := s.keys[key]
		done := full && b != nil && b.callID != "" && b.name != "" && text != ""
		return s.add(key, part{kind: "call", text: text, name: str(m["name"]), callID: str(m["call_id"])}, full, done)
	case "response.completed", "response.incomplete":
		if r == nil {
			return invalid
		}
		if !s.started {
			if e := s.r.meta(r); e != nil {
				return e
			}
		}
		if r["error"] != nil || r["status"] == "failed" || r["status"] == "cancelled" {
			return s.failure(obj(r["error"]))
		}
		if r["status"] != nil && r["status"] != "completed" && r["status"] != "incomplete" {
			return incomplete
		}
		if e := s.r.usage.read(responses, r["usage"]); e != nil {
			return e
		}
		s.r.stop = "completed"
		if event == "response.incomplete" || r["status"] == "incomplete" {
			s.r.stop = str(obj(r["incomplete_details"])["reason"])
			if s.r.stop == "" {
				return invalid
			}
		}
		if r["output"] != nil && list(r["output"]) == nil {
			return invalid
		}
		for i, item := range list(r["output"]) {
			if e := s.responseItem(strconv.Itoa(i), obj(item), true); e != nil {
				return e
			}
		}
		return s.finish()
	case "response.failed", "response.cancelled":
		return s.failure(obj(r["error"]))
	default:
		return unsupported
	}
}

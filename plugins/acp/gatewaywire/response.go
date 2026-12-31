package gatewaywire

import (
	"fmt"
	"strings"
	"time"
)

type usage struct{ input, output, cached, created, reasoning int64 }

func (u *usage) read(api string, v any) error {
	if v == nil {
		return nil
	}
	m := obj(v)
	if m == nil {
		return invalid
	}
	in, out := "input_tokens", "output_tokens"
	if api == chat {
		in, out = "prompt_tokens", "completion_tokens"
	}
	for _, p := range []struct {
		k   string
		n   *int64
		src object
	}{{in, &u.input, m}, {out, &u.output, m}, {"cache_read_input_tokens", &u.cached, m}, {"cache_creation_input_tokens", &u.created, m}, {"cached_tokens", &u.cached, obj(m[in+"_details"])}, {"reasoning_tokens", &u.reasoning, obj(m[out+"_details"])}} {
		if n := p.src[p.k]; n != nil {
			val, ok := integer(n)
			if !ok {
				return invalid
			}
			*p.n = val
		}
	}
	return nil
}
func (u usage) wire(from, to string) object {
	if from == anthropic {
		u.input += u.cached + u.created
	}
	if to == anthropic {
		if u.cached > u.input {
			u.cached = u.input
		}
		return object{"input_tokens": u.input - u.cached, "output_tokens": u.output, "cache_read_input_tokens": u.cached, "cache_creation_input_tokens": 0}
	}
	in, out := "input_tokens", "output_tokens"
	if to == chat {
		in, out = "prompt_tokens", "completion_tokens"
	}
	m := object{in: u.input, out: u.output, "total_tokens": u.input + u.output}
	if u.cached > 0 || to == responses {
		m[in+"_details"] = object{"cached_tokens": u.cached}
	}
	if u.reasoning > 0 || to == responses {
		m[out+"_details"] = object{"reasoning_tokens": u.reasoning}
	}
	return m
}

type reply struct {
	id, model, stop string
	created         int64
	parts           []part
	usage           usage
}

func (r *reply) meta(m object) error {
	for k, p := range map[string]*string{"id": &r.id, "model": &r.model} {
		if m[k] != nil {
			if !id(m[k]) {
				return invalid
			}
			*p = str(m[k])
		}
	}
	for _, k := range []string{"created", "created_at"} {
		if n, ok := integer(m[k]); ok {
			r.created = n
		}
	}
	return nil
}
func (r *reply) defaults() {
	if r.created == 0 {
		r.created = time.Now().Unix()
	}
	if r.id == "" {
		r.id = fmt.Sprintf("gw_%d", time.Now().UnixNano())
	}
	if r.model == "" {
		r.model = "unknown"
	}
}
func (r *reply) finish(to string) (string, error) {
	switch r.stop {
	case "length", "max_tokens", "max_output_tokens", "model_context_window_exceeded":
		switch to {
		case chat:
			return "length", nil
		case anthropic:
			return "max_tokens", nil
		default:
			return "max_output_tokens", nil
		}
	case "refusal", "content_filter":
		if to == anthropic {
			return "refusal", nil
		}
		return "content_filter", nil
	case "tool_use", "tool_calls", "end_turn", "stop_sequence", "stop", "completed", "":
		tool := false
		for _, p := range r.parts {
			if p.kind == "call" {
				tool = true
			}
		}
		if !tool && (r.stop == "tool_use" || r.stop == "tool_calls") {
			return "", invalid
		}
		if to == responses {
			return "completed", nil
		}
		if to == anthropic {
			if tool {
				return "tool_use", nil
			}
			return "end_turn", nil
		}
		if tool {
			return "tool_calls", nil
		}
		return "stop", nil
	default:
		return "", unsupported
	}
}
func (r *reply) readOutput(api string, m object) error {
	if err := r.meta(m); err != nil {
		return err
	}
	if err := r.usage.read(api, m["usage"]); err != nil {
		return err
	}
	switch api {
	case chat:
		if len(list(m["choices"])) != 1 {
			return unsupported
		}
		c := obj(list(m["choices"])[0])
		r.stop = str(c["finish_reason"])
		msg := obj(c["message"])
		if msg == nil {
			return invalid
		}
		if msg["role"] == nil {
			msg["role"] = "assistant"
		}
		if msg["role"] != "assistant" {
			return invalid
		}
		t, e := parseTurn(api, msg)
		if e != nil {
			return e
		}
		r.parts = t.parts
	case anthropic:
		r.stop = str(m["stop_reason"])
		content := m["content"]
		if blocks := list(content); blocks != nil {
			content = visibleBlocks(blocks)
		}
		p, e := contentParts(api, content)
		if e != nil {
			return e
		}
		r.parts = p
	case responses:
		r.stop = str(m["status"])
		if r.stop == "incomplete" {
			r.stop = str(obj(m["incomplete_details"])["reason"])
			if r.stop == "" {
				return invalid
			}
		}
		if list(m["output"]) == nil {
			return invalid
		}
		for _, v := range list(m["output"]) {
			item := obj(v)
			if item["type"] == "reasoning" {
				continue
			}
			if item["type"] == "message" && item["role"] == nil {
				item["role"] = "assistant"
			}
			t, e := parseTurn(api, item)
			if e != nil {
				return e
			}
			if t.role != "assistant" {
				return unsupported
			}
			r.parts = append(r.parts, t.parts...)
		}
	}
	if len(r.parts) > maxItems {
		return tooLarge
	}
	calls := 0
	for _, p := range r.parts {
		if p.kind == "call" {
			calls++
			if calls > maxTools {
				return tooLarge
			}
		}
		if p.kind != "text" && p.kind != "call" {
			return unsupported
		}
	}
	return nil
}
func (r reply) responseItem(p part, index int, status string) object {
	if p.kind == "call" {
		return object{"id": fmt.Sprintf("fc_%s_%d", r.id, index), "type": "function_call", "call_id": p.callID, "name": p.name, "arguments": p.text, "status": status}
	}
	var content = []object{}
	if status != "in_progress" {
		content = append(content, textPart(p.text))
	}
	return object{"id": fmt.Sprintf("msg_%s_%d", r.id, index), "type": "message", "role": "assistant", "status": status, "content": content}
}
func textPart(s string) object {
	return object{"type": "output_text", "annotations": []any{}, "text": s}
}
func (r reply) responseEnvelope(status string) object {
	return object{"id": r.id, "object": "response", "created_at": r.created, "model": r.model, "status": status, "output": []any{}, "error": nil, "incomplete_details": nil, "usage": nil}
}
func (r reply) body(from, to string) (object, error) {
	reason, err := r.finish(to)
	if err != nil {
		return nil, err
	}
	counts := r.usage.wire(from, to)
	switch to {
	case chat:
		var text strings.Builder
		var calls []object
		for _, p := range r.parts {
			if p.kind == "text" {
				text.WriteString(p.text)
			} else {
				b, e := block(chat, "assistant", p)
				if e != nil {
					return nil, e
				}
				calls = append(calls, b)
			}
		}
		msg := object{"role": "assistant", "content": text.String()}
		if len(calls) > 0 {
			msg["tool_calls"] = calls
			if text.Len() == 0 {
				msg["content"] = nil
			}
		}
		return object{"object": "chat.completion", "id": r.id, "created": r.created, "model": r.model, "choices": []object{{"index": 0, "message": msg, "finish_reason": reason}}, "usage": counts}, nil
	case anthropic:
		content := []object{}
		for _, p := range r.parts {
			b, e := block(to, "assistant", p)
			if e != nil {
				return nil, e
			}
			content = append(content, b)
		}
		return object{"type": "message", "id": r.id, "role": "assistant", "model": r.model, "content": content, "stop_reason": reason, "stop_sequence": nil, "usage": counts}, nil
	default:
		status := "completed"
		if reason != "completed" {
			status = "incomplete"
		}
		m := r.responseEnvelope(status)
		if status == "incomplete" {
			m["incomplete_details"] = object{"reason": reason}
		}
		items := make([]object, len(r.parts))
		for i, p := range r.parts {
			items[i] = r.responseItem(p, i, status)
		}
		m["output"] = items
		m["usage"] = counts
		return m, nil
	}
}

// Provider messages can echo authorization headers or user prompts. Only
// forward known classifications and replace untrusted diagnostic strings.
func errorBody(to string, in object) object {
	typ, code := "api_error", "server_error"
	for _, v := range []string{str(in["type"]), str(in["code"])} {
		switch v {
		case "authentication_error", "invalid_api_key":
			typ, code = "authentication_error", "invalid_api_key"
		case "rate_limit_error", "rate_limit_exceeded", "insufficient_quota":
			typ, code = "rate_limit_error", "rate_limit_exceeded"
		case "invalid_request_error", "invalid_request", "context_length_exceeded":
			typ, code = "invalid_request_error", "invalid_request"
		case "permission_error", "permission_denied":
			typ, code = "permission_error", "permission_denied"
		case "overloaded_error", "server_is_overloaded":
			typ, code = "overloaded_error", "server_is_overloaded"
		}
	}
	const msg = "Upstream model request failed"
	if to == anthropic {
		return object{"type": "error", "error": object{"type": typ, "message": msg}}
	}
	return object{"error": object{"type": typ, "code": code, "message": msg, "param": nil}}
}

// Response converts a complete JSON response. Here from is the upstream API.
func Response(from, to string, body []byte) ([]byte, error) {
	if !supported(from, to) {
		return nil, unsupported
	}
	m, e := decode(body)
	if e != nil {
		return nil, e
	}
	if m["error"] != nil || m["type"] == "error" || m["status"] == "failed" || m["status"] == "cancelled" {
		return encode(errorBody(to, obj(m["error"])))
	}
	var r reply
	if e = r.readOutput(from, m); e != nil {
		return nil, e
	}
	r.defaults()
	out, e := r.body(from, to)
	if e != nil {
		return nil, e
	}
	return encode(out)
}

// Package gatewaywire translates chat payloads between distinct model APIs.
// The caller owns authentication, transport, and same-protocol forwarding.
package gatewaywire

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	anthropic = "anthropic"
	chat      = "openai"
	responses = "responses"
	maxBody   = 16 << 20
	maxItems  = 8192
	maxTools  = 256
	maxID     = 1024
)

// Never attach provider payloads, JSON parser details or transport errors.
var (
	invalid     = errors.New("gatewaywire: malformed model payload")
	unsupported = errors.New("gatewaywire: unsupported protocol or message feature")
	tooLarge    = errors.New("gatewaywire: conversion limit exceeded")
	incomplete  = errors.New("gatewaywire: incomplete model stream")
)

type object = map[string]any

func obj(v any) object { o, _ := v.(object); return o }
func str(v any) string { s, _ := v.(string); return s }
func list(v any) []any { a, _ := v.([]any); return a }
func id(v any) bool {
	s := str(v)
	return s != "" && len(s) <= maxID && !strings.ContainsAny(s, "\r\n\x00")
}
func protocol(s string) bool         { return s == anthropic || s == chat || s == responses }
func supported(from, to string) bool { return from != to && protocol(from) && protocol(to) }
func only(m object, keys ...string) bool {
	for k, v := range m {
		if v == nil {
			continue
		}
		found := false
		for _, key := range keys {
			if k == key {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func integer(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil && i >= 0 && i <= 1<<40
}

// Bound nesting and allocations even for densely packed arrays of tiny objects.
func decode(b []byte) (object, error) {
	if len(b) > maxBody {
		return nil, tooLarge
	}
	if !utf8.Valid(b) {
		return nil, invalid
	}
	depth, count := 0, 0
	quoted := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if quoted {
			if c == '\\' {
				i++
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{', '[':
			depth++
			count++
		case '}', ']':
			depth--
		case ',':
			count++
		}
		if depth > 64 || count > 200000 {
			return nil, tooLarge
		}
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m object
	if d.Decode(&m) != nil || m == nil || d.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	return m, nil
}
func encode(v any) ([]byte, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, invalid
	}
	if len(b) > maxBody {
		return nil, tooLarge
	}
	return b, nil
}

type part struct {
	kind, text   string
	callID, name string
	detail       string
}
type turn struct {
	role  string
	parts []part
}

func image(url, detail string) (part, error) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "data:image/") {
		return part{}, unsupported
	}
	if detail != "" && detail != "auto" && detail != "high" && detail != "low" {
		return part{}, unsupported
	}
	return part{kind: "image", text: url, detail: detail}, nil
}
func parsePart(api string, b object) (part, error) {
	switch str(b["type"]) {
	case "text", "input_text", "output_text":
		if !only(b, "type", "text", "annotations", "logprobs", "cache_control") || len(list(b["annotations"])) != 0 || len(list(b["logprobs"])) != 0 {
			return part{}, unsupported
		}
		text, ok := b["text"].(string)
		if !ok {
			return part{}, invalid
		}
		return part{kind: "text", text: text}, nil
	case "image_url":
		u := obj(b["image_url"])
		return image(str(u["url"]), str(u["detail"]))
	case "input_image":
		if b["file_id"] != nil {
			return part{}, unsupported
		}
		return image(str(b["image_url"]), str(b["detail"]))
	case "image":
		src := obj(b["source"])
		switch str(src["type"]) {
		case "url":
			return image(str(src["url"]), "")
		case "base64":
			if str(src["data"]) == "" || !strings.HasPrefix(str(src["media_type"]), "image/") {
				return part{}, invalid
			}
			return image("data:"+str(src["media_type"])+";base64,"+str(src["data"]), "")
		}
	case "tool_use":
		if api != anthropic || obj(b["input"]) == nil || !id(b["id"]) || !id(b["name"]) {
			return part{}, invalid
		}
		raw, e := encode(b["input"])
		return part{kind: "call", callID: str(b["id"]), name: str(b["name"]), text: string(raw)}, e
	case "tool_result":
		if api != anthropic {
			return part{}, invalid
		}
		content := b["content"]
		if content == nil {
			content = ""
		}
		p, err := resultPart(b["tool_use_id"], content)
		if err != nil {
			return part{}, err
		}
		// OpenAI tool results only carry the output. Keep the error flag
		// inside that output so a failed action is not reported as a success.
		if b["is_error"] == true {
			raw, e := encode(object{"is_error": true, "content": p.text})
			if e != nil {
				return part{}, e
			}
			p.text = string(raw)
		} else if b["is_error"] != nil && b["is_error"] != false {
			return part{}, invalid
		}
		return p, nil
	}
	return part{}, unsupported
}
func resultPart(key, content any) (part, error) {
	if !id(key) {
		return part{}, invalid
	}
	s, ok := content.(string)
	if !ok {
		items := list(content)
		if items == nil {
			return part{}, unsupported
		}
		var text strings.Builder
		for _, v := range items {
			b := obj(v)
			if str(b["type"]) != "text" && str(b["type"]) != "input_text" && str(b["type"]) != "output_text" {
				return part{}, unsupported
			}
			chunk, ok := b["text"].(string)
			if !ok {
				return part{}, invalid
			}
			text.WriteString(chunk)
		}
		s = text.String()
	}
	return part{kind: "result", callID: str(key), text: s}, nil
}
func callPart(key any, f object) (part, error) {
	args, ok := f["arguments"].(string)
	if !ok || !id(key) || !id(f["name"]) {
		return part{}, invalid
	}
	return part{kind: "call", callID: str(key), name: str(f["name"]), text: args}, nil
}
func contentParts(api string, v any) ([]part, error) {
	if s, ok := v.(string); ok {
		return []part{{kind: "text", text: s}}, nil
	}
	a := list(v)
	if a == nil {
		return nil, invalid
	}
	if len(a) > maxItems {
		return nil, tooLarge
	}
	parts := make([]part, 0, len(a))
	for _, raw := range a {
		p, e := parsePart(api, obj(raw))
		if e != nil {
			return nil, e
		}
		parts = append(parts, p)
	}
	return parts, nil
}
func visibleBlocks(blocks []any) []any {
	visible := blocks[:0]
	for _, raw := range blocks {
		typ := obj(raw)["type"]
		if typ != "thinking" && typ != "redacted_thinking" {
			visible = append(visible, raw)
		}
	}
	return visible
}

func parseTurn(api string, m object) (turn, error) {
	var t turn
	if api == responses {
		switch str(m["type"]) {
		case "function_call":
			p, e := callPart(m["call_id"], m)
			return turn{"assistant", []part{p}}, e
		case "function_call_output":
			p, e := resultPart(m["call_id"], m["output"])
			return turn{"user", []part{p}}, e
		case "message", "":
		default:
			return t, unsupported
		}
	}
	role := str(m["role"])
	switch role {
	case "tool":
		p, e := resultPart(m["tool_call_id"], m["content"])
		return turn{"user", []part{p}}, e
	case "system", "developer", "user", "assistant":
	default:
		return t, unsupported
	}
	if !only(m, "id", "status", "type", "role", "content", "tool_calls", "refusal", "annotations", "phase", "reasoning_content", "reasoning", "thinking") || m["refusal"] != nil || len(list(m["annotations"])) > 0 {
		return t, unsupported
	}
	var err error
	t.role = role
	if m["content"] != nil {
		t.parts, err = contentParts(api, m["content"])
		if err != nil {
			return t, err
		}
	}
	if len(list(m["tool_calls"])) > maxTools {
		return t, tooLarge
	}
	if m["tool_calls"] != nil && (api != chat || list(m["tool_calls"]) == nil) {
		return t, invalid
	}
	for _, v := range list(m["tool_calls"]) {
		c := obj(v)
		if str(c["type"]) != "function" {
			return t, unsupported
		}
		p, e := callPart(c["id"], obj(c["function"]))
		if e != nil {
			return t, e
		}
		t.parts = append(t.parts, p)
	}
	if len(t.parts) == 0 {
		return t, invalid
	}
	for _, p := range t.parts {
		if p.kind == "call" && role != "assistant" || (p.kind == "image" || p.kind == "result") && role != "user" {
			return t, unsupported
		}
	}
	return t, nil
}
func block(to, role string, p part) (object, error) {
	switch p.kind {
	case "text":
		typ := "text"
		if to == responses {
			typ = "input_text"
			if role == "assistant" {
				typ = "output_text"
			}
		}
		return object{"type": typ, "text": p.text}, nil
	case "image":
		if to == anthropic {
			if p.detail != "" && p.detail != "auto" {
				return nil, unsupported
			}
			src := object{"type": "url", "url": p.text}
			if strings.HasPrefix(p.text, "data:") {
				mime, data, ok := strings.Cut(p.text[5:], ";base64,")
				if !ok || data == "" {
					return nil, unsupported
				}
				src = object{"type": "base64", "media_type": mime, "data": data}
			}
			return object{"type": "image", "source": src}, nil
		}
		if to == responses {
			detail := p.detail
			if detail == "" {
				detail = "auto"
			}
			return object{"type": "input_image", "image_url": p.text, "detail": detail}, nil
		}
		u := object{"url": p.text}
		if p.detail != "" {
			u["detail"] = p.detail
		}
		return object{"type": "image_url", "image_url": u}, nil
	case "call":
		switch to {
		case chat:
			return object{"type": "function", "id": p.callID, "function": object{"name": p.name, "arguments": p.text}}, nil
		case responses:
			return object{"type": "function_call", "call_id": p.callID, "name": p.name, "arguments": p.text}, nil
		default:
			args, e := decode([]byte(p.text))
			if e != nil {
				return nil, e
			}
			return object{"type": "tool_use", "id": p.callID, "name": p.name, "input": args}, nil
		}
	case "result":
		switch to {
		case chat:
			return object{"role": "tool", "tool_call_id": p.callID, "content": p.text}, nil
		case responses:
			return object{"type": "function_call_output", "call_id": p.callID, "output": p.text}, nil
		default:
			return object{"type": "tool_result", "tool_use_id": p.callID, "content": p.text}, nil
		}
	}
	return nil, unsupported
}

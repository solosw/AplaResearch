package gatewaywire

import (
	"bufio"
	"bytes"
	"io"
	"strconv"
	"strings"
)

// Stream translates SSE incrementally. Each Write contains one complete event.
// A transport failure or truncated stream never generates a success event.
func Stream(from, to string, src io.Reader, dst io.Writer) error {
	if !supported(from, to) {
		return unsupported
	}
	if src == nil || dst == nil {
		return invalid
	}
	s := stream{from: from, to: to, dst: dst, keys: make(map[string]*slot)}
	input := &io.LimitedReader{R: src, N: maxStream + 1}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(nil, maxBody+2)
	scanner.Split(sseLines())
	var data strings.Builder
	var event string
	dispatch := func() error {
		raw := strings.TrimSpace(data.String())
		data.Reset()
		name := event
		event = ""
		if raw == "" {
			return nil
		}
		if raw == "[DONE]" {
			if from != chat || s.r.stop == "" {
				return incomplete
			}
			return s.finish()
		}
		m, e := decode([]byte(raw))
		if e != nil {
			return e
		}
		if typ := str(m["type"]); typ != "" && name != "error" {
			name = typ
		}
		if name == "error" || m["error"] != nil {
			detail := obj(m["error"])
			if detail == nil {
				detail = m
			}
			return s.failure(detail)
		}
		switch from {
		case chat:
			return s.chatFrame(m)
		case anthropic:
			return s.anthropicFrame(name, m)
		default:
			return s.responsesFrame(name, m)
		}
	}
	first := true
	for scanner.Scan() {
		line := scanner.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		if line == "" {
			if e := dispatch(); e != nil {
				return e
			}
			if s.terminal {
				return nil
			}
			continue
		}
		key, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch key {
		case "event":
			event = value
		case "data":
			if data.Len()+len(value)+1 > maxBody {
				return tooLarge
			}
			data.WriteString(value)
			data.WriteByte('\n')
		}
	}
	if input.N <= 0 {
		return tooLarge
	}
	if scanner.Err() != nil {
		return incomplete
	}
	if e := dispatch(); e != nil {
		return e
	}
	if s.terminal {
		return nil
	}
	if from == chat && s.r.stop != "" {
		return s.finish()
	}
	return incomplete
}

// Scan each byte once, even for long lines delivered in short reads. Dispatch
// CR immediately and consume an optional LF at the start of the next line.
func sseLines() bufio.SplitFunc {
	scanned := 0
	afterCR := false
	return func(data []byte, eof bool) (int, []byte, error) {
		start := 0
		if afterCR && len(data) > 0 && data[0] == '\n' {
			start = 1
		}
		pos := max(start, scanned)
		if i := bytes.IndexAny(data[pos:], "\r\n"); i >= 0 {
			i += pos
			scanned = 0
			afterCR = data[i] == '\r'
			return i + 1, data[start:i], nil
		}
		if eof {
			scanned = 0
			if len(data) > start {
				return len(data), data[start:], nil
			}
			return len(data), nil, nil
		}
		scanned = len(data)
		return 0, nil, nil
	}
}
func index(v any) (string, error) {
	if v == nil {
		return "0", nil
	}
	n, ok := integer(v)
	if !ok || n >= maxItems {
		return "", invalid
	}
	return strconv.FormatInt(n, 10), nil
}
func (s *stream) add(key string, p part, full, done bool) error {
	b := s.keys[key]
	if b == nil {
		if len(s.slots) >= maxItems {
			return tooLarge
		}
		b = &slot{part: part{kind: p.kind}, index: len(s.slots)}
		if p.kind == "call" {
			b.toolIndex = s.calls
			s.calls++
			if s.calls > maxTools {
				return tooLarge
			}
		} else if p.kind != "text" {
			return unsupported
		}
		s.keys[key] = b
		s.slots = append(s.slots, b)
	}
	if b.kind != p.kind {
		return invalid
	}
	if p.callID != "" {
		if b.callID != "" && b.callID != p.callID {
			return invalid
		}
		b.callID = p.callID
	}
	if p.name != "" {
		if b.opened || full {
			if b.name != "" && b.name != p.name {
				return invalid
			}
			b.name = p.name
		} else if s.from == chat {
			b.name += p.name
		} else {
			b.name = p.name
		}
	}
	if len(b.name) > maxID || len(b.callID) > maxID {
		return tooLarge
	}
	text := p.text
	if full {
		if !strings.HasPrefix(text, b.data.String()) {
			return invalid
		}
		text = text[b.data.Len():]
	}
	if b.done {
		if text != "" || !full {
			return invalid
		}
		return nil
	}
	s.size += len(text)
	if s.size > maxBody {
		return tooLarge
	}
	// Responses needs the prefix for validation or the complete text for
	// its final event. Chat and Anthropic send text only as deltas, before
	// any queued Chat tool calls, and close the block separately.
	if b.kind == "text" && s.from != responses && s.to != responses {
		if err := s.flush(b); err != nil || text == "" {
			return err
		}
		return s.delta(b, text)
	}
	b.data.WriteString(text)
	b.done = done
	return s.flush(b)
}
func (s *stream) chatFrame(m object) error {
	if !s.started {
		if err := s.r.meta(m); err != nil {
			return err
		}
	}
	if e := s.r.usage.read(chat, m["usage"]); e != nil {
		return e
	}
	choices := list(m["choices"])
	if m["choices"] != nil && choices == nil {
		return invalid
	}
	if len(choices) == 0 && m["usage"] != nil {
		return nil
	}
	if len(choices) != 1 {
		return unsupported
	}
	c := obj(choices[0])
	i, e := index(c["index"])
	if e != nil || i != "0" {
		return unsupported
	}
	d := obj(c["delta"])
	if d == nil && c["finish_reason"] == nil {
		return invalid
	}
	if !only(d, "role", "content", "tool_calls", "reasoning_content", "reasoning", "thinking") || d["role"] != nil && d["role"] != "assistant" {
		return unsupported
	}
	if s.r.stop != "" {
		return invalid
	}
	if err := s.start(); err != nil {
		return err
	}
	if d["content"] != nil {
		text, ok := d["content"].(string)
		if !ok {
			return unsupported
		}
		if text != "" {
			if s.calls > 0 {
				return unsupported
			}
			if e := s.add("text", part{kind: "text", text: text}, false, false); e != nil {
				return e
			}
		}
	}
	if d["tool_calls"] != nil && list(d["tool_calls"]) == nil {
		return invalid
	}
	for _, v := range list(d["tool_calls"]) {
		if b := s.keys["text"]; b != nil && !b.done {
			b.done = true
			if err := s.flush(b); err != nil {
				return err
			}
		}
		c := obj(v)
		if c == nil || c["type"] != nil && c["type"] != "function" {
			return unsupported
		}
		key, e := index(c["index"])
		if e != nil {
			return e
		}
		f := obj(c["function"])
		if f["arguments"] != nil {
			if _, ok := f["arguments"].(string); !ok {
				return invalid
			}
		}
		if e = s.add(key, part{kind: "call", callID: str(c["id"]), name: str(f["name"]), text: str(f["arguments"])}, false, false); e != nil {
			return e
		}
	}
	s.r.stop = str(c["finish_reason"])
	return nil
}
func (s *stream) anthropicFrame(event string, m object) error {
	key, err := index(m["index"])
	if err != nil {
		return err
	}
	if !s.started && event != "ping" && event != "message_start" {
		return incomplete
	}
	if s.r.stop != "" && event != "message_stop" && event != "ping" {
		return invalid
	}
	switch event {
	case "ping":
		return nil
	case "message_start":
		if s.started {
			return invalid
		}
		msg := obj(m["message"])
		if msg == nil || msg["role"] != nil && msg["role"] != "assistant" || msg["content"] != nil && list(msg["content"]) == nil || len(list(msg["content"])) != 0 {
			return invalid
		}
		if e := s.r.meta(msg); e != nil {
			return e
		}
		if e := s.r.usage.read(anthropic, msg["usage"]); e != nil {
			return e
		}
		return s.start()
	case "content_block_start":
		if s.keys[key] != nil {
			return invalid
		}
		block := obj(m["content_block"])
		// Keep provider-specific thinking and signatures out of assistant text.
		if block["type"] == "thinking" || block["type"] == "redacted_thinking" {
			s.keys[key] = &slot{part: part{kind: "thinking"}}
			return nil
		}
		if block["type"] == "tool_use" && block["input"] == nil {
			block["input"] = object{}
		}
		p, e := parsePart(anthropic, block)
		if e != nil {
			return e
		}
		if p.kind == "call" && p.text == "{}" {
			p.text = ""
		}
		return s.add(key, p, false, false)
	case "content_block_delta":
		d := obj(m["delta"])
		if s.keys[key] == nil {
			return invalid
		}
		var kind, field string
		switch d["type"] {
		case "thinking_delta", "signature_delta":
			if s.keys[key].kind != "thinking" || s.keys[key].done {
				return invalid
			}
			return nil
		case "text_delta":
			kind, field = "text", "text"
		case "input_json_delta":
			kind, field = "call", "partial_json"
		default:
			return unsupported
		}
		text, ok := d[field].(string)
		if !ok {
			return invalid
		}
		return s.add(key, part{kind: kind, text: text}, false, false)
	case "content_block_stop":
		b := s.keys[key]
		if b == nil || b.done {
			return invalid
		}
		b.done = true
		if b.kind == "thinking" {
			return nil
		}
		return s.flush(b)
	case "message_delta":
		if reason := str(obj(m["delta"])["stop_reason"]); reason != "" {
			s.r.stop = reason
		}
		return s.r.usage.read(anthropic, m["usage"])
	case "message_stop":
		if s.r.stop == "" {
			return incomplete
		}
		for _, b := range s.keys {
			if !b.done {
				return incomplete
			}
		}
		return s.finish()
	default:
		return unsupported
	}
}

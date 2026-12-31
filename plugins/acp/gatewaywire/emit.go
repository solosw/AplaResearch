package gatewaywire

import (
	"bytes"
	"errors"
	"io"
	"strings"
)

const maxStream = 64 << 20

// A source block can arrive in many deltas. Anthropic requires contiguous
// blocks, so parallel calls after the first wait for their predecessors.
type slot struct {
	part
	index, toolIndex, sent int
	data                   strings.Builder
	opened, done, closed   bool
}
type stream struct {
	from, to                        string
	dst                             io.Writer
	r                               reply
	started, terminal               bool
	seq, written, size, calls, next int
	slots                           []*slot
	keys                            map[string]*slot
}

func (s *stream) send(event string, m object) error {
	var b bytes.Buffer
	if event != "" {
		b.WriteString("event: " + event + "\n")
		m["type"] = event
	}
	b.WriteString("data: ")
	if m == nil {
		b.WriteString("[DONE]")
	} else {
		if s.to == responses {
			m["sequence_number"] = s.seq
			s.seq++
		}
		raw, err := encode(m)
		if err != nil {
			return err
		}
		b.Write(raw)
	}
	b.WriteString("\n\n")
	s.written += b.Len()
	if s.written > maxStream {
		return tooLarge
	}
	n, err := s.dst.Write(b.Bytes())
	if err != nil || n != b.Len() {
		return errors.New("gatewaywire: cannot write stream")
	}
	return nil
}
func (s *stream) chunk(delta object, reason any, usage object) error {
	m := object{"id": s.r.id, "object": "chat.completion.chunk", "created": s.r.created, "model": s.r.model}
	if usage != nil {
		m["usage"] = usage
		m["choices"] = []any{}
	} else {
		m["choices"] = []object{{"index": 0, "delta": delta, "finish_reason": reason}}
	}
	return s.send("", m)
}
func (s *stream) start() error {
	if s.started {
		return nil
	}
	s.started = true
	s.r.defaults()
	switch s.to {
	case chat:
		return s.chunk(object{"role": "assistant", "content": ""}, nil, nil)
	case anthropic:
		return s.send("message_start", object{"message": object{"id": s.r.id, "role": "assistant", "model": s.r.model, "type": "message", "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": s.r.usage.wire(s.from, s.to)}})
	default:
		for _, typ := range []string{"response.created", "response.in_progress"} {
			if err := s.send(typ, object{"response": s.r.responseEnvelope("in_progress")}); err != nil {
				return err
			}
		}
		return nil
	}
}
func (s *stream) open(b *slot) error {
	if err := s.start(); err != nil {
		return err
	}
	b.opened = true
	switch s.to {
	case chat:
		if b.kind == "text" {
			return nil
		}
		return s.chunk(object{"tool_calls": []object{{"index": b.toolIndex, "id": b.callID, "type": "function", "function": object{"name": b.name, "arguments": ""}}}}, nil, nil)
	case anthropic:
		c := object{"type": "text", "text": ""}
		if b.kind == "call" {
			c = object{"type": "tool_use", "id": b.callID, "name": b.name, "input": object{}}
		}
		return s.send("content_block_start", object{"index": b.index, "content_block": c})
	default:
		item := s.r.responseItem(b.part, b.index, "in_progress")
		if err := s.send("response.output_item.added", object{"output_index": b.index, "item": item}); err != nil {
			return err
		}
		if b.kind == "call" {
			return nil
		}
		return s.send("response.content_part.added", object{"output_index": b.index, "item_id": item["id"], "content_index": 0, "part": textPart("")})
	}
}
func (s *stream) delta(b *slot, text string) error {
	switch s.to {
	case chat:
		d := object{"content": text}
		if b.kind == "call" {
			d = object{"tool_calls": []object{{"index": b.toolIndex, "function": object{"arguments": text}}}}
		}
		return s.chunk(d, nil, nil)
	case anthropic:
		d := object{"type": "text_delta", "text": text}
		if b.kind == "call" {
			d = object{"type": "input_json_delta", "partial_json": text}
		}
		return s.send("content_block_delta", object{"index": b.index, "delta": d})
	default:
		item := s.r.responseItem(b.part, b.index, "in_progress")
		m := object{"output_index": b.index, "item_id": item["id"], "delta": text}
		if b.kind == "call" {
			return s.send("response.function_call_arguments.delta", m)
		}
		m["content_index"] = 0
		return s.send("response.output_text.delta", m)
	}
}
func (s *stream) closeBlock(b *slot) error {
	b.closed = true
	b.text = b.data.String()
	if b.kind == "call" && s.to == anthropic {
		if _, err := decode([]byte(b.text)); err != nil {
			return err
		}
	}
	switch s.to {
	case anthropic:
		return s.send("content_block_stop", object{"index": b.index})
	case responses:
		item := s.r.responseItem(b.part, b.index, "completed")
		m := object{"output_index": b.index, "item_id": item["id"]}
		if b.kind == "call" {
			m["name"] = b.name
			m["arguments"] = b.text
			if err := s.send("response.function_call_arguments.done", m); err != nil {
				return err
			}
		} else {
			m["content_index"] = 0
			m["text"] = b.text
			if err := s.send("response.output_text.done", m); err != nil {
				return err
			}
			delete(m, "text")
			m["part"] = textPart(b.text)
			if err := s.send("response.content_part.done", m); err != nil {
				return err
			}
		}
		return s.send("response.output_item.done", object{"output_index": b.index, "item": item})
	}
	return nil
}
func (s *stream) flush(b *slot) error {
	if s.to == anthropic && b.index != s.next {
		return nil
	}
	for !b.closed {
		if b.kind == "call" {
			if !id(b.callID) || !id(b.name) {
				if b.done {
					return invalid
				}
				return nil
			}
			// Chat can split a function name across multiple chunks before the JSON.
			if s.from == chat && b.data.Len() == 0 && !b.done {
				return nil
			}
			if b.done && b.data.Len() == 0 {
				b.data.WriteString("{}")
			}
		}
		if !b.opened {
			if e := s.open(b); e != nil {
				return e
			}
		}
		if b.sent < b.data.Len() {
			if e := s.delta(b, b.data.String()[b.sent:]); e != nil {
				return e
			}
			b.sent = b.data.Len()
		}
		if !b.done {
			return nil
		}
		if e := s.closeBlock(b); e != nil {
			return e
		}
		if s.to != anthropic {
			return nil
		}
		s.next++
		if s.next >= len(s.slots) {
			return nil
		}
		b = s.slots[s.next]
	}
	return nil
}
func (s *stream) finish() error {
	if s.terminal {
		return invalid
	}
	s.terminal = true
	if err := s.start(); err != nil {
		return err
	}
	for _, b := range s.slots {
		b.done = true
		if err := s.flush(b); err != nil {
			return err
		}
		s.r.parts = append(s.r.parts, b.part)
	}
	reason, err := s.r.finish(s.to)
	if err != nil {
		return err
	}
	counts := s.r.usage.wire(s.from, s.to)
	switch s.to {
	case chat:
		if e := s.chunk(object{}, reason, nil); e != nil {
			return e
		}
		if e := s.chunk(nil, nil, counts); e != nil {
			return e
		}
		return s.send("", nil)
	case anthropic:
		if e := s.send("message_delta", object{"delta": object{"stop_reason": reason, "stop_sequence": nil}, "usage": counts}); e != nil {
			return e
		}
		return s.send("message_stop", object{})
	default:
		m, e := s.r.body(s.from, s.to)
		if e != nil {
			return e
		}
		return s.send("response."+str(m["status"]), object{"response": m})
	}
}
func (s *stream) failure(m object) error {
	s.terminal = true
	out := errorBody(s.to, m)
	switch s.to {
	case chat:
		if err := s.send("", out); err != nil {
			return err
		}
		return s.send("", nil)
	case anthropic:
		return s.send("error", out)
	default:
		return s.send("error", obj(out["error"]))
	}
}

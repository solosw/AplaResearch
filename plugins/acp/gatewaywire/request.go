package gatewaywire

import "strings"

// Request converts a complete JSON request from the client to the upstream API.
func Request(from, to string, body []byte) ([]byte, error) {
	if !supported(from, to) {
		return nil, unsupported
	}
	in, err := decode(body)
	if err != nil {
		return nil, err
	}
	if !id(in["model"]) {
		return nil, invalid
	}
	out := object{"model": in["model"]}
	if err := options(from, to, in, out); err != nil {
		return nil, err
	}
	if err := tools(from, to, in, out); err != nil {
		return nil, err
	}
	var turns []turn
	for _, k := range []string{"system", "instructions"} {
		if in[k] != nil {
			parts, e := contentParts(from, in[k])
			if e != nil {
				return nil, e
			}
			turns = append(turns, turn{"system", parts})
		}
	}
	input := in["messages"]
	if from == responses {
		input = in["input"]
		if s, ok := input.(string); ok {
			input = []any{object{"role": "user", "content": s}}
		}
	}
	items := list(input)
	if len(items) == 0 {
		return nil, invalid
	}
	if len(items) > maxItems {
		return nil, tooLarge
	}
	count := 0
	for _, raw := range items {
		// Provider-specific reasoning and signatures cannot be replayed across APIs.
		message := obj(raw)
		if from == responses && message["type"] == "reasoning" {
			continue
		}
		if from == anthropic && message["role"] == "assistant" {
			blocks := list(message["content"])
			visible := visibleBlocks(blocks)
			if len(visible) < len(blocks) {
				if len(visible) == 0 {
					continue
				}
				message["content"] = visible
			}
		}
		t, e := parseTurn(from, message)
		if e != nil {
			return nil, e
		}
		count += len(t.parts)
		if count > maxItems {
			return nil, tooLarge
		}
		turns = append(turns, t)
	}
	if count == 0 {
		return nil, invalid
	}
	msgs, err := messages(to, turns, out)
	if err != nil {
		return nil, err
	}
	if to == responses {
		out["input"] = msgs
	} else {
		out["messages"] = msgs
	}
	return encode(out)
}

func options(from, to string, in, out object) error {
	if !only(in, "model", "system", "instructions", "input", "messages", "tools", "tool_choice", "parallel_tool_calls", "max_tokens", "max_completion_tokens", "max_output_tokens", "stream", "stream_options", "temperature", "top_p", "stop", "stop_sequences", "n", "store", "text", "response_format", "reasoning_effort", "reasoning", "truncation", "include", "metadata", "cache_control", "thinking", "output_config") {
		return unsupported
	}
	if from != responses && (in["input"] != nil || in["instructions"] != nil) || from == responses && in["messages"] != nil || from != anthropic && in["system"] != nil {
		return invalid
	}
	if in["n"] != nil {
		if n, ok := integer(in["n"]); !ok || n != 1 {
			return unsupported
		}
	}
	if in["stream"] != nil {
		if _, ok := in["stream"].(bool); !ok {
			return invalid
		}
		out["stream"] = in["stream"]
	}
	if in["stream_options"] != nil {
		s := obj(in["stream_options"])
		if s == nil || !only(s, "include_usage") {
			return unsupported
		}
	}
	if to == chat && in["stream"] == true {
		out["stream_options"] = object{"include_usage": true}
	}
	if in["store"] != nil {
		if to == anthropic && in["store"] != false {
			return unsupported
		}
		if to != anthropic {
			out["store"] = in["store"]
		}
	} else if to == responses {
		out["store"] = false
	}
	// SolCode requests opaque reasoning signatures for Responses. These have
	// no representation in either of the other protocols.
	if in["include"] != nil {
		if list(in["include"]) == nil {
			return invalid
		}
		for _, field := range list(in["include"]) {
			if field != "reasoning.encrypted_content" {
				return unsupported
			}
		}
	}
	if in["truncation"] != nil && in["truncation"] != "disabled" {
		return unsupported
	}
	for _, k := range []string{"temperature", "top_p"} {
		if in[k] != nil {
			out[k] = in[k]
		}
	}
	var limit int64
	for _, k := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens"} {
		if in[k] != nil {
			n, ok := integer(in[k])
			if !ok || n == 0 || limit != 0 {
				return invalid
			}
			limit = n
		}
	}
	if to == anthropic && limit == 0 {
		limit = 4096
	}
	if limit != 0 {
		key := "max_tokens"
		if to == responses {
			key = "max_output_tokens"
		} else if to == chat && in["max_output_tokens"] != nil {
			key = "max_completion_tokens"
		}
		out[key] = limit
	}
	stop := in["stop"]
	if stop == nil {
		stop = in["stop_sequences"]
	}
	if s, ok := stop.(string); ok {
		stop = []any{s}
	}
	if stop != nil {
		a := list(stop)
		if a == nil {
			return invalid
		}
		for _, v := range a {
			if str(v) == "" {
				return invalid
			}
		}
		if len(a) > 0 {
			switch to {
			case responses:
				return unsupported
			case chat:
				out["stop"] = a
			case anthropic:
				out["stop_sequences"] = a
			}
		}
	}
	effort := in["reasoning_effort"]
	if in["thinking"] != nil {
		thinking := obj(in["thinking"])
		if !only(thinking, "type", "display") || (thinking["type"] != "adaptive" && thinking["type"] != "disabled" && thinking["type"] != "enabled") {
			return unsupported
		}
		if thinking["type"] == "disabled" {
			effort = "none"
		}
	}
	if in["output_config"] != nil {
		output := obj(in["output_config"])
		if from != anthropic || !only(output, "effort") || str(output["effort"]) == "" {
			return unsupported
		}
		effort = output["effort"]
		if effort == "max" {
			effort = "xhigh"
		}
	}
	if in["reasoning"] != nil {
		r := obj(in["reasoning"])
		if r == nil || !only(r, "effort", "summary") {
			return unsupported
		}
		effort = r["effort"]
	}
	if effort != nil {
		switch to {
		case responses:
			out["reasoning"] = object{"effort": effort}
		case chat:
			out["reasoning_effort"] = effort
		case anthropic:
			switch effort {
			case "none":
				out["thinking"] = object{"type": "disabled"}
			case "minimal", "low", "medium", "high", "xhigh":
				if effort == "minimal" {
					effort = "low"
				}
				if effort == "xhigh" {
					effort = "max"
				}
				out["thinking"] = object{"type": "adaptive"}
				out["output_config"] = object{"effort": effort}
			default:
				return unsupported
			}
		}
	}
	format := in["response_format"]
	if in["text"] != nil {
		t := obj(in["text"])
		if t == nil || !only(t, "format") {
			return unsupported
		}
		format = t["format"]
	}
	if format != nil && (obj(format)["type"] != "text" || !only(obj(format), "type")) {
		return unsupported
	}
	return nil
}

func tools(from, to string, in, out object) error {
	a := list(in["tools"])
	if in["tools"] != nil && a == nil {
		return invalid
	}
	if len(a) > maxTools {
		return tooLarge
	}
	var defs []object
	for _, raw := range a {
		f := obj(raw)
		if from != anthropic && f["type"] != "function" {
			return unsupported
		}
		if from == chat {
			if !only(f, "type", "function") {
				return unsupported
			}
			f = obj(f["function"])
		}
		if !only(f, "type", "name", "description", "input_schema", "parameters", "strict", "cache_control") || from == anthropic && f["type"] != nil && f["type"] != "custom" {
			return unsupported
		}
		if !id(f["name"]) {
			return invalid
		}
		def := object{"name": f["name"]}
		if f["description"] != nil {
			def["description"] = f["description"]
		}
		schema := f["parameters"]
		if from == anthropic {
			schema = f["input_schema"]
		}
		if schema == nil {
			schema = object{"type": "object", "properties": object{}}
		}
		if obj(schema) == nil {
			return invalid
		}
		if f["strict"] != nil {
			def["strict"] = f["strict"]
		} else if to == responses {
			def["strict"] = false
		}
		switch to {
		case anthropic:
			def["input_schema"] = schema
		case chat:
			def["parameters"] = schema
			def = object{"type": "function", "function": def}
		case responses:
			def["type"] = "function"
			def["parameters"] = schema
		}
		defs = append(defs, def)
	}
	if len(defs) > 0 {
		out["tools"] = defs
	}
	choice := in["tool_choice"]
	mode := str(choice)
	name := ""
	parallel := in["parallel_tool_calls"]
	if c := obj(choice); c != nil {
		mode = str(c["type"])
		switch from {
		case anthropic:
			if !only(c, "type", "name", "disable_parallel_tool_use") {
				return unsupported
			}
			if v, ok := c["disable_parallel_tool_use"].(bool); ok {
				parallel = !v
			}
			if mode == "any" {
				mode = "required"
			} else if mode == "tool" {
				mode = "function"
				name = str(c["name"])
			}
		case chat:
			if mode != "function" {
				return unsupported
			}
			name = str(obj(c["function"])["name"])
		case responses:
			if mode != "function" {
				return unsupported
			}
			name = str(c["name"])
		}
	}
	if parallel != nil {
		v, ok := parallel.(bool)
		if !ok {
			return invalid
		}
		if to != anthropic {
			out["parallel_tool_calls"] = v
		} else if choice == nil && len(defs) > 0 {
			mode = "auto"
		}
	}
	if mode == "" && choice == nil {
		return nil
	}
	switch mode {
	case "auto", "none", "required":
	case "function":
		if !id(name) {
			return invalid
		}
	default:
		return unsupported
	}
	if to == anthropic {
		c := object{"type": mode}
		if mode == "function" {
			c["type"] = "tool"
			c["name"] = name
		} else if mode == "required" {
			c["type"] = "any"
		}
		if parallel != nil && mode != "none" {
			c["disable_parallel_tool_use"] = !parallel.(bool)
		}
		out["tool_choice"] = c
	} else if mode == "function" {
		if to == chat {
			out["tool_choice"] = object{"type": "function", "function": object{"name": name}}
		} else {
			out["tool_choice"] = object{"type": "function", "name": name}
		}
	} else {
		out["tool_choice"] = mode
	}
	return nil
}

func messages(to string, turns []turn, out object) ([]object, error) {
	var msgs []object
	var system []string
	for _, t := range turns {
		if (t.role == "system" || t.role == "developer") && (to == anthropic || to == responses && len(msgs) == 0) {
			if len(msgs) > 0 {
				return nil, unsupported
			}
			for _, p := range t.parts {
				if p.kind != "text" {
					return nil, unsupported
				}
				system = append(system, p.text)
			}
			continue
		}
		if to == chat {
			// Responses models calls as separate items. Combine consecutive calls
			// with the preceding assistant text before writing a Chat message.
			var content []object
			for _, p := range t.parts {
				b, e := block(to, t.role, p)
				if e != nil {
					return nil, e
				}
				switch p.kind {
				case "result":
					if len(content) != 0 {
						return nil, unsupported
					}
					msgs = append(msgs, b)
				case "call":
					if len(content) > 0 {
						msgs = append(msgs, chatText(t.role, content))
						content = nil
					}
					if len(msgs) == 0 || msgs[len(msgs)-1]["role"] != "assistant" {
						msgs = append(msgs, object{"role": "assistant", "content": nil})
					}
					m := msgs[len(msgs)-1]
					m["tool_calls"] = append(list(m["tool_calls"]), b)
				default:
					content = append(content, b)
				}
			}
			if len(content) > 0 {
				msgs = append(msgs, chatText(t.role, content))
			}
			continue
		}
		var content []any
		flush := func() {
			if len(content) > 0 {
				// An assistant history message has no stored Responses item ID.
				// Use the easy input form, which accepts plain assistant text.
				var value any = content
				if to == responses && t.role == "assistant" {
					var text strings.Builder
					for _, item := range content {
						text.WriteString(str(obj(item)["text"]))
					}
					value = text.String()
				}
				msgs = append(msgs, object{"role": t.role, "content": value})
				content = nil
			}
		}
		for _, p := range t.parts {
			b, e := block(to, t.role, p)
			if e != nil {
				return nil, e
			}
			if to == responses && (p.kind == "result" || p.kind == "call") {
				flush()
				msgs = append(msgs, b)
				continue
			}
			content = append(content, b)
		}
		if to == anthropic && len(msgs) > 0 && msgs[len(msgs)-1]["role"] == t.role {
			m := msgs[len(msgs)-1]
			m["content"] = append(list(m["content"]), content...)
		} else {
			flush()
		}
	}
	if len(system) > 0 {
		key := "system"
		if to == responses {
			key = "instructions"
		}
		out[key] = strings.Join(system, "\n\n")
	}
	if len(msgs) == 0 {
		return nil, invalid
	}
	return msgs, nil
}
func chatText(role string, content []object) object {
	m := object{"role": role, "content": content}
	if len(content) == 1 && content[0]["type"] == "text" {
		m["content"] = content[0]["text"]
	}
	return m
}

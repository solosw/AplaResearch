package gatewaywire

import (
	"bytes"
	"strings"
	"testing"
)

var requests = map[string]string{
	chat:      `{"model":"m","stream":true,"temperature":0.15,"max_tokens":25,"messages":[{"role":"system","content":"guide"},{"role":"user","content":[{"type":"text","text":"问"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA=="}}]},{"role":"assistant","content":"checking","tool_calls":[{"type":"function","id":"c","function":{"name":"lookup","arguments":"{\"x\":9007199254740993}"}}]},{"role":"tool","tool_call_id":"c","content":"found"},{"role":"user","content":"next"}],"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"x":{"type":"integer"}}}}}],"tool_choice":{"type":"function","function":{"name":"lookup"}}}`,
	anthropic: `{"model":"m","stream":true,"temperature":0.15,"system":"guide","max_tokens":25,"messages":[{"role":"user","content":[{"type":"text","text":"问"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}]},{"role":"assistant","content":[{"type":"text","text":"checking"},{"type":"tool_use","id":"c","name":"lookup","input":{"x":9007199254740993}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"found"},{"type":"text","text":"next"}]}],"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{"x":{"type":"integer"}}}}],"tool_choice":{"type":"tool","name":"lookup"}}`,
	responses: `{"model":"m","stream":true,"temperature":0.15,"instructions":"guide","max_output_tokens":25,"input":[{"role":"user","content":[{"type":"input_text","text":"问"},{"type":"input_image","image_url":"data:image/png;base64,AA=="}]},{"role":"assistant","content":[{"type":"output_text","text":"checking"}]},{"type":"function_call","call_id":"c","name":"lookup","arguments":"{\"x\":9007199254740993}"},{"type":"function_call_output","call_id":"c","output":"found"},{"role":"user","content":"next"}],"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"x":{"type":"integer"}}}}],"tool_choice":{"type":"function","name":"lookup"}}`,
}
var replies = map[string]string{
	chat:      `{"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"checking","tool_calls":[{"type":"function","id":"c","function":{"name":"lookup","arguments":"{\"x\":9007199254740993}"}}]}}],"usage":{"prompt_tokens":20,"completion_tokens":3},"id":"r","model":"m"}`,
	anthropic: `{"content":[{"type":"text","text":"checking"},{"type":"tool_use","id":"c","name":"lookup","input":{"x":9007199254740993}}],"stop_reason":"tool_use","usage":{"input_tokens":15,"cache_read_input_tokens":3,"cache_creation_input_tokens":2,"output_tokens":3},"id":"r","model":"m"}`,
	responses: `{"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"checking"}]},{"type":"function_call","call_id":"c","name":"lookup","arguments":"{\"x\":9007199254740993}"}],"status":"completed","usage":{"input_tokens":20,"output_tokens":3},"id":"r","model":"m"}`,
}

func directions(t *testing.T, check func(*testing.T, string, string)) {
	t.Helper()
	for _, from := range []string{chat, anthropic, responses} {
		for _, to := range []string{chat, anthropic, responses} {
			if from != to {
				t.Run(from+"-to-"+to, func(t *testing.T) { check(t, from, to) })
			}
		}
	}
}
func TestRequest(t *testing.T) {
	directions(t, func(t *testing.T, from, to string) {
		b, e := Request(from, to, []byte(requests[from]))
		if e != nil {
			t.Fatal(e)
		}
		m, e := decode(b)
		if e != nil {
			t.Fatal(e)
		}
		if m["model"] != "m" || m["stream"] != true || len(list(m["tools"])) != 1 {
			t.Fatal(m)
		}
		for _, s := range []string{"guide", "问", "AA==", "checking", "9007199254740993", "lookup", "found", "next", "0.15"} {
			if !strings.Contains(string(b), s) {
				t.Fatal(s, string(b))
			}
		}
		tool := obj(list(m["tools"])[0])
		choice := obj(m["tool_choice"])
		messages := list(m["messages"])
		switch to {
		case anthropic:
			if m["system"] != "guide" || len(messages) != 3 || choice["type"] != "tool" || tool["input_schema"] == nil {
				t.Fatal(m)
			}
			if obj(list(obj(messages[1])["content"])[1])["id"] != "c" || obj(list(obj(messages[2])["content"])[0])["tool_use_id"] != "c" {
				t.Fatal(m)
			}
		case chat:
			if len(messages) != 5 || obj(messages[0])["role"] != "system" || obj(choice["function"])["name"] != "lookup" || obj(tool["function"])["parameters"] == nil {
				t.Fatal(m)
			}
			if obj(messages[3])["tool_call_id"] != "c" || obj(list(obj(messages[2])["tool_calls"])[0])["id"] != "c" || obj(m["stream_options"])["include_usage"] != true {
				t.Fatal(m)
			}
		case responses:
			items := list(m["input"])
			if m["instructions"] != "guide" || len(items) != 5 || tool["parameters"] == nil || choice["name"] != "lookup" {
				t.Fatal(m)
			}
			if obj(items[2])["call_id"] != "c" || obj(items[3])["call_id"] != "c" || obj(items[3])["type"] != "function_call_output" {
				t.Fatal(m)
			}
		}
		if _, e := Request(to, from, b); e != nil {
			t.Fatal(e, string(b))
		}
	})
}
func TestResponse(t *testing.T) {
	directions(t, func(t *testing.T, from, to string) {
		b, e := Response(from, to, []byte(replies[from]))
		if e != nil {
			t.Fatal(e)
		}
		m, e := decode(b)
		if e != nil {
			t.Fatal(e)
		}
		var r reply
		if e = r.readOutput(to, m); e != nil {
			t.Fatal(e, string(b))
		}
		if r.id != "r" || r.model != "m" || len(r.parts) != 2 || r.parts[0].text != "checking" || r.parts[1].name != "lookup" || r.parts[1].callID != "c" || r.parts[1].text != "{\"x\":9007199254740993}" {
			t.Fatal(r)
		}
		if r.usage.input+r.usage.cached*boolNumber(to == anthropic) != 20 || r.usage.output != 3 {
			t.Fatal(r.usage)
		}
		if r.stop != map[string]string{anthropic: "tool_use", chat: "tool_calls", responses: "completed"}[to] {
			t.Fatal(r.stop)
		}
	})
}
func boolNumber(v bool) int64 {
	if v {
		return 1
	}
	return 0
}
func TestLimitsAndErrors(t *testing.T) {
	for _, s := range []string{
		`{"input":"hello","model":"m","previous_response_id":"secret"}`,
		`{"model":"m","input":[{"role":"user","content":[{"type":"input_audio"}]}]}`,
		`{"input":"secret","model":"m","tools":[{"type":"web_search"}]}`,
		`{"input":"s","model":"m"} secret`,
		strings.Repeat("[", 66) + "secret",
	} {
		if _, e := Request(responses, anthropic, []byte(s)); e == nil || strings.Contains(e.Error(), "secret") {
			t.Fatal(s, e)
		}
	}
	if _, err := Response(chat, chat, nil); err == nil {
		t.Fatal("same protocol")
	}
	if _, err := Request(chat, anthropic, make([]byte, maxBody+1)); err != tooLarge {
		t.Fatal(err)
	}
	directions(t, func(t *testing.T, from, to string) {
		b, e := Response(from, to, []byte(`{"error":{"type":"rate_limit_error","message":"secret","code":"secret"}}`))
		if e != nil || bytes.Contains(b, []byte("secret")) || !bytes.Contains(b, []byte("rate_limit")) {
			t.Fatal(string(b), e)
		}
	})
}
func TestSolCodeReasoningOptions(t *testing.T) {
	inputs := map[string]string{
		anthropic: `{"model":"m","thinking":{"type":"adaptive"},"output_config":{"effort":"high"},"messages":[{"role":"user","content":"start"},{"role":"assistant","content":[{"type":"thinking","signature":"private"},{"type":"text","text":"visible"}]},{"role":"user","content":"continue"}]}`,
		responses: `{"model":"m","reasoning":{"effort":"high"},"include":["reasoning.encrypted_content"],"input":[{"role":"user","content":"start"},{"type":"reasoning","encrypted_content":"private"},{"role":"assistant","content":"visible"},{"role":"user","content":"continue"}]}`,
		chat:      `{"model":"m","reasoning_effort":"high","messages":[{"role":"user","content":"start"},{"role":"assistant","reasoning_content":"private","content":"visible"},{"role":"user","content":"continue"}]}`,
	}
	directions(t, func(t *testing.T, from, to string) {
		out, err := Request(from, to, []byte(inputs[from]))
		if err != nil || bytes.Contains(out, []byte("private")) || !bytes.Contains(out, []byte("visible")) || !bytes.Contains(out, []byte("high")) {
			t.Fatal(string(out), err)
		}
	})
	input := frames(`{"choices":[{"delta":{"reasoning_content":"private"}}]}`, `{"choices":[{"delta":{"content":"visible"},"finish_reason":"stop"}]}`, "[DONE]")
	if out := translate(t, chat, anthropic, input); strings.Contains(out, "private") || !strings.Contains(out, "visible") {
		t.Fatal(out)
	}
}

func TestParallelToolHistory(t *testing.T) {
	input := []byte(`{"model":"m","metadata":{"user_id":"private"},"system":[{"type":"text","text":"policy","cache_control":{"type":"ephemeral"}}],"tools":[{"name":"a","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}},{"name":"b","input_schema":{"type":"object"}}],"tool_choice":{"type":"any","disable_parallel_tool_use":true},"messages":[
 {"role":"user","content":"run"},
 {"role":"assistant","content":[{"type":"text","text":"ready"},{"type":"tool_use","id":"one","name":"a","input":{}},{"type":"tool_use","id":"two","name":"b","input":{}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"two","content":"failed","is_error":true},{"type":"tool_result","tool_use_id":"one","content":[{"type":"text","text":"ok"}]},{"type":"text","text":"continue"}]},
 {"role":"assistant","content":"done"},
 {"role":"user","content":"next"}]}`)
	for _, api := range []string{chat, responses} {
		out, err := Request(anthropic, api, input)
		if err != nil {
			t.Fatal(api, err)
		}
		m, err := decode(out)
		if err != nil || m["tool_choice"] != "required" || m["parallel_tool_calls"] != false || bytes.Contains(out, []byte("private")) || bytes.Contains(out, []byte("cache_control")) {
			t.Fatal(err, string(out))
		}
		if api == responses && obj(list(m["input"])[1])["content"] != "ready" {
			t.Fatal(m)
		}
		back, err := Request(api, anthropic, out)
		if err != nil {
			t.Fatal(err, string(out))
		}
		m, err = decode(back)
		msgs := list(m["messages"])
		if err != nil || len(msgs) != 5 || obj(m["tool_choice"])["disable_parallel_tool_use"] != true {
			t.Fatal(err, string(back))
		}
		calls := list(obj(msgs[1])["content"])
		results := list(obj(msgs[2])["content"])
		if len(calls) != 3 || len(results) != 3 || obj(calls[2])["id"] != "two" || obj(results[0])["tool_use_id"] != "two" || obj(results[1])["tool_use_id"] != "one" || obj(results[1])["content"] != "ok" || obj(results[2])["text"] != "continue" {
			t.Fatal(m)
		}
		detail, e := decode([]byte(str(obj(results[0])["content"])))
		if e != nil || detail["is_error"] != true || detail["content"] != "failed" {
			t.Fatal(m)
		}
	}
}

func TestStop(t *testing.T) {
	b, e := Response(chat, responses, []byte(`{"choices":[{"message":{"content":"x"},"finish_reason":"length"}]}`))
	if e != nil || !strings.Contains(string(b), "max_output_tokens") {
		t.Fatal(e, string(b))
	}
	b, e = Response(responses, anthropic, b)
	if e != nil || !strings.Contains(string(b), "max_tokens") {
		t.Fatal(e, string(b))
	}
	b, e = Response(anthropic, chat, b)
	if e != nil || !strings.Contains(string(b), "length") {
		t.Fatal(e, string(b))
	}
}

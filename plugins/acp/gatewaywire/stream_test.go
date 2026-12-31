package gatewaywire

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func frames(lines ...string) string {
	return "data: " + strings.Join(lines, "\n\ndata: ") + "\n\n"
}

var chatStream = frames(
	`{"id":"r","model":"m","choices":[{"delta":{"role":"assistant","content":"你"}}]}`,
	`{"choices":[{"delta":{"content":"好"}}]}`,
	`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"first","arguments":"{\"x\":"}},{"index":1,"id":"c2","type":"function","function":{"name":"second","arguments":"{"}}]}}]}`,
	`{"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"}"}},{"index":0,"function":{"arguments":"1}"}}]}}]}`,
	`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
	`{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":4}}`,
	"[DONE]",
)

// Check event boundaries at the writer used by the HTTP handler.
type eventBuffer struct{ buf bytes.Buffer }

func (w *eventBuffer) String() string { return w.buf.String() }

func (w *eventBuffer) WriteString(string) (int, error) {
	return 0, errors.New("bypassed flushing Write method")
}

func (w *eventBuffer) Write(p []byte) (int, error) {
	if !bytes.HasSuffix(p, []byte("\n\n")) || bytes.Count(p, []byte("\n\n")) != 1 {
		return 0, errors.New("expected one complete event")
	}
	return w.buf.Write(p)
}
func translate(t *testing.T, from, to, input string) string {
	t.Helper()
	var w eventBuffer
	if err := Stream(from, to, iotest.OneByteReader(strings.NewReader(input)), &w); err != nil {
		t.Fatalf("%s -> %s: %v\n%s", from, to, err, w.String())
	}
	return w.String()
}

func TestStreamDirections(t *testing.T) {
	inputs := map[string]string{chat: chatStream, anthropic: translate(t, chat, anthropic, chatStream), responses: translate(t, chat, responses, chatStream)}
	directions(t, func(t *testing.T, from, to string) {
		out := translate(t, from, to, inputs[from])
		terminal := map[string]string{chat: "data: [DONE]", anthropic: "event: message_stop", responses: "event: response.completed"}[to]
		if strings.Count(out, terminal) != 1 {
			t.Fatal(out)
		}
		if to != chat {
			out = translate(t, to, chat, out)
		}
		var text string
		var args, names, ids [2]string
		var usage, stop bool
		for _, line := range strings.Split(out, "\n") {
			if line == "" || line == "data: [DONE]" {
				continue
			}
			m, err := decode([]byte(strings.TrimPrefix(line, "data: ")))
			if err != nil {
				t.Fatal(line)
			}
			if u := obj(m["usage"]); u != nil {
				in, _ := integer(u["prompt_tokens"])
				n, _ := integer(u["completion_tokens"])
				usage = in == 7 && n == 4
			}
			for _, choice := range list(m["choices"]) {
				c := obj(choice)
				d := obj(c["delta"])
				text += str(d["content"])
				if c["finish_reason"] == "tool_calls" {
					stop = true
				}
				for _, call := range list(d["tool_calls"]) {
					v := obj(call)
					i, ok := integer(v["index"])
					if !ok || i > 1 {
						t.Fatal(v)
					}
					f := obj(v["function"])
					args[i] += str(f["arguments"])
					names[i] += str(f["name"])
					ids[i] += str(v["id"])
				}
			}
		}
		if text != "你好" || args != [2]string{`{"x":1}`, "{}"} || names != [2]string{"first", "second"} || ids != [2]string{"c1", "c2"} || !usage || !stop {
			t.Fatal(out)
		}
	})
}

func TestStreamErrors(t *testing.T) {
	directions(t, func(t *testing.T, from, to string) {
		input := frames(`{"error":{"code":"invalid_api_key","message":"secret"}}`)
		if from == responses {
			input = frames(`{"type":"response.failed","response":{"error":{"code":"invalid_api_key","message":"secret"}}}`)
		}
		if from == anthropic {
			input = "event: error\n" + frames(`{"type":"authentication_error","message":"secret"}`)
		}
		out := translate(t, from, to, input)
		if strings.Contains(out, "secret") || (!strings.Contains(out, "authentication_error") && !strings.Contains(out, "invalid_api_key")) || strings.Contains(out, "message_stop") || strings.Contains(out, "response.completed") {
			t.Fatal(out)
		}
	})
	for _, w := range []io.Writer{shortWriter{}, brokenWriter{}} {
		if err := Stream(chat, responses, strings.NewReader(chatStream), w); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) { return 1, nil }

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("secret") }

// Refuse to deliver the next upstream frame until the delta has been written.
type gatedReader struct {
	dst  *eventBuffer
	tail string
}

func (g *gatedReader) Read(b []byte) (int, error) {
	if !strings.Contains(g.dst.String(), "early") {
		return 0, errors.New("buffered delta")
	}
	if g.tail == "" {
		return 0, io.EOF
	}
	n := copy(b, g.tail)
	g.tail = g.tail[n:]
	return n, nil
}
func TestIncrementalSSE(t *testing.T) {
	for _, sep := range []string{"\n", "\r\n", "\r"} {
		for _, to := range []string{anthropic, responses} {
			var out eventBuffer
			header := strings.Join([]string{"\ufeff: hi", "event: message", "data: {\"choices\":", `data: [{"delta":{"content":"early"}}]}`, "", ""}, sep)
			tail := frames(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`, "[DONE]")
			src := io.MultiReader(iotest.OneByteReader(strings.NewReader(header)), &gatedReader{&out, tail})
			if err := Stream(chat, to, src, &out); err != nil {
				t.Fatal(sep, err, out.String())
			}
		}
	}
}

func TestProviderFrames(t *testing.T) {
	for _, tc := range []struct{ api, reply, stream string }{
		{responses,
			`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"reasoning","encrypted_content":"secret"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"visible"}]}]}`,
			frames(
				`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","encrypted_content":"secret"}}`,
				`{"type":"response.reasoning_summary_text.delta","output_index":0,"delta":"secret"}`,
				`{"type":"response.output_text.delta","output_index":1,"delta":"vis"}`,
				`{"type":"response.output_text.done","output_index":1,"text":"visible"}`,
				`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"reasoning","encrypted_content":"secret"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"visible"}]}]}}`)},
		{anthropic,
			`{"content":[{"type":"redacted_thinking","data":"secret"},{"type":"text","text":"visible"}],"stop_reason":"max_tokens"}`,
			frames(
				`{"type":"message_start","message":{"id":"msg","role":"assistant","content":[]}}`,
				`{"type":"ping"}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"secret"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"secret"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":"visible"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`,
				`{"type":"message_stop"}`)},
	} {
		b, e := Response(tc.api, chat, []byte(tc.reply))
		if e != nil || bytes.Contains(b, []byte("secret")) || !bytes.Contains(b, []byte("visible")) || !bytes.Contains(b, []byte("length")) {
			t.Fatal(e, string(b))
		}
		out := translate(t, tc.api, chat, tc.stream)
		var text string
		for _, line := range strings.Split(out, "\n") {
			if line == "" || line == "data: [DONE]" {
				continue
			}
			m, e := decode([]byte(strings.TrimPrefix(line, "data: ")))
			if e != nil {
				t.Fatal(line)
			}
			for _, v := range list(m["choices"]) {
				text += str(obj(obj(v)["delta"])["content"])
			}
		}
		if strings.Contains(out, "secret") || !strings.Contains(out, "length") || text != "visible" {
			t.Fatal(out)
		}
	}
}

func TestBadStreamFrames(t *testing.T) {
	for _, tc := range []struct{ from, input string }{
		{anthropic, frames(`{"type":"content_block_start","content_block":{"type":"text","text":"secret"}}`, `{"type":"message_stop"}`)},
		{anthropic, frames(`{"type":"message_start","message":{}}`, `{"type":"message_stop"}`)},
		{anthropic, frames(`{"type":"message_start","message":{}}`, `{"type":"content_block_start","content_block":{"type":"text","text":""}}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, `{"type":"message_stop"}`)},
		{responses, frames(`{"type":"response.output_text.delta","delta":"a"}`, `{"type":"response.output_text.done","text":"secret"}`, `{"type":"response.completed","response":{}}`)},
		{responses, frames(`{"type":"response.function_call_arguments.delta","output_index":8192,"delta":"secret"}`, `{"type":"response.completed","response":{}}`)},
		{responses, frames(`{"type":"response.output_text.delta","delta":"x"}`)},
		{responses, frames(`{"type":"response.completed","response":{"status":"in_progress"}}`)},
	} {
		var out bytes.Buffer
		if e := Stream(tc.from, chat, strings.NewReader(tc.input), &out); e == nil || strings.Contains(e.Error(), "secret") || strings.Contains(out.String(), "[DONE]") {
			t.Fatal(e, out.String())
		}
	}
	bad := frames(`{"choices":[{"delta":{"tool_calls":[{"id":"a","function":{"name":"test","arguments":"[1]"}}]},"finish_reason":"tool_calls"}]}`, "[DONE]")
	var out bytes.Buffer
	if e := Stream(chat, anthropic, strings.NewReader(bad), &out); e == nil || strings.Contains(out.String(), "message_stop") {
		t.Fatal(e, out.String())
	}
}

func TestStreamSplitName(t *testing.T) {
	input := frames(
		`{"choices":[{"delta":{"tool_calls":[{"id":"one","function":{"name":"find_","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"file","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, "[DONE]")
	for _, to := range []string{anthropic, responses} {
		out := translate(t, chat, to, input)
		if !strings.Contains(out, "find_file") {
			t.Fatal(out)
		}
	}
}

func TestStreamTextRetention(t *testing.T) {
	directions(t, func(t *testing.T, from, to string) {
		s := stream{from: from, to: to, dst: io.Discard, keys: make(map[string]*slot)}
		for _, text := range []string{"", "你", "好"} {
			if err := s.add("0", part{kind: "text", text: text}, false, false); err != nil {
				t.Fatal(err)
			}
		}
		b := s.keys["0"]
		if from == responses || to == responses {
			if b.data.String() != "你好" {
				t.Fatal("missing Responses text")
			}
		} else if b.data.Cap() != 0 || b.text != "" {
			t.Fatal("emitted text retained")
		}
		if !b.opened || s.size != len("你好") {
			t.Fatal("incorrect text accounting")
		}
		s.size = maxBody - 1
		if err := s.add("0", part{kind: "text", text: "a"}, false, false); err != nil {
			t.Fatal(err)
		}
		if err := s.add("0", part{kind: "text", text: "b"}, false, false); err != tooLarge {
			t.Fatal("text exceeded cumulative limit", err)
		}
	})
}

// Measure the text path while the stream is still open, with a writer that
// doesn't hold any output. Report the cached delta capacity separately from
// the total allocations required to emit the events.
func BenchmarkStreamText(b *testing.B) {
	const chunks = 1024
	text := strings.Repeat("a", 4096)
	for _, pair := range [][2]string{{chat, anthropic}, {anthropic, chat}} {
		b.Run(pair[0]+"-"+pair[1], func(b *testing.B) {
			b.SetBytes(chunks * int64(len(text)))
			b.ReportAllocs()
			var retained int
			for b.Loop() {
				s := stream{from: pair[0], to: pair[1], dst: io.Discard, keys: make(map[string]*slot)}
				for range chunks {
					if err := s.add("0", part{kind: "text", text: text}, false, false); err != nil {
						b.Fatal(err)
					}
				}
				retained = s.keys["0"].data.Cap()
			}
			b.ReportMetric(float64(retained), "cached-B")
		})
	}
}

func TestStreamTruncation(t *testing.T) {
	for _, input := range []string{frames("[DONE]"), frames("secret"), frames(`{"choices":[{"delta":{"content":"part"}}]}`)} {
		var dst bytes.Buffer
		if err := Stream(chat, responses, strings.NewReader(input), &dst); err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(dst.String(), "response.completed") {
			t.Fatal(err, dst.String())
		}
	}
	if err := Stream(chat, anthropic, iotest.ErrReader(errors.New("secret")), io.Discard); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
}

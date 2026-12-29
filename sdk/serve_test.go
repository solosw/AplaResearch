package sdk

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

const initLine = `{"jsonrpc":"2.0","id":1,"method":"plugin.initialize","params":{}}` + "\n"
const callLine = `{"jsonrpc":"2.0","id":"x","method":"test"}` + "\n"

func TestValidPluginID(t *testing.T) {
	for _, id := range []string{"hello", "10", "a-z_1.2", "com10", "Apla.layout.demo", strings.Repeat("a", 256)} {
		if !ValidPluginID(id) {
			t.Errorf("rejected %q", id)
		}
	}
	for _, id := range []string{"", "-hello", "a/b", "abc.", "hello\n", "CoN.txt", "COM1", "LPT9.a", "aPla.Layout", "apla.settings", "apla.plugins", "apla.workspace", "apla.connection", "apla.notification", "apla.storage"} {
		if ValidPluginID(id) {
			t.Errorf("accepted %q", id)
		}
	}
}

func TestRegistration(t *testing.T) {
	for _, methods := range []Methods{{"empty": nil}, {initialize: func(*Host, json.RawMessage) (any, error) { return nil, nil }}} {
		if ServeIO(strings.NewReader(initLine), io.Discard, methods) == nil {
			t.Fatal("invalid registration accepted")
		}
	}
	var out bytes.Buffer
	if err := ServeIO(strings.NewReader(initLine), &out, nil); err != nil || !strings.Contains(out.String(), `"methods":[]`) {
		t.Fatalf("empty registration: %s %v", &out, err)
	}
}

func TestRequestValidation(t *testing.T) {
	var lines []string
	var codes []int
	add := func(line string, code int) {
		lines = append(lines, line)
		codes = append(codes, code)
	}
	add(callLine, -32002)
	add(initLine, 0)
	add("{\n", -32700)
	add(strings.Replace(callLine, "test", "\xff", 1), -32700)
	add(strings.Replace(callLine, "2.0", "1.0", 1), -32600)
	add(strings.Replace(callLine, `"x"`, "false", 1), -32600)
	add(strings.Replace(callLine, "test", "unknown", 1), -32601)
	add(strings.Replace(callLine, "}", `,"params":1}`, 1), -32602)
	add(strings.Replace(callLine, "}", `,"result":null}`, 1), -32600)
	add(strings.Replace(callLine, "test", "private", 1), -32603)
	add(strings.Replace(callLine, "test", "large", 1), -32603)
	lines = append(lines, strings.Replace(callLine, `"id":"x",`, "", 1))
	add(strings.Replace(callLine, `"x"`, "9007199254740993", 1), 0)
	add(strings.Replace(callLine, "}", `,"params":[1]}`, 1), 0)
	var out bytes.Buffer
	methods := Methods{
		"test":    func(_ *Host, params json.RawMessage) (any, error) { return params, nil },
		"private": func(*Host, json.RawMessage) (any, error) { return nil, errors.New("secret") },
		"large":   func(*Host, json.RawMessage) (any, error) { return strings.Repeat("a", maxMessage), nil },
	}
	if err := ServeIO(strings.NewReader(strings.Join(lines, "")), &out, methods); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatal(&out)
	}
	for i, code := range codes {
		var response struct {
			ID     json.RawMessage
			Result json.RawMessage
			Error  *Error
		}
		line, err := out.ReadBytes('\n')
		if err != nil || json.Unmarshal(line, &response) != nil || (response.Result == nil) != (code != 0) ||
			(response.Error == nil) != (code == 0) || code != 0 && response.Error.Code != code {
			t.Fatalf("response %d: wanted %d, got %s", i, code, line)
		}
		if i == len(codes)-2 && (string(response.ID) != "9007199254740993" || string(response.Result) != "{}") ||
			i == len(codes)-1 && (string(response.ID) != `"x"` || string(response.Result) != "[1]") {
			t.Fatalf("changed id or params: %s", line)
		}
	}
	if out.Len() != 0 {
		t.Fatal("unexpected response", &out)
	}
	if ServeIO(strings.NewReader(strings.Repeat("a", maxMessage)), io.Discard, methods) == nil {
		t.Fatal("accepted oversized input")
	}
}

func TestHostCallScope(t *testing.T) {
	var input, out bytes.Buffer
	input.WriteString(initLine + callLine)
	for i := 1; i <= 16; i++ {
		fmt.Fprintf(&input, `{"jsonrpc":"2.0","id":"host-%d","result":null}`+"\n", i)
	}
	var saved Host
	test := func(h *Host, _ json.RawMessage) (any, error) {
		saved = *h
		if h.Call("plugin.initialize", nil, nil) == nil || h.Call("apla.layout.get", true, nil) == nil {
			t.Fatal("invalid host request accepted")
		}
		for range 16 {
			if err := h.Call("apla.layout.get", nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		if saved.Call("apla.layout.get", nil, nil) == nil {
			t.Fatal("accepted 17th host call")
		}
		return nil, nil
	}
	if err := ServeIO(&input, &out, Methods{"test": test}); err != nil || strings.Count(out.String(), "apla.layout.get") != 16 {
		t.Fatal(err, &out)
	}
}

func TestBrokenHostResponse(t *testing.T) {
	for _, line := range []string{"", `{"jsonrpc":"2.0","id":"wrong","result":null}`, `{"jsonrpc":"2.0","id":"host-1","error":null}`, `{"jsonrpc":"2.0","id":"host-1","result":null,"error":{}}`} {
		var out bytes.Buffer
		var saved Host
		test := func(h *Host, _ json.RawMessage) (any, error) {
			saved = *h
			if h.Call("apla.layout.get", nil, nil) == nil {
				t.Fatal("accepted broken response")
			}
			return true, nil
		}
		err := ServeIO(strings.NewReader(initLine+callLine+line), &out, Methods{"test": test})
		if err == nil || bytes.Count(out.Bytes(), []byte("\n")) != 2 || saved.Call("apla.layout.get", nil, nil) == nil {
			t.Fatal(err, &out)
		}
	}
}

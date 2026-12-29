package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Call starts this test binary in a private working directory without test flags.
func TestMain(m *testing.M) {
	if len(os.Args) == 1 {
		if mode, err := os.ReadFile("fixture"); err == nil {
			runFixture(string(mode))
			return
		}
	}
	os.Exit(m.Run())
}

func runFixture(mode string) {
	in := bufio.NewScanner(os.Stdin)
	if !in.Scan() || os.Getenv("APLA_TEST_SECRET") != "" {
		os.Exit(4)
	}
	fmt.Fprintln(os.Stderr, "initialized")
	switch mode {
	case "persistent":
		runPersistentFixture(in)
		return
	case "init callback":
		fmt.Println(`{"jsonrpc":"2.0","id":"early","method":"apla.workspace.current"}`)
		return
	case "timeout":
		time.Sleep(20 * time.Second)
		return
	case "exit":
		os.Exit(9)
	case "bad registration":
		fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{}}`)
		return
	case "bad json":
		fmt.Println("broken")
		return
	}
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"methods":["info"]}}`)
	if !in.Scan() {
		return
	}
	switch mode {
	case "callback":
		fmt.Println(`{"jsonrpc":"2.0","id":42,"method":"apla.layout.get"}`)
		in.Scan()
	case "wrong id":
		fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{}}`)
	case "bad envelope":
		fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{},"error":null}`)
	case "rpc error":
		fmt.Println(`{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"Invalid params"}}`)
	case "late exit":
		fmt.Println(`{"jsonrpc":"2.0","id":2,"result":{}}`)
		os.Exit(5)
	default:
		os.Exit(3)
	}
}

func TestCallWithHost(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"init callback", "callback"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte(mode), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			called := false
			host := func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
				called = true
				cancel()
				if !errors.Is(ctx.Err(), context.Canceled) {
					t.Errorf("callback context: %v", ctx.Err())
				}
				return nil, ctx.Err()
			}
			err := CallWithHost(ctx, exe, dir, filepath.Join(dir, "stderr.log"), "", "info", nil, nil, host)
			if mode == "init callback" {
				if called || err == nil || !strings.Contains(err.Error(), "host calls disabled during plugin.initialize") {
					t.Fatalf("initialization: called=%v, err=%v", called, err)
				}
			} else if !called || !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: called=%v, err=%v", called, err)
			}
		})
	}
}

func TestHostReplies(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"other"}
{"jsonrpc":"2.0","id":2,"method":"apla.layout.get","params":true}
{"jsonrpc":"2.0","id":"ws-1","method":"apla.workspace.current"}
{"jsonrpc":"2.0","id":9007199254740993,"method":"apla.layout.get","params":{"key":"test"}}
{"jsonrpc":"2.0","id":2,"result":"done"}
`)
	var out bytes.Buffer
	var calls []string
	host := func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		calls = append(calls, method+string(params))
		if method == "apla.workspace.current" {
			return nil, errors.New("denied")
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	result, err := exchange(t.Context(), &out, bufio.NewScanner(in), 2, "info", nil, host)
	if err != nil || string(result) != `"done"` || strings.Join(calls, ",") != `apla.workspace.current{},apla.layout.get{"key":"test"}` {
		t.Fatalf("result=%s calls=%v err=%v", result, calls, err)
	}
	out.ReadBytes('\n') // Skip the initial request.
	for _, want := range []struct {
		id     string
		code   int
		result string
	}{
		{"1", -32601, ""}, {"2", -32602, ""}, {`"ws-1"`, -32000, ""}, {"9007199254740993", 0, `{"ok":true}`},
	} {
		line, err := out.ReadBytes('\n')
		var reply struct {
			Version    string `json:"jsonrpc"`
			ID, Result json.RawMessage
			Error      struct{ Code int }
		}
		if err != nil || json.Unmarshal(line, &reply) != nil || reply.Version != "2.0" ||
			string(reply.ID) != want.id || reply.Error.Code != want.code || string(reply.Result) != want.result {
			t.Fatalf("reply for %s: %s", want.id, line)
		}
	}
}

func TestHostCallLimit(t *testing.T) {
	for _, count := range []int{16, 17} {
		var in bytes.Buffer
		for i := range count {
			fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":"apla.layout.get"}`+"\n", i)
		}
		in.WriteString(`{"jsonrpc":"2.0","id":2,"result":true}`)
		calls := 0
		host := func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
			calls++
			return json.RawMessage("null"), nil
		}
		_, err := exchange(t.Context(), &bytes.Buffer{}, bufio.NewScanner(&in), 2, "info", nil, host)
		if calls != 16 || (count == 16 && err != nil) || (count == 17 && (err == nil || !strings.Contains(err.Error(), "too many host calls"))) {
			t.Fatalf("%d requests: calls=%d err=%v", count, calls, err)
		}
	}
}

func TestCall(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APLA_TEST_SECRET", "not-for-plugins")
	for _, tc := range []struct{ mode, method, want string }{
		{"init", "", ""}, {"unknown", "other", "unregistered"},
		{"callback", "info", "host calls disabled"},
		{"exit", "info", "exit status 9"}, {"late exit", "info", "exit status 5"},
		{"bad registration", "info", "invalid methods"}, {"bad json", "info", "decode"},
		{"wrong id", "info", "expected id 2"}, {"bad envelope", "info", "invalid JSON-RPC"},
		{"rpc error", "info", "-32602: Invalid params"}, {"timeout", "info", "deadline"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte(tc.mode), 0600); err != nil {
				t.Fatal(err)
			}
			log := filepath.Join(dir, "stderr.log")
			ctx := t.Context()
			if tc.mode == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 250*time.Millisecond)
				defer cancel()
			}
			var reg struct{ Methods []string }
			err := Call(ctx, exe, dir, log, "", tc.method, nil, &reg)
			if tc.mode == "timeout" {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("got %v", err)
				}
				return
			}
			if tc.want == "" {
				if err != nil || strings.Join(reg.Methods, ",") != "info" {
					t.Fatalf("init: %+v, %v", reg, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if data, err := os.ReadFile(log); err != nil || string(data) != "initialized\n" {
				t.Fatalf("stderr: %q, %v", data, err)
			}
		})
	}
}

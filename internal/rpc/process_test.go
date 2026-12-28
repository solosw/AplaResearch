package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func runPersistentFixture(in *bufio.Scanner) {
	fmt.Println(`{"jsonrpc":"2.0","id":1,"result":{"methods":["info","reject","callback","hang","bad","exit"]}}`)
	for id := 2; in.Scan(); id++ {
		var req struct {
			ID     int
			Method string
		}
		if json.Unmarshal(in.Bytes(), &req) != nil || req.ID != id {
			os.Exit(7)
		}
		fmt.Fprintln(os.Stderr, req.Method)
		switch req.Method {
		case "info":
			fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":[%d,%d,%q,%q]}`+"\n", id, os.Getpid(), id, os.Getenv("APLA_WORKSPACE"), os.Getenv("APLA_OWNER"))
		case "reject":
			fmt.Printf(`{"jsonrpc":"2.0","id":%d,"error":{"code":-32001,"message":"rejected"}}`+"\n", id)
		case "callback":
			fmt.Println(`{"jsonrpc":"2.0","id":"host","method":"apla.layout.get"}`)
			var reply struct{ Result json.RawMessage }
			if !in.Scan() || json.Unmarshal(in.Bytes(), &reply) != nil || reply.Result == nil {
				os.Exit(8)
			}
			fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", id, reply.Result)
		case "hang":
			time.Sleep(20 * time.Second)
		case "bad":
			fmt.Println(`{"jsonrpc":"2.0","id":1,"result":true}`)
		case "exit":
			fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":true}`+"\n", id)
			os.Exit(9)
		default:
			os.Exit(10)
		}
	}
}

func startFixture(t *testing.T) (*Process, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte("persistent"), 0600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "log")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel() // Startup cancellation must not affect subsequent requests.
	p, err := Start(ctx, exe, dir, log, "work", "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, log
}

func TestProcessReuse(t *testing.T) {
	t.Setenv("APLA_TEST_SECRET", "not-for-plugins")
	p, log := startFixture(t)
	var registration struct{ Methods []string }
	if err := p.Call(t.Context(), "", nil, &registration, nil); err != nil || !slices.Contains(registration.Methods, "info") {
		t.Fatalf("registration: %v %v", registration, err)
	}
	if err := p.Call(t.Context(), "unknown", nil, nil, nil); err == nil {
		t.Fatal("accepted unknown method")
	}
	var remote *RemoteError
	if err := p.Call(t.Context(), "reject", nil, nil, nil); !errors.As(err, &remote) || remote.Code != -32001 || remote.Method != "reject" {
		t.Fatalf("missing error details: %v", err)
	}
	var raw json.RawMessage
	if err := p.Call(t.Context(), "info", nil, &raw, nil); err != nil || string(raw) != fmt.Sprintf(`[%d,3,"work","owner"]`, p.PID()) {
		t.Fatalf("info: %s %v", raw, err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			var got int
			err := p.Call(t.Context(), "callback", nil, &got, func(context.Context, string, json.RawMessage) (json.RawMessage, error) { return json.Marshal(i) })
			if err != nil || got != i {
				t.Errorf("callback %d: %d %v", i, got, err)
			}
		})
	}
	wg.Wait()
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil || p.Wait() != nil {
		t.Fatalf("idempotent close: %v", err)
	}
	data, err := os.ReadFile(log)
	if err != nil || string(data) != "initialized\nreject\ninfo\n"+strings.Repeat("callback\n", 12) {
		t.Fatalf("unexpected process log: %q %v", data, err)
	}
}

func TestProcessCancelWaiting(t *testing.T) {
	p, _ := startFixture(t)
	host := func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		waiting, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		if err := p.Call(waiting, "info", nil, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting call: %v", err)
		}
		return json.RawMessage("true"), nil
	}
	if err := p.Call(t.Context(), "callback", nil, nil, host); err != nil {
		t.Fatal(err)
	}
	if err := p.Call(t.Context(), "info", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestProcessFailures(t *testing.T) {
	for _, method := range []string{"bad", "hang", "exit"} {
		t.Run(method, func(t *testing.T) {
			p, log := startFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			var result bool
			err := p.Call(ctx, method, nil, &result, nil)
			switch method {
			case "bad":
				if err == nil || !strings.Contains(err.Error(), "expected id 2") {
					t.Fatal(err)
				}
			case "hang":
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			case "exit":
				if err != nil || !result {
					t.Fatalf("lost last response: %v %v", result, err)
				}
			}
			select {
			case <-p.Done():
			case <-time.After(3 * time.Second):
				t.Fatal("plugin still running")
			}
			if err := p.Wait(); err == nil {
				t.Fatal("missing exit status")
			}
			if err := p.Call(t.Context(), "info", nil, nil, nil); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("unusable process accepted request: %v", err)
			}
			if data, err := os.ReadFile(log); err != nil || string(data) != "initialized\n"+method+"\n" {
				t.Fatalf("unexpected replay: %q %v", data, err)
			}
		})
	}
}

func TestProcessCloseDuringHostCall(t *testing.T) {
	p, _ := startFixture(t)
	entered := make(chan struct{})
	returned := make(chan error, 1)
	go func() {
		returned <- p.Call(t.Context(), "callback", nil, nil, func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("missing callback")
	}
	p.Close()
	select {
	case err := <-returned:
		if err == nil {
			t.Fatal("interrupted call succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("active callback outlived close")
	}
}

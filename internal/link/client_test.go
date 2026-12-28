package link

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
)

func fakeCore(t *testing.T) (*Client, *yamux.Session) {
	t.Helper()
	a, b := net.Pipe()
	core, err := yamux.Server(a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.Close() })
	client, err := New(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, core
}

func beginCall(t *testing.T, core *yamux.Session, call func() error) (net.Conn, Request, <-chan error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	stream, err := core.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	var req Request
	if err := Read(stream, &req); err != nil {
		t.Fatal(err)
	}
	return stream, req, done
}

func send(t *testing.T, s net.Conn, v any) {
	t.Helper()
	if err := Write(s, v); err != nil {
		t.Fatal(err)
	}
}

func TestHostCalls(t *testing.T) {
	client, core := fakeCore(t)
	client.SetHostHandler(func(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
		// Replacing the handler must not deadlock or change an in-flight call.
		client.SetHostHandler(nil)
		if id != "example" || string(params) != "42" {
			t.Errorf("unexpected callback %q %s", id, params)
		}
		if method == "fail" {
			return json.RawMessage("false"), errors.New("denied")
		}
		return json.Marshal(method)
	})
	var result int
	s, req, done := beginCall(t, core, func() error {
		return client.Call(t.Context(), "example", "run", nil, &result)
	})
	if req.Version != 2 || req.Op != "call" || !req.HostCalls {
		t.Fatalf("unexpected request %+v", req)
	}
	cb := Request{Version: Version, Op: "host.call", ID: req.ID, Params: json.RawMessage("42")}
	for _, method := range []string{"fail", "ok"} {
		cb.Method = method
		send(t, s, Reply{Callback: &cb})
		var rep Reply
		if err := Read(s, &rep); err != nil {
			t.Fatal(err)
		}
		if method == "fail" && (rep.Error != "denied" || string(rep.Result) != "null") ||
			method == "ok" && (rep.Error != "" || string(rep.Result) != "\"ok\"") {
			t.Fatalf("%s: %+v", method, rep)
		}
	}
	send(t, s, Reply{Result: json.RawMessage("99")})
	if err := <-done; err != nil || result != 99 {
		t.Fatalf("result %d: %v", result, err)
	}
}

func TestV2Compatibility(t *testing.T) {
	for field, frame := range map[string]any{"HostCalls": Request{}, "Workspace": Request{}, "Callback": Reply{}, "SettingsPage": Plugin{}, "Usage": Plugin{}} {
		data, err := json.Marshal(frame)
		if err != nil || strings.Contains(string(data), field) {
			t.Fatalf("legacy frame %s: %v", data, err)
		}
	}
	client, core := fakeCore(t)
	for _, enabled := range []bool{false, true} {
		if enabled {
			client.SetHostHandler(func(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
				return nil, errors.New("unexpected callback")
			})
		}
		var result int
		s, req, done := beginCall(t, core, func() error {
			return client.Call(t.Context(), "example", "run", nil, &result)
		})
		if req.Version != 2 || req.HostCalls != enabled {
			t.Fatalf("unexpected request %+v", req)
		}
		send(t, s, struct{ Result int }{23})
		if err := <-done; err != nil || result != 23 {
			t.Fatalf("legacy reply %d: %v", result, err)
		}
	}
}

func TestLegacyWorkspaceSnapshot(t *testing.T) {
	client, core := fakeCore(t)
	var snap *Snapshot
	s, req, done := beginCall(t, core, func() error {
		var err error
		snap, err = client.Update(WithWorkspace(t.Context(), "/A"), Request{Op: "list"})
		return err
	})
	if req.Version != 2 || req.Workspace != nil {
		t.Fatalf("unexpected list request %+v", req)
	}
	send(t, s, json.RawMessage(`{"Snapshot":{"Workspace":"/B","Plugins":[{"ID":"demo","Enabled":true}]}}`))
	if err := <-done; err != nil || snap.Workspace != "/B" || snap.OpenWorkspaces != nil {
		t.Fatalf("legacy snapshot %+v: %v", snap, err)
	}
	if len(snap.Plugins) != 1 || snap.Plugins[0] != (Plugin{ID: "demo", Enabled: true}) {
		t.Fatalf("legacy plugin: %+v", snap.Plugins)
	}
}

func TestStreamWithHostHandler(t *testing.T) {
	client, core := fakeCore(t)
	client.SetHostHandler(func(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
		t.Error("stream invoked handler")
		return nil, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var conn net.Conn
	s, req, done := beginCall(t, core, func() error {
		var err error
		conn, err = client.OpenStream(ctx, "example")
		return err
	})
	if req.Op != "stream" || req.HostCalls {
		t.Fatalf("unexpected stream request %+v", req)
	}
	send(t, s, Reply{})
	if _, err := s.Write([]byte{0, 255}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var raw [2]byte
	if _, err := io.ReadFull(conn, raw[:]); err != nil || raw != [2]byte{0, 255} {
		t.Fatalf("stream data %x: %v", raw, err)
	}
	cancel()
	if _, err := conn.Read(raw[:]); err == nil {
		t.Fatal("stream still readable after cancellation")
	}
}

func TestRejectHostCalls(t *testing.T) {
	for _, test := range []string{"disabled", "list", "stream", "version", "op", "id", "method", "limit"} {
		t.Run(test, func(t *testing.T) {
			client, core := fakeCore(t)
			if test != "disabled" {
				client.SetHostHandler(func(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
					if test != "limit" {
						t.Error("unexpected callback")
					}
					return nil, nil
				})
			}
			op := "call"
			if test == "list" || test == "stream" {
				op = test
			}
			s, req, done := beginCall(t, core, func() error {
				_, _, err := client.exchange(t.Context(), Request{Op: op, ID: "example", HostCalls: true})
				return err
			})
			if req.HostCalls != (op == "call" && test != "disabled") {
				t.Fatalf("unexpected request %+v", req)
			}
			cb := Request{Version: Version, Op: "host.call", ID: req.ID, Method: "run"}
			switch test {
			case "version":
				cb.Version++
			case "op":
				cb.Op = "call"
			case "id":
				cb.ID = "other"
			case "method":
				cb.Method = ""
			case "limit":
				for range maxHostCalls {
					send(t, s, Reply{Callback: &cb})
					if err := Read(s, &Reply{}); err != nil {
						t.Fatal(err)
					}
				}
			}
			send(t, s, Reply{Callback: &cb})
			if err := Read(s, &Reply{}); !errors.Is(err, io.EOF) {
				t.Fatalf("expected stream close, got %v", err)
			}
			if err := <-done; err == nil {
				t.Error("unexpected success")
			}
		})
	}
}

func TestHostCallInterrupted(t *testing.T) {
	for _, test := range []string{"cancel", "session"} {
		t.Run(test, func(t *testing.T) {
			client, core := fakeCore(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan context.Context, 1)
			release := make(chan struct{})
			defer close(release)
			client.SetHostHandler(func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
				started <- ctx
				<-release
				return nil, nil
			})
			s, req, done := beginCall(t, core, func() error {
				return client.Call(ctx, "example", "run", nil, nil)
			})
			latest := time.Now().Add(15 * time.Second)
			send(t, s, Reply{Callback: &Request{Version: Version, Op: "host.call", ID: req.ID, Method: "run"}})
			var hostCtx context.Context
			select {
			case hostCtx = <-started:
				if deadline, ok := hostCtx.Deadline(); !ok || deadline.After(latest) {
					t.Fatalf("handler deadline %v", deadline)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("handler did not start")
			}
			want := context.Canceled
			if test == "session" {
				core.Close()
				want = yamux.ErrSessionShutdown
			} else {
				cancel()
			}
			select {
			case err := <-done:
				if !errors.Is(err, want) || hostCtx.Err() == nil {
					t.Fatalf("call: %v, handler: %v", err, hostCtx.Err())
				}
			case <-time.After(2 * time.Second):
				t.Fatal("call still waiting for handler")
			}
		})
	}
}

func TestRepositoryDeadline(t *testing.T) {
	for _, tc := range []struct {
		op, path string
		want     time.Duration
	}{
		{"install", "https://example.invalid/plugin", 2 * time.Minute},
		{"update", "unsupported://example.invalid/plugin", 2 * time.Minute},
		{"update", "git+ssh://example.invalid/plugin", 2 * time.Minute},
		{"install", "/tmp/plugin", 15 * time.Second},
		{"install", "/tmp/pkg://plugin", 15 * time.Second},
		{"update", "~/pkg://plugin", 15 * time.Second},
		{"install", "local/pkg://plugin", 15 * time.Second},
		{"workspace.open", "https://example.invalid/plugin", 15 * time.Second},
	} {
		if got := requestTimeout(Request{Op: tc.op, Path: tc.path}); got != tc.want {
			t.Fatalf("%s %s: got %s, want %s", tc.op, tc.path, got, tc.want)
		}
	}
}

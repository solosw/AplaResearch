//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func termRun(t *testing.T, h *clientTerminals, ctx context.Context, dir, method string, p terminalRequest) (any, error) {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	title, detail, run, err := h.prepare(ctx, dir, "terminal/"+method, raw)
	if err != nil {
		return nil, err
	}
	if (title != "") != (method == "create") || (detail != "") != (method == "create") {
		t.Fatalf("approval for %s: %q %q", method, title, detail)
	}
	return run()
}

func TestClientTerminalLifecycle(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var h clientTerminals
	defer h.close()
	if err := os.WriteFile(filepath.Join(dir, "sample.txt"), []byte("abc\n你好啊\n"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"sessionId":"a","command":"grep","args":["-n","好","sample.txt"],"outputByteLimit":8}`)
	title, detail, run, err := h.prepare(ctx, dir, "terminal/create", raw)
	if err != nil || !strings.Contains(title, "grep") || len(h.terminals) != 0 {
		t.Fatalf("approval: %s %v", title, err)
	}
	for _, want := range []string{dir, "grep", "-n", "好", "sample.txt", "本机账户"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("incomplete command preview: %s", detail)
		}
	}
	result, err := run()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = run(); err == nil {
		t.Fatal("reused approval")
	}
	p := terminalRequest{SessionID: "a", TerminalID: result.(map[string]string)["terminalId"]}
	foreign := p
	foreign.SessionID = "b"
	for _, method := range []string{"wait_for_exit", "kill", "release", "output"} {
		if _, err = termRun(t, &h, ctx, dir, method, foreign); err == nil {
			t.Fatal("foreign terminal allowed", method)
		}
	}
	status, err := termRun(t, &h, ctx, dir, "wait_for_exit", p)
	if err != nil || status.(map[string]any)["exitCode"] != 0 {
		t.Fatal(status, err)
	}
	result, err = termRun(t, &h, ctx, dir, "output", p)
	if err != nil {
		t.Fatal(err)
	}
	output := result.(map[string]any)
	if output["output"] != "好啊\n" || output["truncated"] != true || output["exitStatus"] == nil {
		t.Fatal(output)
	}
	if _, err = termRun(t, &h, ctx, dir, "release", p); err != nil {
		t.Fatal(err)
	}
	if _, err = termRun(t, &h, ctx, dir, "output", p); err == nil {
		t.Fatal("released terminal still visible")
	}
}

func TestClientTerminalPolicy(t *testing.T) {
	dir := t.TempDir()
	other := t.TempDir()
	var h clientTerminals
	defer h.close()
	if err := os.WriteFile(filepath.Join(dir, "example.txt"), []byte("password=never-return"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []terminalRequest{
		{Command: "pwd", Cwd: other}, {Command: "pwd", Cwd: filepath.Join(dir, "outside")}, {Command: "pwd", Cwd: "."},
		{Command: "sh", Args: []string{"-c", "true"}}, {Command: filepath.Join(dir, "pwd")}, {Command: "ls", Args: []string{".."}},
		{Command: "echo", Args: []string{"password=secret"}}, {Command: "pwd", Env: []json.RawMessage{json.RawMessage(`{"name":"X","value":"Y"}`)}},
		{Command: "cat", Args: []string{".env"}}, {Command: "cat", Args: []string{"example.txt"}}, {Command: "cat", Args: []string{"../anything"}},
		{Command: "printf", Args: []string{"%9999999999s"}}, {Command: "grep", Args: []string{"-f", "x", "example.txt"}},
	} {
		p.SessionID = "a"
		if _, err := termRun(t, &h, t.Context(), dir, "create", p); err == nil {
			t.Fatal("accepted invalid terminal request", p.Command)
		}
	}
	if len(h.terminals) != 0 {
		t.Fatal("launched untrusted program")
	}
	if err := os.WriteFile(filepath.Join(dir, "review.txt"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, run, err := h.prepare(t.Context(), dir, "terminal/create", json.RawMessage(`{"sessionId":"a","command":"cat","args":["review.txt"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "review.txt"), filepath.Join(dir, "old.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("old.txt", filepath.Join(dir, "review.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil {
		t.Fatal("replaced input after approval")
	}
}

func TestClientTerminalStop(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var h clientTerminals
	defer h.close()
	p := terminalRequest{SessionID: "a", Command: "sleep", Args: []string{"30"}}
	var ids []string
	for range terminalLimit {
		result, err := termRun(t, &h, ctx, dir, "create", p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, result.(map[string]string)["terminalId"])
	}
	if _, err := termRun(t, &h, ctx, dir, "create", p); err == nil {
		t.Fatal("unbounded processes")
	}
	p.TerminalID = ids[0]
	if _, err := termRun(t, &h, ctx, dir, "kill", p); err != nil {
		t.Fatal(err)
	}
	status, err := termRun(t, &h, ctx, dir, "wait_for_exit", p)
	if err != nil || status.(map[string]any)["signal"] != "SIGKILL" {
		t.Fatal(status, err)
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { _, _ = h.action(ctx, "terminal/output", terminalRequest{SessionID: "a", TerminalID: id}) })
	}
	other := h.terminals[ids[1]]
	cancel()
	select {
	case <-other.done:
	case <-time.After(3 * time.Second):
		t.Fatal("process survived turn cancellation")
	}
	h.close()
	wg.Wait()
	if len(h.terminals) != 0 {
		t.Fatal("terminal leak")
	}
	if _, err := termRun(t, &h, t.Context(), dir, "create", p); err == nil {
		t.Fatal("launch after close")
	}
}

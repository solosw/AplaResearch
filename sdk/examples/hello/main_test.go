package main

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/solosw/AplaResearch/sdk/rpc"
)

func TestHelloWithHost(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "hello")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	log := filepath.Join(dir, "plugin.log")
	var registration struct{ Methods []string }
	if err := rpc.Call(t.Context(), bin, dir, log, "", "", nil, &registration); err != nil || !slices.Equal(registration.Methods, []string{"hello", "workspace"}) {
		t.Fatal(err, registration)
	}
	proc, err := rpc.Start(t.Context(), bin, dir, log, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	var remote *rpc.RemoteError
	if err := proc.Call(t.Context(), "hello", nil, nil, nil); !errors.As(err, &remote) || remote.Code != -32602 {
		t.Fatal(err)
	}
	var greeting struct{ Message string }
	if err := proc.Call(t.Context(), "hello", map[string]string{"name": "Ada"}, &greeting, nil); err != nil || greeting.Message != "你好，Ada！" {
		t.Fatal(err, greeting)
	}
	allowed := false
	host := func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if method != "apla.workspace.current" || string(params) != "{}" {
			t.Fatalf("unexpected callback %s %s", method, params)
		}
		if !allowed {
			return nil, errors.New("denied")
		}
		return json.RawMessage(`{"path":"/work"}`), nil
	}
	if err := proc.Call(t.Context(), "workspace", nil, nil, host); !errors.As(err, &remote) || remote.Code != -32000 || remote.Message != "denied" {
		t.Fatal(err)
	}
	allowed = true
	var result struct{ Path string }
	if err := proc.Call(t.Context(), "workspace", nil, &result, host); err != nil || result.Path != "/work" {
		t.Fatal(err, result)
	}
}

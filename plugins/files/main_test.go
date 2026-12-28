package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"aplaresearch/internal/rpc"
)

func TestJSONText(t *testing.T) {
	for input, want := range map[string]bool{
		`"\ud800"`:       false,
		`"\udfff"`:       false,
		`"\ud800\u1234"`: false,
		`"\uD835\uDC00"`: true,
		`"\\ud800"`:      true,
		`"\ufffd"`:       true,
	} {
		if validJSONText([]byte(input)) != want {
			t.Error(input)
		}
	}
}

func TestManifest(t *testing.T) {
	b, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID, Name, Version string
		Entries           map[string]string
		Sidebar           struct{ Buttons []struct{ ID, Title string } }
	}
	if json.Unmarshal(b, &m) != nil || m.ID != "files" || m.Name != "文件" || m.Version != "1.3.0" || len(m.Entries) != 6 || len(m.Sidebar.Buttons) != 1 || m.Sidebar.Buttons[0].ID != "files" || m.Sidebar.Buttons[0].Title != "文件" {
		t.Fatalf("manifest: %+v", m)
	}
	for _, platform := range []string{"darwin", "linux", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			key := platform + "-" + arch
			want := "bin/" + key + "/files"
			if platform == "windows" {
				want += ".exe"
			}
			if m.Entries[key] != want {
				t.Errorf("%s: %q", key, m.Entries[key])
			}
		}
	}
}

func TestRPC(t *testing.T) {
	data, workspace := t.TempDir(), t.TempDir()
	bin := filepath.Join(data, "files")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v, %s", err, b)
	}
	log := filepath.Join(data, "stderr")
	var registration struct{ Methods []string }
	if err := rpc.Call(t.Context(), bin, data, log, "", "", nil, &registration); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"sidebar.activate", "files.list", "files.read", "files.write", "files.create", "files.copy", "files.rename", "files.delete", "files.search"} {
		if !slices.Contains(registration.Methods, method) {
			t.Errorf("missing %s", method)
		}
		if method != "sidebar.activate" {
			err := rpc.Call(t.Context(), bin, data, log, "", method, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "打开工作目录") {
				t.Errorf("%s without workspace: %v", method, err)
			}
		}
	}
	for _, ws := range []string{"", workspace} {
		calls := 0
		host := func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			calls++
			var page map[string]any
			if method != "apla.layout.registerPage" || json.Unmarshal(params, &page) != nil || !reflect.DeepEqual(page, map[string]any{"id": "files", "title": "文件", "kind": "editor", "open": true}) {
				t.Errorf("callback %s %s", method, params)
			}
			return json.RawMessage(`{"ok":true}`), nil
		}
		args := map[string]string{"kind": "button", "id": "files", "folder": ws}
		var result map[string]string
		err := rpc.CallWithHost(t.Context(), bin, data, log, ws, "sidebar.activate", args, &result, host)
		if err != nil || calls != 1 || result["title"] != "文件" || result["text"] == "" {
			t.Fatalf("callback %d, %v, %v", calls, result, err)
		}
		err = rpc.CallWithHost(t.Context(), bin, data, log, ws, "sidebar.activate", args, nil, func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
			return nil, errors.New("拒绝注册")
		})
		if err == nil || !strings.Contains(err.Error(), "拒绝注册") {
			t.Fatalf("host rejection: %v", err)
		}
	}
	call := func(method string, args map[string]any) map[string]any {
		t.Helper()
		var result map[string]any
		if err := rpc.Call(t.Context(), bin, data, log, workspace, "files."+method, args, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, op := range []struct {
		method string
		args   map[string]any
	}{
		{"create", map[string]any{"path": "目录", "dir": true}},
		{"create", map[string]any{"path": "目录/a", "dir": false}},
		{"copy", map[string]any{"path": "目录/a", "to": "目录/c"}},
		{"delete", map[string]any{"path": "目录/c"}},
		{"rename", map[string]any{"path": "目录/a", "to": "b"}},
		{"delete", map[string]any{"path": "目录"}},
	} {
		if result := call(op.method, op.args); result["ok"] != true {
			t.Fatalf("%s: %v", op.method, result)
		}
	}
	if result := call("list", map[string]any{"path": ""}); !reflect.DeepEqual(result["entries"], []any{map[string]any{"name": "b", "dir": false}}) {
		t.Fatal(result)
	}
	path := map[string]any{"path": "b"}
	before := call("read", path)
	if before["text"] != "" || before["revision"] != digest(nil) {
		t.Fatal(before)
	}
	text := "一\r\n中文abc\r\n"
	after := call("write", map[string]any{"path": "b", "revision": before["revision"], "text": text})
	if after["revision"] != digest([]byte(text)) || call("read", path)["text"] != text {
		t.Fatal(after)
	}
	result := call("search", map[string]any{"query": "abc"})
	if result["truncated"] != false || !reflect.DeepEqual(result["matches"], []any{map[string]any{"path": "b", "line": float64(2), "column": float64(3), "text": "中文abc"}}) {
		t.Fatal(result)
	}
	if err := os.WriteFile(filepath.Join(workspace, "b"), []byte(strings.Repeat("\n", maxText)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "files.read", path, nil); err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("oversized RPC reply: %v", err)
	}
}

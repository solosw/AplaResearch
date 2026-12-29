package main

import (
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

	"github.com/solosw/AplaResearch/sdk/rpc"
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
		ID, Name, NameEn, DescriptionEn, Version string
		Persistent, Editor                       bool
		Entries                                  map[string]string
		Sidebar                                  json.RawMessage
	}
	if json.Unmarshal(b, &m) != nil || m.ID != "files" || m.Name != "文件" || m.NameEn != "Files" || m.DescriptionEn == "" || !m.Editor || m.Version != "1.6.0" || !m.Persistent || len(m.Entries) != 6 || m.Sidebar != nil {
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
	if slices.Contains(registration.Methods, "sidebar.activate") {
		t.Fatal("Files must not register a sidebar action")
	}
	for _, method := range []string{"files.list", "files.identify", "files.read", "files.write", "files.create", "files.copy", "files.paste", "files.rename", "files.delete", "files.search"} {
		if !slices.Contains(registration.Methods, method) {
			t.Errorf("missing %s", method)
		}
		err := rpc.Call(t.Context(), bin, data, log, "", method, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "打开工作目录") {
			t.Errorf("%s without workspace: %v", method, err)
		}
	}
	proc, err := rpc.Start(t.Context(), bin, data, log, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	call := func(method string, args map[string]any) map[string]any {
		t.Helper()
		var result map[string]any
		if err := proc.Call(t.Context(), "files."+method, args, &result, nil); err != nil {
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
	if result := call("paste", map[string]any{"path": "b", "destination": "", "cut": false}); result["path"] != "b copy" {
		t.Fatal(result)
	}
	before := call("read", path)
	if before["text"] != "" || before["revision"] != digest(nil) {
		t.Fatal(before)
	}
	text := "一\r\n中文abc\r\n"
	after := call("write", map[string]any{"path": "b", "revision": before["revision"], "text": text})
	if after["revision"] != digest([]byte(text)) || call("read", path)["text"] != text {
		t.Fatal(after)
	}
	items := call("identify", map[string]any{"paths": []string{filepath.Join(workspace, "b")}})["items"]
	if !reflect.DeepEqual(items, []any{map[string]any{"path": "b", "name": "b", "kind": "file", "size": float64(len(text)), "mime": "application/octet-stream"}}) {
		t.Fatal(items)
	}
	result := call("search", map[string]any{"query": "abc"})
	if result["truncated"] != false || !reflect.DeepEqual(result["matches"], []any{map[string]any{"path": "b", "line": float64(2), "column": float64(3), "text": "中文abc"}}) {
		t.Fatal(result)
	}
	if err := os.WriteFile(filepath.Join(workspace, "b"), []byte(strings.Repeat("\n", maxText)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := proc.Call(t.Context(), "files.read", path, nil, nil); err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("oversized RPC reply: %v", err)
	}
	var remote *rpc.RemoteError
	if err := proc.Call(t.Context(), "files.read", nil, nil, nil); !errors.As(err, &remote) || strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("previous request's path leaked: %v", err)
	}
	if err := os.Rename(workspace, filepath.Join(filepath.Dir(workspace), "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if result := call("list", map[string]any{}); !reflect.DeepEqual(result["entries"], []any{}) {
		t.Fatalf("stale workspace root: %v", result)
	}
}

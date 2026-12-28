package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func clientFileJSON(t *testing.T, fields map[string]any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestClientFileRead(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "read.txt")
	full := "one\r\n二\rthree\n"
	if err := os.WriteFile(path, []byte(full), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		line, limit any
		want        string
	}{
		{nil, nil, full}, {1, nil, full}, {2, 1, "二"}, {2, nil, "二\nthree"}, {99, 1, ""}, {1, 0, ""}, {1, 2147483647, "one\n二\nthree"},
	} {
		raw := clientFileJSON(t, map[string]any{"path": path, "line": test.line, "limit": test.limit, "sessionId": "s"})
		title, detail, run, err := prepareClientFile(root, "fs/read_text_file", raw)
		if err != nil || !strings.Contains(title, "read.txt") || !strings.Contains(detail, path) || strings.Contains(detail, "one") {
			t.Fatalf("read preview %q %q %v", title, detail, err)
		}
		out, err := run()
		if err != nil || out.(map[string]string)["content"] != test.want {
			t.Fatalf("%+v got %v err %v", test, out, err)
		}
		if _, err := run(); err == nil {
			t.Fatal("reused read grant")
		}
	}
}

func TestClientFileReject(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "note.txt")
	if err := os.WriteFile(path, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	reject := func(method string, fields map[string]any) {
		t.Helper()
		_, _, run, err := prepareClientFile(root, method, clientFileJSON(t, fields))
		if err == nil {
			result, err := run()
			if err == nil {
				t.Fatalf("unsafe request %v returned %v", fields["path"], result)
			}
		}
	}
	for _, bad := range []string{root, "note.txt", filepath.Join(t.TempDir(), "other"), root + "/dir/../note.txt", root + "/../note.txt", root + "/a\nb", root + "/a\u202ehello", root + "/.env", root + "/.git/config", root + "/id_rsa", root + "/customer.pem", root + "/missing/new.txt"} {
		reject("fs/read_text_file", map[string]any{"path": bad})
		reject("fs/write_text_file", map[string]any{"path": bad, "content": "bad"})
	}
	for _, bad := range []any{nil, 33, "x\x00y", "token=private", strings.Repeat("x", clientFileLimit+1)} {
		reject("fs/write_text_file", map[string]any{"path": path, "content": bad})
	}
	for _, bad := range []any{-1, 0, 1.5, "1"} {
		reject("fs/read_text_file", map[string]any{"path": path, "line": bad})
	}
	reject("fs/read_text_file", map[string]any{"path": path, "limit": -1})
	reject("fs/other", map[string]any{"path": path})
	for _, data := range []string{"a\x00b", "\xff", "password=abc", strings.Repeat("x", clientFileLimit+1)} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		reject("fs/read_text_file", map[string]any{"path": path})
		reject("fs/write_text_file", map[string]any{"path": path, "content": "blocked"})
		if got, err := os.ReadFile(path); err != nil || string(got) != data {
			t.Fatal("unsafe write")
		}
	}
}

func TestClientFileLinkSwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("link privileges")
	}
	root := t.TempDir()
	parent := filepath.Join(root, "src")
	other := filepath.Join(root, "renamed")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "a.txt")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := clientFileJSON(t, map[string]any{"path": path})
	_, _, run, err := prepareClientFile(root, "fs/read_text_file", raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(parent, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("renamed", parent); err != nil {
		t.Fatal(err)
	}
	if _, err := run(); err == nil {
		t.Fatal("read after parent replaced with symlink")
	}
	if _, _, _, err := prepareClientFile(root, "fs/read_text_file", raw); err == nil {
		t.Fatal("parent symlink")
	}
	name := filepath.Join(other, "a.txt")
	if err := os.Link(name, filepath.Join(root, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(name, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{name, filepath.Join(root, "link"), filepath.Join(root, "hard")} {
		raw := clientFileJSON(t, map[string]any{"path": name, "content": "replace"})
		if _, _, _, err := prepareClientFile(root, "fs/write_text_file", raw); err == nil {
			t.Fatalf("accepted link %s", name)
		}
	}
}

func TestClientFileWrite(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file.md")
	request := func(body string) func() (any, error) {
		t.Helper()
		title, detail, run, err := prepareClientFile(root, "fs/write_text_file", clientFileJSON(t, map[string]any{"path": path, "content": body}))
		if runtime.GOOS == "windows" {
			if err == nil {
				t.Fatal("Windows accepted write")
			}
			return nil
		}
		if err != nil || !strings.Contains(title, "file.md") || !strings.Contains(detail, path) || !utf8.ValidString(detail) || len(detail) > 5200 {
			t.Fatalf("unexpected preview %q %v", title, err)
		}
		return run
	}
	create := request("one")
	if runtime.GOOS == "windows" {
		return
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created before approval")
	}
	late := request("two")
	if _, err := create(); err != nil {
		t.Fatal(err)
	}
	if _, err := late(); err == nil {
		t.Fatal("overwrote newly created file")
	}
	if _, err := create(); err == nil {
		t.Fatal("reused write approval")
	}
	replace := request("two")
	if got, err := os.ReadFile(path); err != nil || string(got) != "one" {
		t.Fatal("changed before approval")
	}
	if _, err := replace(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "two" {
		t.Fatal("replace failed")
	}
	conflict := request("three")
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := conflict(); err == nil {
		t.Fatal("overwrote subsequent edit")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
		t.Fatal("conflict lost content")
	}
	a, b := request("A"), request(strings.Repeat("二", 2000))
	done := make(chan error, 2)
	for _, run := range []func() (any, error){a, b} {
		go func() { _, err := run(); done <- err }()
	}
	x, y := <-done, <-done
	if (x == nil) == (y == nil) {
		t.Fatalf("two writes used same revision: %v %v", x, y)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatalf("left temporary files %v %v", files, err)
	}
}

package workdocument

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestPaths(t *testing.T) {
	for _, tt := range []struct {
		root, value, want string
		windows           bool
	}{
		{"/home/a", "file:///home/a/%E5%9B%BE%20a%23b.jpg", "图 a#b.jpg", false},
		{"/home/a", "file://localhost/home/a/doc.md", "doc.md", false},
		{"/home/a", "./docs/x.go", "docs/x.go", false},
		{"/home/a", "/home/a/inner/", "inner", false},
		{"C:/home/a", "file:///C:/home/a/x%20y.txt", "x y.txt", true},
		{"C:/home/a", "C:\\home\\a\\main.go", "main.go", true},
		{"C:/home/a", "D:/home/a/other.txt", "", true},
		{"C:/home/a", "C:x.txt", "", true},
		{"C:/home/a", "\\\\server\\share\\test.txt", "", true},
		{"/home/a", "file:///home/a/%2e%2e/info.md", "", false},
		{"/home/a", "file:///home/a/abc%0a.md", "", false},
		{"/home/a", "file:///home/a/passwords.json", "", false},
		{"/home/a", "file://evil/home/a/doc.md", "", false},
		{"/home/a", "file:///home/a/doc.md?q", "", false},
		{"/home/a", "/home/ab/file.txt", "", false},
		{"/home/a", "https://example.com/test.jpg", "", false},
		{"/home/a", "test.md:other.md", "", false},
		{"/home/a", "dir/.ssh/key.txt", "", false},
		{"/home/a", "dir/evil.app/Contents/file.txt", "", false},
		{"/home/a", "dir/obj\u202efake.txt", "", false},
	} {
		got, err := relative(tt.root, tt.value, tt.windows)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%q: got %q, %v", tt.value, got, err)
		}
	}
}

func TestCopyLimit(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "big.txt", make([]byte, maxCopy+1))
	if _, err := Copy(dir, "big.txt"); err == nil {
		t.Error("oversize copy")
	}
}

func TestReadRejectsLinksAndExecutables(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"x.sh", "x.cmd", "x.exe", "x.lnk", "x.url", "x.shortcut", ".env", ".hidden.txt", "auth.json", "key.pem", "token.json", "app.ps1", "file.svg", "x.app"} {
		write(t, dir, name, nil)
		if _, err := Copy(dir, name); err == nil {
			t.Error(name)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	target := write(t, outside, "file.txt", []byte("outside"))
	if err := os.Link(target, filepath.Join(dir, "hard.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "soft.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(write(t, dir, "exec.txt", nil), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hard.txt", "soft.txt", "link/file.txt", "exec.txt"} {
		if _, err := Copy(dir, name); err == nil {
			t.Error(name)
		}
	}
}

func TestLocalDirectoryAndSource(t *testing.T) {
	dir := t.TempDir()
	docs := filepath.Join(dir, "docs")
	if err := os.Mkdir(docs, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, docs, "main.go", []byte("package main"))
	write(t, docs, "main.ts", []byte("const x = 1"))
	for _, name := range []string{"docs", "docs/main.go", "docs/main.ts"} {
		opened := ""
		err := openLocal(t.Context(), dir, name, func(context.Context, string) error { return nil }, func(s string) error { opened = s; return nil })
		if name == "docs/main.ts" && runtime.GOOS == "windows" {
			if err == nil || opened != "" {
				t.Fatal("unsafe script association")
			}
			continue
		}
		if err != nil || opened != filepath.Join(dir, name) {
			t.Fatal(name, err, opened)
		}
	}
	if _, err := Copy(dir, "docs"); err == nil {
		t.Fatal("copied directory")
	}
}

func TestLocalConfirmationAndSwap(t *testing.T) {
	dir := t.TempDir()
	name := "doc name.txt"
	abs := write(t, dir, name, []byte("hello"))
	f, info, err := OpenChecked(dir, abs)
	if err != nil || info.Size() != 5 {
		t.Fatal(info, err)
	}
	f.Close()
	approve := func(ctx context.Context, message string) error {
		if !strings.Contains(message, abs) || !strings.Contains(message, "本机") {
			t.Fatal(message)
		}
		return nil
	}
	opened := ""
	launch := func(s string) error { opened = s; return nil }
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	if runtime.GOOS == "windows" {
		uri.Path = "/" + uri.Path
	}
	if err := openLocal(t.Context(), dir, uri.String(), approve, launch); err != nil || opened != abs {
		t.Fatal(err, opened)
	}
	opened = ""
	deny := func(context.Context, string) error { return context.Canceled }
	if err := openLocal(t.Context(), dir, name, deny, launch); err == nil || opened != "" {
		t.Fatal("ignored rejection")
	}
	if runtime.GOOS == "windows" {
		return
	}
	swap := func(context.Context, string) error {
		return os.Rename(write(t, dir, "new.txt", []byte("replacement")), abs)
	}
	if err := openLocal(t.Context(), dir, name, swap, launch); err == nil || opened != "" {
		t.Fatal("file changed during confirmation")
	}
}

func TestRemoteOnlyOpensApprovedCopy(t *testing.T) {
	dir := t.TempDir()
	local := write(t, dir, "same.md", []byte("local"))
	if runtime.GOOS == "windows" {
		dir = "/work"
	}
	lifetime, cancel := context.WithCancel(t.Context())
	defer cancel()
	approved := false
	approve := func(_ context.Context, msg string) error {
		if !strings.Contains(msg, "SSH · test") || !strings.Contains(msg, dir+"/same.md") {
			t.Fatal(msg)
		}
		approved = true
		return nil
	}
	fetch := func(rel string) ([]byte, error) {
		if !approved || rel != "same.md" {
			t.Fatalf("called before approval or invalid path %q", rel)
		}
		return []byte("remote"), nil
	}
	var temp string
	open := func(file string) error { temp = file; return nil }
	deny := func(context.Context, string) error { return context.Canceled }
	if err := openRemote(t.Context(), lifetime, "SSH · test", dir, "same.md", fetch, deny, open); err == nil || temp != "" {
		t.Fatal("ignored rejection")
	}
	if err := openRemote(t.Context(), lifetime, "SSH · test", dir, "same.md", fetch, approve, open); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(temp)
	if temp == local || filepath.Base(temp) != "same.md" || err != nil || string(data) != "remote" {
		t.Fatalf("%q %q %v", temp, data, err)
	}
	cancel()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Dir(temp)); errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := os.Stat(filepath.Dir(temp)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("copy not cleaned up")
	}
	data, err = os.ReadFile(local)
	if err != nil || string(data) != "local" {
		t.Fatalf("local changed %q %v", data, err)
	}
}

func TestRemoteRejectsUnsafeResponse(t *testing.T) {
	approve := func(context.Context, string) error { return nil }
	open := func(string) error { t.Fatal("unsafe response launched"); return nil }
	for _, data := range [][]byte{[]byte("#! /bin/sh"), []byte("MZ\x00"), make([]byte, maxCopy+1)} {
		fetch := func(string) ([]byte, error) { return data, nil }
		if err := openRemote(t.Context(), t.Context(), "SSH · test", "/remote", "x.txt", fetch, approve, open); err == nil {
			t.Error("unsafe data")
		}
	}
}

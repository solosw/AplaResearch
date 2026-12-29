package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCopyTree(t *testing.T) {
	root := workspace(t)
	for _, dir := range []string{"src", "src/空目录", "dst"} {
		if err := root.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	data := bytes.Repeat([]byte{0, 255, 42}, maxText)
	if err := root.WriteFile("src/data", data, 0755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []params{{Path: "src", To: "dst/副本"}, {Path: "src/data", To: "data"}} {
		if _, err := execute(root, "files.copy", p); err != nil {
			t.Fatal(err)
		}
		if _, err := execute(root, "files.copy", p); err == nil || !strings.Contains(err.Error(), "已存在") {
			t.Fatal("destination overwritten", err)
		}
	}
	if info, err := root.Stat("dst/副本/空目录"); err != nil || !info.IsDir() {
		t.Fatal(info, err)
	}
	original, err := root.Stat("src/data")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"data", "dst/副本/data"} {
		info, err := root.Stat(name)
		if err != nil || os.SameFile(original, info) || info.Mode().Perm() != original.Mode().Perm() {
			t.Fatal(name, info, err)
		}
		if copied, err := root.ReadFile(name); err != nil || !bytes.Equal(copied, data) {
			t.Fatal(name, err)
		}
	}
	if _, err := execute(root, "files.rename", params{Path: "src/data", To: "dst/moved"}); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Lstat("src/data"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := execute(root, "files.delete", params{Path: "dst"}); err == nil {
		t.Fatal("removed non-empty directory")
	}
}

func TestPaste(t *testing.T) {
	root := workspace(t)
	if err := root.Mkdir("src.dir", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", "src.dir/demo.go", "src.dir/demo copy.go"} {
		if err := root.WriteFile(name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	paste := func(from, destination string, cut bool, want string) {
		t.Helper()
		result, err := execute(root, "files.paste", params{Path: from, Destination: &destination, Cut: &cut})
		if want == "" {
			if err == nil {
				t.Fatalf("unexpected paste %s into %s: %v", from, destination, result)
			}
			return
		}
		if err != nil || result.(map[string]string)["path"] != want {
			t.Fatalf("paste %s into %s: %v %v", from, destination, result, err)
		}
		if _, err := root.Stat(want); err != nil {
			t.Fatal(err)
		}
	}
	paste(".env", "", false, ".env copy")
	paste("src.dir/demo.go", "src.dir", false, "src.dir/demo copy 2.go")
	paste("src.dir", "", false, "src.dir copy")
	paste("src.dir", "src.dir", false, "")
	paste(".env", "src.dir/..", false, "")
	paste(".env", "src.dir", false, "src.dir/.env")
	paste(".env", "src.dir", true, "")
	paste(".env", "src.dir", false, "")
	paste(".env", "", true, "")
	paste("src.dir/demo.go", "", true, "demo.go")
	if _, err := root.Lstat("src.dir/demo.go"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cut kept source", err)
	}
	for _, name := range []string{".env", "src.dir/demo copy.go"} {
		if data, err := root.ReadFile(name); err != nil || string(data) != name {
			t.Fatalf("%s unexpectedly changed: %q %v", name, data, err)
		}
	}
}

func TestCopyRejected(t *testing.T) {
	root := workspace(t)
	if err := root.MkdirAll("src/sub", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("src/file", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"src", "src/copy", "src/sub/deeper", "../outside", "sub//bad", "src/file", "NUL", "missing/child", ""} {
		for _, method := range []string{"files.copy", "files.rename"} {
			if _, err := execute(root, method, params{Path: "src", To: dest}); err == nil {
				t.Fatalf("%s accepted %q", method, dest)
			}
		}
	}
	if got, err := root.ReadFile("src/file"); err != nil || string(got) != "original" {
		t.Fatal(string(got), err)
	}
	for _, kind := range []string{"symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			link := filepath.Join(root.Name(), "src", kind)
			create := os.Symlink
			if kind == "hardlink" {
				create = os.Link
			}
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := create(outside, link); err != nil {
				t.Skip(err)
			}
			defer os.Remove(link)
			for _, source := range []string{"src/" + kind, "src"} {
				if _, err := execute(root, "files.copy", params{Path: source, To: "leak"}); err == nil {
					t.Fatalf("copied link in %s", source)
				}
			}
			if _, err := execute(root, "files.rename", params{Path: "src/" + kind, To: "leak"}); err == nil {
				t.Fatal("moved link")
			}
			if entries, err := os.ReadDir(root.Name()); err != nil || len(entries) != 1 || entries[0].Name() != "src" {
				t.Fatalf("partial copy or leftover staging directory: %v %v", entries, err)
			}
		})
	}
}

func TestCopyBudget(t *testing.T) {
	root := workspace(t)
	if err := root.WriteFile("src", []byte("123"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat("src")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []copyBudget{
		{bytes: 2, entries: 1, deadline: time.Now().Add(time.Second)},
		{bytes: 3, entries: 0, deadline: time.Now().Add(time.Second)},
		{bytes: 3, entries: 1, deadline: time.Now().Add(-time.Second)},
	} {
		if err := b.copy(root, "src", info, root, "dst", 0); err == nil {
			t.Fatal("exceeded copy budget")
		}
	}
	if _, err := root.Stat("dst"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := root.MkdirAll("deep"+strings.Repeat("/d", maxCopyDepth+1), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(root, "files.copy", params{Path: "deep", To: "copy"}); err == nil || !strings.Contains(err.Error(), "32") {
		t.Fatal(err)
	}
	if _, err := root.Stat("copy"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestConcurrentCopy(t *testing.T) {
	root := workspace(t)
	if err := root.WriteFile("data", []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 8)
	for range cap(results) {
		go func() {
			<-start
			_, err := execute(root, "files.copy", params{Path: "data", To: "copy"})
			results <- err
		}()
	}
	close(start)
	var saved int
	for range cap(results) {
		if err := <-results; err == nil {
			saved++
		} else if !strings.Contains(err.Error(), "已存在") {
			t.Error(err)
		}
	}
	if entries, err := os.ReadDir(root.Name()); err != nil || len(entries) != 2 || saved != 1 {
		t.Fatalf("saved %d, %v %v", saved, entries, err)
	}
}

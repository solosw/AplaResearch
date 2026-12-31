package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func workspace(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestListingAndMutations(t *testing.T) {
	root := workspace(t)
	for _, name := range []string{"xyz", "abc"} {
		if err := root.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"b", "a", "xyz/child"} {
		if err := root.WriteFile(name, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := execute(root, "files.list", params{})
	if err != nil {
		t.Fatal(err)
	}
	if entries := got.(map[string]any)["entries"].([]entry); !slices.Equal(entries, []entry{{"abc", true}, {"xyz", true}, {"a", false}, {"b", false}}) {
		t.Fatal(entries)
	}
	isDir := false
	for method, p := range map[string]params{
		"files.create": {Path: "a", Dir: &isDir},
		"files.rename": {Path: "a", To: "b"},
		"files.delete": {Path: "xyz"},
		"files.read":   {Path: "abc"},
		"files.list":   {Path: "a"},
	} {
		if _, err := execute(root, method, p); err == nil {
			t.Errorf("accepted %s %+v", method, p)
		}
	}
	if _, err := execute(root, "files.rename", params{Path: "xyz", To: "abc"}); err == nil {
		t.Error("replaced existing directory")
	}
	if _, err := execute(root, "files.rename", params{Path: "xyz", To: "abc/new"}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"a": "a", "b": "b", "abc/new/child": "xyz/child"} {
		if got, err := root.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%q: %q, %v", path, got, err)
		}
	}
}

func TestIdentify(t *testing.T) {
	root := workspace(t)
	if err := root.Mkdir("目录", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("目录/test.png", []byte{0, 1}, 0600); err != nil {
		t.Fatal(err)
	}
	absolute := filepath.Join(root.Name(), "目录", "test.png")
	got, err := execute(root, "files.identify", params{Paths: []string{absolute, "目录"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []identifiedEntry{
		{Path: "目录/test.png", Name: "test.png", Kind: "file", Size: 2, MIME: "image/png"},
		{Path: "目录", Name: "目录", Kind: "directory", MIME: "inode/directory"},
	}
	if items := got.(map[string]any)["items"].([]identifiedEntry); !slices.Equal(items, want) {
		t.Fatal(items)
	}
	many := slices.Repeat([]string{"目录/test.png"}, 64)
	if _, err := execute(root, "files.identify", params{Paths: many}); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][]string{nil, append(many, "目录"), {""}, {"."}, {root.Name()}, {"目录", "missing"}, {"../目录"}, {t.TempDir()}, {root.Name() + "/目录/../目录"}, {"目录//test.png"}} {
		if got, err := execute(root, "files.identify", params{Paths: paths}); got != nil || err == nil {
			t.Errorf("accepted invalid paths %v: %v, %v", paths, got, err)
		}
	}
}

func TestUnsafePaths(t *testing.T) {
	root := workspace(t)
	for _, name := range []string{"", ".", "..", "../x", "/x", "a/../b", "a//b", "a/", "x\\y", "C:/x", "x:stream", "a/./b", "a\x00", "a\n", "a\x7f", "a\u202e", "...", "bad.", "bad ", "Nul.txt", "cOm1", "lpt².bin", "CON .dat", "conout$", "LONGNA~1.TXT", "a\u2028b"} {
		dir, _, err := parentDir(root, name, nil)
		if err == nil {
			dir.Close()
			t.Errorf("accepted %q", name)
		}
	}
	if err := root.Mkdir("real", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("real/plain", []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	target := filepath.Join(outside, "plain")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"link": "real", "external": outside, "alias": "real/plain", "file": target} {
		if err := os.Symlink(to, filepath.Join(root.Name(), name)); err != nil {
			t.Skip(err)
		}
	}
	isDir := false
	for _, name := range []string{"link", "link/plain", "external", "external/plain", "alias", "file"} {
		for _, method := range []string{"files.list", "files.identify", "files.read", "files.write", "files.create", "files.delete", "files.copy", "files.rename"} {
			if _, err := execute(root, method, params{Path: name, Paths: []string{"real/plain", name}, Dir: &isDir, To: "moved"}); err == nil {
				t.Errorf("accepted %s %s", method, name)
			}
		}
	}
	for _, name := range []string{"external/new", "link/new", "../new"} {
		if _, err := execute(root, "files.create", params{Path: name, Dir: &isDir}); err == nil {
			t.Errorf("created %q", name)
		}
		for _, method := range []string{"files.copy", "files.rename"} {
			if _, err := execute(root, method, params{Path: "real/plain", To: name}); err == nil {
				t.Errorf("%s to %q", method, name)
			}
		}
	}
	if got, err := search(root, "side"); err != nil || len(got.Matches) != 1 || got.Matches[0].Path != "real/plain" {
		t.Fatal(got, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "outside" {
		t.Fatal(string(data), err)
	}
}

func TestSave(t *testing.T) {
	root := workspace(t)
	original := bom + "中文\r\nline\r\n"
	if err := root.WriteFile("f", []byte(original), 0750); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat("f")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := readText(root, "f", info)
	if err != nil || doc.Text != original[len(bom):] || doc.Revision != digest([]byte(original)) {
		t.Fatal(doc, err)
	}
	edit := "改动\r\n\r\n"
	p := params{Path: "f", Text: &edit, Revision: doc.Revision}
	revision, err := execute(root, "files.write", p)
	if err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile("f")
	if err != nil || string(data) != bom+edit || revision.(map[string]string)["revision"] != digest(data) {
		t.Fatal(string(data), revision, err)
	}
	after, err := root.Stat("f")
	if err != nil || os.SameFile(info, after) || after.Mode().Perm() != info.Mode().Perm() {
		t.Fatal(after, err)
	}
	if _, err := execute(root, "files.write", p); !errors.Is(err, errConflict) {
		t.Fatalf("stale save: %v", err)
	}
	p.Revision = digest(data)
	for _, bad := range []string{"abc\x00def", "\xff", strings.Repeat("x", maxText+1), strings.Repeat("\n", maxText)} {
		p.Text = &bad
		if _, err := execute(root, "files.write", p); err == nil {
			t.Error("accepted invalid edit")
		}
	}
	if got, err := root.ReadFile("f"); err != nil || string(got) != bom+edit {
		t.Fatal(string(got), err)
	}
	p.Text = nil
	if _, err := execute(root, "files.write", p); err == nil {
		t.Error("missing text cleared file")
	}
}

func TestConcurrentSave(t *testing.T) {
	root := workspace(t)
	if err := root.WriteFile("f", nil, 0600); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 8)
	for i := range cap(done) {
		go func() {
			<-start
			text := strings.Repeat(string(rune('a'+i)), 8192)
			_, err := execute(root, "files.write", params{Path: "f", Revision: digest(nil), Text: &text})
			done <- err
		}()
	}
	close(start)
	saved := 0
	for range cap(done) {
		if err := <-done; err == nil {
			saved++
		} else if !errors.Is(err, errConflict) {
			t.Error(err)
		}
	}
	names, err := os.ReadDir(root.Name())
	if err != nil || len(names) != 1 || saved != 1 {
		t.Fatalf("saved %d, directory %v, %v", saved, names, err)
	}
}

func TestReadLimitsAndSearch(t *testing.T) {
	root := workspace(t)
	for _, name := range []string{"src", "src/.git", "node_modules"} {
		if err := root.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		"src/f":          bom + "一a.b a.b\r\naxb\r\n" + strings.Repeat("文", 100) + "a.b\r\n",
		"node_modules/a": "a.b", "src/.git/a": "a.b", "binary": "a.b\x00", "invalid": "a.b\xff",
		"large": "a.b" + strings.Repeat("x", maxText-2), "exact": strings.Repeat("x", maxText),
	} {
		if err := root.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"large", "invalid", "binary"} {
		if _, err := execute(root, "files.read", params{Path: name}); err == nil {
			t.Error(name)
		}
		if result, err := execute(root, "files.read", params{Path: name, ExternalFallback: true}); err != nil || !result.(map[string]bool)["external"] {
			t.Fatalf("missing fallback for %q: %v %v", name, result, err)
		}
	}
	for _, name := range []string{"src", "missing", "../unsafe"} {
		if _, err := execute(root, "files.read", params{Path: name, ExternalFallback: true}); err == nil {
			t.Fatalf("unsafe fallback for %q", name)
		}
	}
	if doc, err := execute(root, "files.read", params{Path: "exact"}); err != nil || len(doc.(document).Text) != maxText {
		t.Fatal(err)
	}
	result, err := search(root, "a.b")
	if err != nil || result.Truncated || len(result.Matches) != 3 {
		t.Fatal(result, err)
	}
	want := []match{{"src/f", 1, 2, "一a.b a.b"}, {"src/f", 1, 6, "一a.b a.b"}, {"src/f", 3, 101, strings.Repeat("文", 40) + "a.b"}}
	if !slices.Equal(result.Matches, want) || !utf8.ValidString(result.Matches[2].Text) {
		t.Fatal(result)
	}
	if result, err := search(root, "x"); err != nil || !result.Truncated || len(result.Matches) != maxMatches {
		t.Fatal(len(result.Matches), err)
	}
	if _, err := search(root, ""); err == nil {
		t.Error("accepted empty query")
	}
	s := searcher{deadline: time.Now().Add(-time.Second)}
	if err := s.walk(root, "", 0); err != nil || !s.Truncated {
		t.Fatal(err)
	}
}

func TestHardLink(t *testing.T) {
	root := workspace(t)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(root.Name(), "alias")); err != nil {
		t.Skip(err)
	}
	if _, err := execute(root, "files.read", params{Path: "alias", ExternalFallback: true}); err == nil {
		t.Error("offered external open for a hard link")
	}
	if _, err := execute(root, "files.read", params{Path: "alias"}); err == nil {
		t.Error("read external hard link on", runtime.GOOS)
	}
}

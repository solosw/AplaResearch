package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func gitFixture(t *testing.T) (*os.Root, func(...string)) {
	t.Helper()
	exe := gitExecutable()
	if exe == "" {
		t.Skip("Git not installed")
	}
	root := workspace(t)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), exe, args...)
		cmd.Dir = root.Name()
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_TERMINAL_PROMPT=0", "PATH=" + filepath.Dir(exe)}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	return root, run
}

func gitWrite(t *testing.T, root *os.Root, path, text string) {
	t.Helper()
	if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func gitPreview(t *testing.T, root *os.Root, path string) gitPatch {
	t.Helper()
	result, err := gitChanges(root, path)
	if err != nil {
		t.Fatalf("gitChanges(%q): %v", path, err)
	}
	p := result.(gitPatch)
	if p.Path != path {
		t.Fatal(p.Path)
	}
	return p
}

func TestGitWorkspace(t *testing.T) {
	r, git := gitFixture(t)
	gitWrite(t, r, ".gitignore", "cache/\n*.log\n")
	for _, path := range []string{"src/a b.go", "old.txt", "gone/remove me", "unchanged", "--version", "outside"} {
		gitWrite(t, r, path, path+"\n")
	}
	git("add", ".")
	git("commit", "-qm", "base")
	gitWrite(t, r, "src/a b.go", "staged\n")
	git("add", "src/a b.go")
	gitWrite(t, r, "src/a b.go", "on disk\n")
	gitWrite(t, r, "src/新建.txt", "first\nsecond")
	gitWrite(t, r, "cache/a/b", "ignored")
	gitWrite(t, r, "test.log", "ignored")
	gitWrite(t, r, "added", "index\n")
	git("add", "added")
	gitWrite(t, r, "--version", "option\n")
	gitWrite(t, r, "outside", "not in src\n")
	git("mv", "old.txt", "new name.txt")
	git("rm", "-q", "gone/remove me")
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	before, err := r.Stat(".git/index")
	if err != nil {
		t.Fatal(err)
	}
	got := gitDecorations(r, "", []string{"src", "added", "new name.txt", "cache", "test.log", "unchanged", "gone", ".git"})
	want := map[string]decoration{"src": {"modified", ""}, "added": {"added", "A"}, "new name.txt": {"modified", "R"}, "cache": {"ignored", "!"}, "test.log": {"ignored", "!"}, "gone": {"deleted", ""}}
	if len(got) != len(want) {
		t.Fatalf("marks: %#v", got)
	}
	for path, d := range want {
		if got[path] != d {
			t.Errorf("%s got %+v want %+v", path, got[path], d)
		}
	}
	if gitDecorations(r, "cache/a", []string{"b"})["b"].Tone != "ignored" {
		t.Error("ignored directory")
	}
	if sub := gitDecorations(r, "src", []string{"a b.go", "新建.txt"}); sub["a b.go"].Badge != "M" || sub["新建.txt"].Badge != "A" {
		t.Fatal(sub)
	}
	all, err := gitChanges(r, "")
	if err != nil {
		t.Fatal(err)
	}
	list := all.(*gitStatus)
	if len(list.Files) != 7 || list.Truncated {
		t.Fatalf("%+v", list.Files)
	}
	for path, parts := range map[string][]string{
		"src/a b.go": {"已暂存", "+staged", "未暂存", "-staged", "+on disk"}, "src/新建.txt": {"+first", "+second"}, "added": {"+index"},
		"new name.txt": {"rename from old.txt", "rename to new name.txt"}, "gone/remove me": {"-gone/remove me"}, "--version": {"+option"},
	} {
		p := gitPreview(t, r, path)
		for _, part := range parts {
			if !strings.Contains(p.Diff, part) {
				t.Errorf("%s missing %q: %s", path, part, p.Diff)
			}
		}
	}
	for _, invalid := range []string{"unchanged", "test.log", "cache/a/b", "../outside", "src/../outside", "./added", ".git/config", "/added", "src", "--help", ":(glob)**", "old.txt"} {
		if _, err := gitChanges(r, invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	sub, err := os.OpenRoot(filepath.Join(r.Name(), "src"))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	inner, err := gitChanges(sub, "")
	if err != nil || len(inner.(*gitStatus).Files) != 2 {
		t.Fatal(inner, err)
	}
	if p := gitPreview(t, sub, "a b.go"); strings.Contains(p.Diff, "not in src") || !strings.Contains(p.Diff, "+on disk") {
		t.Fatal(p)
	}
	after, err := r.Stat(".git/index")
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("index modified", err)
	}
}

func TestGitUnbornCacheAndBounds(t *testing.T) {
	r, git := gitFixture(t)
	gitWrite(t, r, "x", "hello\n")
	git("add", "x")
	if p := gitPreview(t, r, "x"); !strings.Contains(p.Diff, "+hello") {
		t.Fatal(p)
	}
	if gitDecorations(r, "", []string{"x"})["x"].Badge != "A" {
		t.Fatal("missing staged file")
	}
	gitWrite(t, r, "new", "new")
	if len(gitDecorations(r, "", []string{"new"})) != 0 {
		t.Fatal("no cache")
	}
	invalidateGit()
	if gitDecorations(r, "", []string{"new"})["new"].Badge != "A" {
		t.Fatal("stale after invalidation")
	}
	other := workspace(t)
	if len(gitDecorations(other, "", []string{"new"})) != 0 {
		t.Fatal("cross-workspace status")
	}
	if _, err := gitChanges(other, ""); err == nil {
		t.Fatal("non-repository")
	}
	gitWrite(t, r, "binary", "x\x00y")
	if !gitPreview(t, r, "binary").Binary {
		t.Fatal("untracked binary")
	}
	git("add", "binary")
	if !gitPreview(t, r, "binary").Binary {
		t.Fatal("tracked binary")
	}
	gitWrite(t, r, ".gitattributes", "binary diff\n")
	if p := gitPreview(t, r, "binary"); !p.Binary || strings.ContainsRune(p.Diff, 0) {
		t.Fatal("raw binary output", p)
	}
	gitWrite(t, r, "large", strings.Repeat("一二三\n", gitDiffLimit/3))
	for _, staged := range []bool{false, true} {
		if staged {
			git("add", "large")
		}
		p := gitPreview(t, r, "large")
		raw, err := json.Marshal(p)
		if err != nil || !p.Truncated || p.Binary || len(raw) >= maxMessage {
			t.Fatalf("large: %v %v %d %v", p.Truncated, p.Binary, len(raw), err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := readGitStatus(ctx, r); err == nil {
		t.Fatal("cancelled Git command ran")
	}
}

func TestGitSafety(t *testing.T) {
	r, git := gitFixture(t)
	gitWrite(t, r, ".gitattributes", "item diff=probe filter=probe\n")
	gitWrite(t, r, "item", "before\n")
	git("add", ".")
	git("commit", "-qm", "base")
	gitWrite(t, r, "item", "after\n")
	gitWrite(t, r, "probe.sh", "#!/bin/sh\necho ran > MARKER\n")
	git("config", "diff.external", "sh probe.sh")
	git("config", "diff.probe.textconv", "sh probe.sh")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(r.Name(), "probe.sh"), 0700); err != nil {
			t.Fatal(err)
		}
		git("config", "core.fsmonitor", "./probe.sh")
		if err := r.Symlink("item", "link"); err != nil {
			t.Fatal(err)
		}
		if _, err := gitChanges(r, "link"); err == nil {
			t.Fatal("followed link")
		}
	}
	if p := gitPreview(t, r, "item"); !strings.Contains(p.Diff, "+after") {
		t.Fatal(p)
	}
	git("config", "filter.probe.clean", "sh probe.sh")
	if _, err := gitChanges(r, "item"); err == nil {
		t.Fatal("did not reject local filter")
	}
	if _, err := r.Stat("MARKER"); !os.IsNotExist(err) {
		t.Fatal("executed repository command")
	}
}

func TestGitWorkspaceBoundary(t *testing.T) {
	r, git := gitFixture(t)
	gitWrite(t, r, "secret", "other workspace\n")
	other := workspace(t)
	gitWrite(t, other, ".git", "gitdir: "+filepath.Join(r.Name(), ".git")+"\n")
	if _, err := gitChanges(other, ""); err == nil {
		t.Fatal("followed external gitdir")
	}
	gitWrite(t, r, "item", "before\n")
	git("add", "item")
	git("commit", "-qm", "base")
	gitWrite(t, other, "item", "outside\n")
	gitWrite(t, r, "item", "inside\n")
	git("config", "core.worktree", other.Name())
	if p := gitPreview(t, r, "item"); !strings.Contains(p.Diff, "+inside") || strings.Contains(p.Diff, "outside") {
		t.Fatal(p)
	}
	if runtime.GOOS != "windows" {
		if err := os.Link(filepath.Join(other.Name(), "item"), filepath.Join(r.Name(), "hardlink")); err != nil {
			t.Fatal(err)
		}
		if _, err := gitChanges(r, "hardlink"); err == nil {
			t.Fatal("read hard link")
		}
	}
}

func TestGitRecreatedPath(t *testing.T) {
	r, git := gitFixture(t)
	gitWrite(t, r, "item", "before\n")
	git("add", ".")
	git("commit", "-qm", "base")
	git("rm", "-q", "item")
	gitWrite(t, r, "item", "after\n")
	all, err := gitChanges(r, "")
	if err != nil || len(all.(*gitStatus).Files) != 1 {
		t.Fatal(all, err)
	}
	p := gitPreview(t, r, "item")
	if !strings.Contains(p.Diff, "-before") || !strings.Contains(p.Diff, "+after") {
		t.Fatal(p)
	}
	if gitDecorations(r, "", []string{"item"})["item"].Badge != "M" {
		t.Fatal("missing replacement mark")
	}
	git("restore", "--staged", "--worktree", "item")
	if _, err := gitChanges(r, "item"); err == nil {
		t.Fatal("used stale cache for diff")
	}
}

func TestGitStatusFormat(t *testing.T) {
	s := parseGitStatus([]byte("?? dir/new\x00UU dir/conflict\x00 M dir/note\x00R  to\x00from\x00!! cache/\x00R  broken\x00"), "", false)
	if !s.Truncated || len(s.Files) != 4 || s.Files[3].OldPath != "from" || s.marks["dir"].Tone != "conflict" || s.marks["dir/conflict"].Badge != "U" {
		t.Fatal(s)
	}
	var raw strings.Builder
	for i := 0; i < 6000; i++ {
		fmt.Fprintf(&raw, "?? %d\x00", i)
	}
	s = parseGitStatus([]byte(raw.String()), "", false)
	if !s.Truncated || len(s.Files) != 4096 {
		t.Fatal(len(s.Files))
	}
}

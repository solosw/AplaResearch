package backend

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	r, err := RunGit(t.Context(), "", append([]string{"-C", dir}, args...)...)
	if err != nil || !r.Ok() {
		t.Fatalf("git %v: %v %s", args, err, r.Stderr)
	}
	return r.Stdout
}
func TestWorkspaceBoundary(t *testing.T) {
	dir := setupStageRepo(t)
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := RepositoryPath(dir, canonical); e != nil {
		t.Fatal(e)
	}
	external := t.TempDir()
	other, err := filepath.EvalSymlinks(external)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := RepositoryPath(external, other); e == nil {
		t.Fatal("opened non-repository")
	}
	if e := os.Symlink(external, filepath.Join(dir, "link")); e == nil {
		if e = checkFile(dir, "link/file"); e == nil {
			t.Fatal("followed link")
		}
		if e = os.Symlink(filepath.Join(dir, ".git"), filepath.Join(external, ".git")); e == nil {
			if _, e = RepositoryPath(external, other); e == nil {
				t.Fatal("followed linked metadata")
			}
		}
	}
	for _, name := range []string{".", ".Git/config", "../outside", "a/../../b", "/etc/hosts", "a/.git/index"} {
		r := Request{Command: "git_execute_action", Path: dir}
		r.Action.Kind = "stage"
		r.Action.Target = name
		if _, err := Call(t.Context(), dir, r); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if _, err := Call(t.Context(), dir, Request{Path: external, Command: "git_snapshot"}); err == nil {
		t.Fatal("path mismatch")
	}
	mustGit(t, dir, "config", "filter.custom.clean", "false")
	if _, err := Call(t.Context(), dir, Request{Path: dir, Command: "git_open_repo"}); err == nil {
		t.Fatal("accepted local filter")
	}
}
func TestUntrackedPreviewKeepsIndex(t *testing.T) {
	dir := setupStageRepo(t)
	idx := filepath.Join(dir, ".git", "index")
	before, e := os.ReadFile(idx)
	if e != nil {
		t.Fatal(e)
	}
	req := Request{Path: dir, Command: "git_get_diff"}
	req.Request.Path = "b.txt"
	got, e := Call(t.Context(), dir, req)
	if e != nil {
		t.Fatal(e)
	}
	data, _ := json.Marshal(got)
	if !bytes.Contains(data, []byte("new")) {
		t.Fatalf("missing diff: %s", data)
	}
	after, e := os.ReadFile(idx)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("preview changed the index")
	}
}
func TestStageHunkAndUnstageRename(t *testing.T) {
	dir := setupStageRepo(t)
	patch := mustGit(t, dir, "diff", "--", "a.txt")
	for _, kind := range []string{"stage-patch", "unstage-patch"} {
		env := ExecuteAction(t.Context(), dir, kind, "a.txt", map[string]any{"patch": patch})
		if !env.OK {
			t.Fatalf("%s: %s", kind, env.Message)
		}
		if (mustGit(t, dir, "diff", "--cached", "--name-only") != "") != (kind == "stage-patch") {
			t.Fatalf("wrong index after %s", kind)
		}
	}
	mustGit(t, dir, "restore", "--", "a.txt")
	mustGit(t, dir, "mv", "a.txt", "renamed file.txt")
	env := ExecuteAction(t.Context(), dir, "unstage", "renamed file.txt", nil)
	if !env.OK || mustGit(t, dir, "diff", "--cached", "--name-only") != "" {
		t.Fatalf("unstage rename: %+v", env)
	}
}
func TestNestedRemoteBranch(t *testing.T) {
	dir := setupStageRepo(t)
	remote := t.TempDir()
	mustGit(t, remote, "init", "--bare", "-q")
	mustGit(t, dir, "remote", "add", "origin", remote)
	mustGit(t, dir, "push", "origin", "HEAD:refs/heads/topic/one", "HEAD:refs/heads/origin/topic/one")
	for _, kind := range []string{"checkout", "delete-remote-branch"} {
		req := Request{Path: dir, Command: "git_execute_action"}
		req.Action.Kind = kind
		req.Action.Target = "topic/one"
		req.Action.Meta = map[string]any{"remote": "origin"}
		value, err := Call(t.Context(), dir, req)
		if err != nil || !value.(ActionEnvelope).OK {
			t.Fatalf("%s failed: %+v %v", kind, value, err)
		}
	}
	if name := strings.TrimSpace(mustGit(t, dir, "branch", "--show-current")); name != "topic/one" {
		t.Fatal(name)
	}
	if refs := strings.TrimSpace(mustGit(t, remote, "for-each-ref", "--format=%(refname)", "refs/heads")); refs != "refs/heads/origin/topic/one" {
		t.Fatalf("remaining remote branches: %s", refs)
	}
}
func TestRejectMultilineRebaseSubject(t *testing.T) {
	_, e := parseRebaseEntries(map[string]any{"entries": []any{map[string]any{"action": "pick", "sha": "abc1234", "subject": "one\ntwo"}}})
	if e == nil {
		t.Fatal("multiline subject accepted")
	}
}

func TestStagedBlame(t *testing.T) {
	dir := setupStageRepo(t)
	req := Request{Path: dir, Command: "git_get_blame"}
	req.Request.Path = "a.txt"
	req.Request.Source = "index"
	result, e := Call(t.Context(), dir, req)
	if e != nil {
		t.Fatal(e)
	}
	lines := result.(*BlameResult).Lines
	if len(lines) != 1 || lines[0].Content != "a" {
		t.Fatalf("got %+v", lines)
	}
}

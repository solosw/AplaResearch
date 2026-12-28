package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChangesRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	root, other := t.TempDir(), t.TempDir()
	put := func(name, text string) {
		t.Helper()
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("app/a.txt", "first\nsecond\nthird\n")
	put("app/b.txt", "remove")
	put("app/stable.txt", "unchanged")
	put("image.bin", "a\x00b")
	put("too-big", "old")
	put("previously-large", strings.Repeat("Z", changeMaxFile+1))
	put(".env.local", "first")
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Example"}, Text: "test"})
	if err != nil {
		t.Fatal(err)
	}
	id := log.id
	get := func(rev int, name string) map[string]any {
		t.Helper()
		result, err := readChanges(root, params{Thread: id, Revision: rev, Value: name})
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]any)
	}
	snap, err := beginChanges(root, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if status := get(1, ""); status["pending"] != true || len(status["files"].([]changeFile)) != 0 {
		t.Fatal(status)
	}
	put("app/a.txt", "first\n第四行\nthird\n+\n")
	put("app/new file.txt", "added\nlast")
	if err := os.Remove(filepath.Join(root, "app/b.txt")); err != nil {
		t.Fatal(err)
	}
	put("image.bin", "a\x00c")
	put("too-big", strings.Repeat("Z", changeMaxFile+1))
	put("previously-large", "now small")
	put(".env.local", "secret")
	put("node_modules/skip.js", "secret")
	put(".git/HEAD", "secret")
	put("key.pem", "secret")
	put("credential.json", "secret")
	put("token.txt", "secret")
	put("code.txt", "first\napi_key=NEVER_SAVE\n")
	if err = snap.finish(); err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	status := get(0, "")
	rawSummary, err := readChanges(root, params{Thread: id, Revision: 1, Action: "summary"})
	if err != nil {
		t.Fatal(err)
	}
	summary := rawSummary.(map[string]any)
	if summary["files"] != nil || summary["count"] != 5 || summary["added"] != 6 || summary["removed"] != 2 || summary["pending"] != false {
		t.Fatal(summary)
	}
	want := []changeFile{{"app/a.txt", "modified", 2, 1, false, "", false}, {"app/b.txt", "deleted", 0, 1, false, "", false}, {"app/new file.txt", "added", 2, 0, false, "", false}, {"code.txt", "added", 2, 0, false, "", false}, {"image.bin", "modified", 0, 0, true, "", false}}
	if runtime.GOOS != "windows" {
		for i := range 3 {
			want[i].CanUndo = true
		}
	}
	if status["revision"] != 1 || status["pending"] != false || status["skipped"].(int) < 8 || !slices.Equal(status["files"].([]changeFile), want) {
		t.Fatal(status)
	}
	for file, part := range map[string]string{"app/a.txt": "@@ -1,3 +1,4 @@\n first\n-second\n+第四行\n third\n++\n", "app/b.txt": "+++ /dev/null\n@@ -1,1 +0,0 @@\n-remove\n\\ No newline at end of file", "app/new file.txt": "--- /dev/null\n+++ b/app/new file.txt\n@@ -0,0 +1,2 @@\n+added\n+last\n\\ No newline at end of file"} {
		if got := get(1, file)["diff"].(string); !strings.Contains(got, part) {
			t.Errorf("%s: %q", file, got)
		}
	}
	if binary := get(1, "image.bin"); binary["binary"] != true || binary["diff"] != "" {
		t.Fatal(binary)
	}
	if diff := get(1, "code.txt")["diff"].(string); strings.Contains(diff, "NEVER_SAVE") {
		t.Fatal(diff)
	}
	snap, err = beginChanges(root, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	put("app/a.txt", "new version\n")
	if err = snap.finish(); err != nil {
		t.Fatal(err)
	}
	put("app/a.txt", "after both turns")
	if get(0, "")["revision"] != 2 || !strings.Contains(get(1, "app/a.txt")["diff"].(string), "+第四行") || !strings.Contains(get(2, "app/a.txt")["diff"].(string), "+new version") {
		t.Fatal("snapshots not independent")
	}
	if _, err = readChanges(other, params{Thread: id}); err == nil {
		t.Fatal("crossed workspace")
	}
	for _, p := range []params{{Thread: id, Value: "../app/a.txt"}, {Thread: id, Value: "/app/a.txt"}, {Thread: id, Value: ".env.local"}, {Thread: id, Value: "app\\a.txt"}, {Thread: id, Revision: 3}, {Thread: id, Revision: -1}, {Thread: "not-an-id"}, {Thread: newThreadID()}} {
		if _, err = readChanges(root, p); err == nil {
			t.Fatalf("invalid query accepted: %+v", p)
		}
	}
	if _, err = changeChat(root, params{ID: id, Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	if _, err = readChanges(root, params{Thread: id}); err == nil {
		t.Fatal("deleted chat retained changes")
	}
}

func TestChangesPaths(t *testing.T) {
	root := t.TempDir()
	id := newThreadID()
	t.Chdir(root)
	if _, err := beginChanges(root, id, 1); err == nil {
		t.Fatal("allowed storing history in project")
	}
	if _, err := os.Stat("history"); !os.IsNotExist(err) {
		t.Fatal("wrote into workspace")
	}
	t.Chdir(t.TempDir())
	for _, s := range []changeSnapshot{{workspace: ".", thread: id, revision: 1}, {workspace: root, thread: id, revision: 0}, {workspace: root, thread: "../", revision: 1}} {
		if _, err := beginChanges(s.workspace, s.thread, s.revision); err == nil {
			t.Fatal("invalid snapshot")
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "external"), []byte("DO_NOT_INCLUDE"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := beginChanges(filepath.Join(root, "link"), id, 1); err == nil {
		t.Fatal("root symlink followed")
	}
	s, err := beginChanges(root, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(outside, "external"), filepath.Join(root, "file")); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(filepath.Join(outside, "external"), filepath.Join(root, "hard")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(outside, "external"), []byte("external modification"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.finish(); err != nil {
		t.Fatal(err)
	}
	result, err := readChanges(root, params{Thread: id})
	if err != nil {
		t.Fatal(err)
	}
	m := result.(map[string]any)
	if len(m["files"].([]changeFile)) > 0 || m["skipped"] != 3 {
		t.Fatal(result)
	}
}

func TestChangesStorageSafety(t *testing.T) {
	root := t.TempDir()
	t.Chdir(t.TempDir())
	if err := os.Symlink(root, "history"); err != nil {
		t.Skip(err)
	}
	if _, err := beginChanges(root, newThreadID(), 1); err == nil {
		t.Fatal("followed linked data directory")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("wrote into project", err)
	}
	for _, value := range []string{"api_key=PRIVATE_VALUE", "password: PRIVATE_VALUE", "--token PRIVATE_VALUE", "authorization: PRIVATE_VALUE", "https://user:PRIVATE_VALUE@host"} {
		if strings.Contains(changeText(value), "PRIVATE_VALUE") {
			t.Fatal("credential retained in baseline")
		}
	}
	tree := changeTree{Ignored: map[string]bool{"skipped": true}}
	if tree.absent("skipped/file.txt") || !tree.absent("new/file.txt") {
		t.Fatal("missing entries classified incorrectly")
	}
	tree.Limited = true
	if tree.absent("new/file.txt") {
		t.Fatal("unknown file classified as deleted")
	}
}

func TestChangesDiffBounds(t *testing.T) {
	file := changeFile{Path: "abc"}
	budget := changeDiffBudget
	lines := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\nl\n"
	got := changeDiff(file, "old\n"+lines+"z\n", "new\n"+lines+"a\n", &budget, true)
	if got.added != 2 || got.removed != 2 || !strings.Contains(got.text, "@@ -11,4 +11,4 @@") || strings.Contains(got.text, " f\n") {
		t.Fatal(got)
	}
	got = changeDiff(file, "", strings.Repeat("<好", changeMaxFile/4), &budget, true)
	raw, _ := json.Marshal(got.text)
	if !got.truncated || !utf8.ValidString(got.text) || len(raw) > 1<<20 {
		t.Fatal("diff too large")
	}
	budget = 1
	got = changeDiff(file, "old\n"+lines+"z\n", "new\n"+lines+"a\n", &budget, true)
	if !got.truncated || !strings.Contains(got.text, "+new") {
		t.Fatal(got)
	}
}

func TestChangesEditPath(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 600 {
		words := func() []string {
			a := make([]string, random.IntN(25))
			for i := range a {
				a[i] = fmt.Sprint(random.IntN(6))
			}
			return a
		}
		a, b := words(), words()
		budget := changeDiffBudget
		ops, limited := changeEdits(a, b, &budget)
		if limited {
			t.Fatal("short diff limited")
		}
		var x, y int
		for _, op := range ops {
			if op == ' ' && a[x] != b[y] {
				t.Fatal(a, b, string(ops))
			}
			if op != '+' {
				x++
			}
			if op != '-' {
				y++
			}
		}
		if x != len(a) || y != len(b) {
			t.Fatal(a, b, string(ops))
		}
		var lcs [26][26]int
		for i := range a {
			for j := range b {
				if a[i] == b[j] {
					lcs[i+1][j+1] = lcs[i][j] + 1
				} else {
					lcs[i+1][j+1] = max(lcs[i+1][j], lcs[i][j+1])
				}
			}
		}
		if bytes.Count(ops, []byte{' '}) != lcs[len(a)][len(b)] {
			t.Fatal("non-minimal diff", a, b, string(ops))
		}
	}
}

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func reviewTurn(t *testing.T, root string, previous params, modify func()) params {
	t.Helper()
	previous.Text = "review"
	previous.Agent.Name = "Demo"
	log, _, err := beginTurn(root, previous)
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	modify()
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	if err = s.finish(); err != nil {
		t.Fatal(err)
	}
	return params{Thread: log.id, Revision: log.revision, Action: "undo", Value: "note.txt"}
}

func reviewFiles(t *testing.T, root string, p params) map[string]changeFile {
	t.Helper()
	p.Value = ""
	v, err := readChanges(root, p)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]changeFile{}
	for _, file := range v.(map[string]any)["files"].([]changeFile) {
		files[file.Path] = file
	}
	return files
}

func reviewWrite(t *testing.T, root, rel, text string) {
	t.Helper()
	name := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestChangesReviewAfterFork(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	p := reviewTurn(t, root, params{}, func() { reviewWrite(t, root, "note.txt", "first") })
	branch, err := changeChat(root, params{ID: p.Thread, Action: "fork"})
	if err != nil {
		t.Fatal(err)
	}
	if !reviewFiles(t, root, p)[p.Value].CanUndo {
		t.Fatal("copying a transcript invalidated the last file review")
	}
	reviewTurn(t, root, params{Thread: branch["id"], Revision: 1}, func() { reviewWrite(t, root, "note.txt", "second") })
	if reviewFiles(t, root, p)[p.Value].CanUndo {
		t.Fatal("a new turn on a branch left an old change undoable")
	}
}

func TestChangesReview(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	reviewWrite(t, root, "note.txt", "原文\r\n")
	reviewWrite(t, root, "nested/deleted.txt", "will restore")
	reviewWrite(t, root, "redacted.txt", "password=PRIVATE")
	p := reviewTurn(t, root, params{}, func() {
		reviewWrite(t, root, "note.txt", "edited")
		reviewWrite(t, root, "nested/added.txt", "added")
		reviewWrite(t, root, "redacted.txt", "changed")
		reviewWrite(t, root, "kept.txt", "kept")
		reviewWrite(t, root, "binary", "a\x00b")
		reviewWrite(t, root, "large", strings.Repeat("a", changeReviewLimit+1))
		reviewWrite(t, root, ".hidden", "new")
		if err := os.Remove(filepath.Join(root, "nested/deleted.txt")); err != nil {
			t.Fatal(err)
		}
	})
	files := reviewFiles(t, root, p)
	for name, file := range files {
		allowed := name == "note.txt" || name == "nested/added.txt" || name == "nested/deleted.txt" || name == "kept.txt"
		if file.Review != "" || file.CanUndo != allowed {
			t.Fatalf("unexpected review state %+v", file)
		}
		if !allowed {
			bad := p
			bad.Value = name
			if _, err := reviewChange(root, bad); err == nil {
				t.Fatalf("unsafe undo: %q", name)
			}
		}
	}
	keep := p
	keep.Action = "keep"
	keep.Value = "kept.txt"
	if got, err := reviewChange(root, keep); err != nil || got != true {
		t.Fatal(got, err)
	}
	keep.Action = "undo"
	if _, err := reviewChange(root, keep); err == nil {
		t.Fatal("undid reviewed file")
	}
	if f := reviewFiles(t, root, p)[keep.Value]; f.CanUndo || f.Review != "kept" {
		t.Fatal(f)
	}
	if text, err := os.ReadFile(filepath.Join(root, keep.Value)); err != nil || string(text) != "kept" {
		t.Fatal(text, err)
	}
	for _, name := range []string{"note.txt", "nested/deleted.txt", "nested/added.txt"} {
		p.Value = name
		if got, err := reviewChange(root, p); err != nil || got != true {
			t.Fatal(name, got, err)
		}
		if _, err := reviewChange(root, p); err == nil {
			t.Fatal("second undo succeeded")
		}
		if f := reviewFiles(t, root, p)[name]; f.CanUndo || f.Review != "undone" {
			t.Fatal(f)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "nested/added.txt")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"note.txt": "原文\r\n", "nested/deleted.txt": "will restore", "redacted.txt": "changed"} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != want {
			t.Fatal(b, err)
		}
	}
	if err := filepath.WalkDir(root, func(name string, d os.DirEntry, err error) error {
		if strings.HasPrefix(d.Name(), ".apla-") {
			t.Fatalf("left temporary file: %s", name)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestChangesReviewConflicts(t *testing.T) {
	for _, kind := range []string{"edited", "recreated", "parent-link", "file-link", "hardlink", "new-chat", "latest", "lock", "old-snapshot", "chmod", "stale-inode"} {
		t.Run(kind, func(t *testing.T) {
			t.Chdir(t.TempDir())
			root := t.TempDir()
			outside := t.TempDir()
			const rel = "docs/note.txt"
			file := filepath.Join(root, rel)
			reviewWrite(t, root, rel, "before")
			reviewWrite(t, outside, "note.txt", "after")
			p := reviewTurn(t, root, params{}, func() {
				if kind == "recreated" {
					if err := os.Remove(file); err != nil {
						t.Fatal(err)
					}
				} else {
					reviewWrite(t, root, rel, "after")
				}
			})
			p.Value = rel
			var err error
			want := "after"
			switch kind {
			case "edited", "recreated":
				want = "newer"
				reviewWrite(t, root, rel, want)
			case "parent-link":
				if err = os.Rename(filepath.Dir(file), filepath.Join(root, "moved")); err == nil {
					err = os.Symlink(outside, filepath.Dir(file))
				}
			case "file-link":
				if err = os.Remove(file); err == nil {
					err = os.Symlink(filepath.Join(outside, "note.txt"), file)
				}
			case "hardlink":
				err = os.Link(file, filepath.Join(outside, "other"))
			case "new-chat":
				reviewTurn(t, root, params{}, func() {})
			case "latest":
				reviewTurn(t, root, p, func() {})
			case "lock":
				f, e := threadLock(root, p.Thread)
				if e != nil {
					t.Fatal(e)
				}
				defer f.Close()
			case "old-snapshot":
				db, e := changeDB(root)
				if e != nil {
					t.Fatal(e)
				}
				_, err = db.Exec("DELETE FROM change_review")
				db.Close()
			case "chmod":
				if runtime.GOOS == "windows" {
					// Windows only honors the owner's write bit.
					err = os.Chmod(file, 0400)
					t.Cleanup(func() { os.Chmod(file, 0600) })
				} else {
					err = os.Chmod(file, 0755)
				}
			case "stale-inode":
				if err = os.Rename(file, file+".old"); err == nil {
					reviewWrite(t, root, rel, want)
				}
			}
			if err != nil {
				if link, ok := err.(*os.LinkError); ok && runtime.GOOS == "windows" && link.Op == "symlink" {
					t.Skip(err)
				}
				t.Fatal(err)
			}
			if _, err = reviewChange(root, p); err == nil {
				t.Fatal("unsafe rollback")
			}
			if actual, err := os.ReadFile(file); err != nil || string(actual) != want {
				t.Fatal(string(actual), err)
			}
			if kind == "chmod" && runtime.GOOS == "windows" {
				if info, err := os.Stat(file); err != nil || info.Mode().Perm()&0200 != 0 {
					t.Fatal("rollback did not preserve read-only attribute", err)
				}
			}
			if reviewFiles(t, root, p)[rel].CanUndo {
				t.Fatal("advertised unsafe rollback")
			}
		})
	}
}

func TestChangesOverlappingReviews(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	reviewWrite(t, root, "note.txt", "start")
	var b params
	a := reviewTurn(t, root, params{}, func() {
		reviewWrite(t, root, "note.txt", "first")
		b = reviewTurn(t, root, params{}, func() { reviewWrite(t, root, "note.txt", "second") })
	})
	for _, p := range []params{a, b} {
		if f := reviewFiles(t, root, p)[p.Value]; f.CanUndo || f.Path == "" {
			t.Fatal(f)
		}
		if _, err := reviewChange(root, p); err == nil {
			t.Fatal("overlapping review")
		}
	}
	if text, err := os.ReadFile(filepath.Join(root, "note.txt")); err != nil || string(text) != "second" {
		t.Fatal(string(text), err)
	}
}

func TestChangesReviewScope(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	reviewWrite(t, root, "note.txt", "old")
	p := reviewTurn(t, root, params{}, func() { reviewWrite(t, root, "note.txt", "new") })
	for _, field := range []string{"", "../note.txt", "/note.txt", "./note.txt", "note.txt/", "note.txt\x00", "Note.txt", "unknown"} {
		bad := p
		bad.Value = field
		if _, err := reviewChange(root, bad); err == nil {
			t.Fatal(field)
		}
	}
	if _, err := reviewChange(t.TempDir(), p); err == nil {
		t.Fatal("workspace")
	}
	for _, bad := range []params{{Thread: p.Thread, Value: p.Value, Action: p.Action}, {Thread: p.Thread, Revision: 1, Value: p.Value, Action: "roll_back"}, {Thread: newThreadID(), Revision: 1, Value: p.Value, Action: p.Action}} {
		if _, err := reviewChange(root, bad); err == nil {
			t.Fatal(bad)
		}
	}
	bad := p
	bad.Folder = t.TempDir()
	if _, err := reviewChange(root, bad); err == nil {
		t.Fatal("ignored conflicting folder")
	}
	p.Action = "keep"
	var wg sync.WaitGroup
	replies := make(chan bool, 2)
	for range 2 {
		wg.Go(func() { _, err := reviewChange(root, p); replies <- err == nil })
	}
	wg.Wait()
	if (<-replies) == (<-replies) {
		t.Fatal("only one review may succeed")
	}
}

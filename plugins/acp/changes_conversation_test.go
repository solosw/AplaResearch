package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestConversationChanges(t *testing.T) {
	root, _ := extensionFixture(t)
	write := func(name, text string) { reviewWrite(t, root, name, text) }
	write("note.txt", "original")
	first := reviewTurn(t, root, params{}, func() {
		write("note.txt", "one")
		write("early.txt", "early")
		write("temporary.txt", "temporary")
	})
	p := reviewTurn(t, root, first, func() {
		write("note.txt", "two")
		if err := os.Remove(filepath.Join(root, "temporary.txt")); err != nil {
			t.Fatal(err)
		}
	})
	p.Kind = "conversation"
	view, err := conversationChanges(root, p)
	if err != nil || view.Pending || view.Count != 2 || view.Added != 2 || view.Removed != 1 || len(view.Files) != 2 {
		t.Fatalf("unexpected totals: %+v %v", view, err)
	}
	if view.CanUndoAll != (runtime.GOOS != "windows") {
		t.Fatalf("unexpected batch availability: %+v", view)
	}
	diff, _ := view.Detail["diff"].(string)
	if !strings.Contains(diff, "-original") || !strings.Contains(diff, "+two") || strings.Contains(diff, "one") {
		t.Fatalf("wrong diff: %q", diff)
	}
	first.Kind = "conversation"
	if _, err := reviewChange(root, first); err == nil {
		t.Fatal("accepted a stale decision")
	}
	p.Value, p.Action = "early.txt", "keep"
	if _, err := reviewChange(root, p); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("repeated decision")
	}
	p.Value = "note.txt"
	if runtime.GOOS != "windows" {
		p.Action = "undo"
	}
	if _, err := reviewChange(root, p); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		data, err := os.ReadFile(filepath.Join(root, "note.txt"))
		if err != nil || string(data) != "original" {
			t.Fatalf("undo: %s %v", data, err)
		}
	}
	if view, err = conversationChanges(root, p); err != nil || view.Count != 0 {
		t.Fatalf("reviewed files reappeared: %+v %v", view, err)
	}
	next := reviewTurn(t, root, p, func() { write("early.txt", "later") })
	next.Value = "early.txt"
	view, err = conversationChanges(root, next)
	if err != nil || view.Count != 1 || view.Files[0].Status != "modified" || !strings.Contains(view.Detail["diff"].(string), "-early") {
		t.Fatalf("accepted content was not the new baseline: %+v %v", view, err)
	}
}

func TestConversationChangesPreserveExternalEdits(t *testing.T) {
	root, _ := extensionFixture(t)
	write := func(text string) { reviewWrite(t, root, "note.txt", text) }
	first := reviewTurn(t, root, params{}, func() { write("agent") })
	write("manual")
	p := reviewTurn(t, root, first, func() { write("latest") })
	p.Kind = "conversation"
	view, err := conversationChanges(root, p)
	if err != nil || len(view.Files) != 1 || view.Files[0].CanUndo || view.CanUndoAll {
		t.Fatalf("missing conflict: %+v %v", view, err)
	}
	if _, err = reviewChange(root, p); err == nil {
		t.Fatal("unprotected undo between prompts")
	}
}

func TestLiveConversationChanges(t *testing.T) {
	root, _ := extensionFixture(t)
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Demo"}, Text: "track"})
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	p := params{Thread: log.id, Revision: log.revision, Kind: "conversation", Value: "note.txt"}
	func() {
		stop := trackChanges(s, 25*time.Millisecond)
		defer stop()
		await := func(count int) {
			t.Helper()
			deadline := time.Now().Add(5 * time.Second)
			for {
				view, err := conversationChanges(root, p)
				if err == nil && view.Pending && view.Count == count && (count == 0 || !view.Files[0].CanUndo) {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("waiting for %d files: %+v %v", count, view, err)
				}
				time.Sleep(15 * time.Millisecond)
			}
		}
		reviewWrite(t, root, p.Value, "provisional")
		await(1)
		if err := os.Remove(filepath.Join(root, p.Value)); err != nil {
			t.Fatal(err)
		}
		await(0)
		reviewWrite(t, root, p.Value, "changed again")
		await(1)
	}()
	reviewWrite(t, root, p.Value, "final")
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	if err = s.finish(); err != nil {
		t.Fatal(err)
	}
	view, err := conversationChanges(root, p)
	if err != nil || view.Count != 1 || !strings.Contains(view.Detail["diff"].(string), "+final") {
		t.Fatalf("missing final scan: %+v %v", view, err)
	}
	db, err := changeDB(root)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM change_live").Scan(&count); err != nil || count != 0 {
		t.Fatalf("provisional rows left behind: %d %v", count, err)
	}
}

package main

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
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
	if !view.CanUndoAll {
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
	p.Value, p.Action = "note.txt", "undo"
	if _, err := reviewChange(root, p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil || string(data) != "original" {
		t.Fatalf("undo: %s %v", data, err)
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

func TestLiveReview(t *testing.T) {
	root, _ := extensionFixture(t)
	write := func(path, text string) { reviewWrite(t, root, path, text) }
	write("note.txt", "original")
	write("removed", "old")
	first := reviewTurn(t, root, params{}, func() {
		write("note.txt", "first")
		write("earlier", "first")
	})
	first.Agent.Name, first.Text = "Demo", "review now"
	log, _, err := beginTurn(root, first)
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	write("note.txt", "second")
	write("new", "created")
	if err := os.Remove(filepath.Join(root, "removed")); err != nil {
		t.Fatal(err)
	}
	prev := s.sample(s.initial)
	p := params{Thread: log.id, Revision: log.revision, Kind: "conversation", Value: "note.txt"}
	view, err := conversationChanges(root, p)
	if err != nil || !view.Pending || view.Count != 4 || !view.CanUndoAll || !strings.Contains(view.Detail["diff"].(string), "-original") {
		t.Fatalf("initial live diff: %+v %v", view, err)
	}
	// A sample started before a review must not publish or finish over it.
	stale := &changeTree{hashes: make(map[string][sha256.Size]byte)}
	if err = s.scanWithReviews(log.db, stale); err != nil {
		t.Fatal(err)
	}
	p.Action = "keep"
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("accepted an unversioned request")
	}
	for _, file := range view.Files {
		p.Token, p.Value = file.Token, file.Path
		if p.Token == "" {
			t.Fatal("missing token")
		}
		p.Action = "keep"
		if file.Path != "note.txt" {
			p.Action = "undo"
		}
		if _, err := reviewChange(root, p); err != nil {
			t.Fatal(file.Path, err)
		}
		if _, err := reviewChange(root, p); err == nil {
			t.Fatal("decision replayed", p.Value)
		}
		prev = s.sample(prev)
	}
	if err := publishLiveChanges(log.db, s, prev, stale); !errors.Is(err, errReviewDuringScan) {
		t.Fatal("stale scan was published", err)
	}
	if view, err := conversationChanges(root, p); err != nil || view.Count != 0 {
		t.Fatal(view, err)
	}
	for _, name := range []string{"earlier", "new"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	if text, err := os.ReadFile(filepath.Join(root, "removed")); err != nil || string(text) != "old" {
		t.Fatal(string(text), err)
	}
	write("note.txt", "third")
	prev = s.sample(prev)
	p.Value = "note.txt"
	view, err = conversationChanges(root, p)
	if err != nil || view.Count != 1 || !strings.Contains(view.Detail["diff"].(string), "-second") {
		t.Fatal(view, err)
	}
	p.Action, p.Token = "undo", view.Files[0].Token
	if _, err := reviewChange(root, p); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, p.Value)); err != nil || string(b) != "second" {
		t.Fatal("wrong undo baseline", string(b), err)
	}
	// Even identical content from a subsequent edit needs a fresh token.
	write(p.Value, "third")
	s.sample(prev)
	view, err = conversationChanges(root, p)
	if err != nil || view.Count != 1 || !view.Files[0].CanUndo || view.Files[0].Token == p.Token {
		t.Fatal(view, err)
	}
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("replayed a previous sample")
	}
	p.Token = view.Files[0].Token
	if _, err := reviewChange(root, p); err != nil {
		t.Fatal(err)
	}
	if err := log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	if view, err := conversationChanges(root, p); err != nil || view.Count != 0 || view.Pending {
		t.Fatal("reviews reappeared", view, err)
	}
	var count int
	if err := log.db.QueryRow("SELECT (SELECT count(*) FROM change_live_info) + (SELECT count(*) FROM change_rebase)").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestReviewAcrossFinish(t *testing.T) {
	root, _ := extensionFixture(t)
	var decisions []params
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Demo"}, Text: "review"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keep", "undo", "stale"} {
		reviewWrite(t, root, name, "sample")
	}
	reviewWrite(t, root, "binary", "\x00same")
	reviewWrite(t, root, "binary-stale", "\x00before")
	s.sample(s.initial)
	view, err := conversationChanges(root, params{Thread: log.id})
	if err != nil || len(view.Files) != 5 {
		t.Fatal(view, err)
	}
	for _, file := range view.Files {
		action := "keep"
		if file.Path == "undo" {
			action = "undo"
		}
		decisions = append(decisions, params{Thread: log.id, Revision: log.revision, Kind: "conversation", Action: action, Value: file.Path, Token: file.Token})
	}
	reviewWrite(t, root, "stale", "updated")
	reviewWrite(t, root, "binary-stale", "\x00after")
	if err := log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	log.close()
	for _, p := range decisions {
		if _, err := reviewChange(root, p); (err != nil) != strings.HasSuffix(p.Value, "stale") {
			t.Errorf("%s across finish: %v", p.Value, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "undo")); !os.IsNotExist(err) {
		t.Fatal("undo across finish did not remove the added file", err)
	}
}

func TestLiveReviewTwoWindows(t *testing.T) {
	root, _ := extensionFixture(t)
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Demo"}, Text: "review"})
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	p := params{Kind: "conversation", Thread: log.id, Revision: log.revision, Action: "keep", Value: "note.txt"}
	reviewWrite(t, root, p.Value, "first")
	s.sample(s.initial)
	v, err := conversationChanges(root, p)
	if err != nil || len(v.Files) != 1 {
		t.Fatal(v, err)
	}
	p.Token = v.Files[0].Token
	replies := make(chan error, 2)
	for range 2 {
		go func() { _, err := reviewChange(root, p); replies <- err }()
	}
	if (<-replies == nil) == (<-replies == nil) {
		t.Fatal("exactly one window should succeed")
	}
	// The next edit may arrive after the final live sample.
	reviewWrite(t, root, p.Value, "second")
	if err := log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	v, err = conversationChanges(root, p)
	if err != nil || len(v.Files) != 1 || v.Files[0].Status != "modified" || !strings.Contains(v.Detail["diff"].(string), "-first") || !strings.Contains(v.Detail["diff"].(string), "+second") {
		t.Fatal(v, err)
	}
}

func TestLiveReviewConflicts(t *testing.T) {
	root, _ := extensionFixture(t)
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Demo"}, Text: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	p := params{Thread: log.id, Revision: log.revision, Kind: "conversation", Value: "item", Action: "keep"}
	reviewWrite(t, root, p.Value, "one")
	prev := s.sample(s.initial)
	v, err := conversationChanges(root, p)
	if err != nil || len(v.Files) != 1 {
		t.Fatal(v, err)
	}
	p.Token = v.Files[0].Token
	// Same bytes under another inode, before the tracker sees it.
	if err := os.Rename(filepath.Join(root, p.Value), filepath.Join(root, "backup")); err != nil {
		t.Fatal(err)
	}
	reviewWrite(t, root, p.Value, "one")
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("accepted a replacement")
	}
	reviewWrite(t, root, p.Value, "two")
	for _, action := range []string{"keep", "undo"} {
		p.Action = action
		if _, err := reviewChange(root, p); err == nil {
			t.Fatal("ignored new disk content", action)
		}
	}
	if view, err := conversationChanges(root, p); err != nil || view.CanUndoAll || view.Files[0].CanUndo {
		t.Fatal(view, err)
	}
	s.sample(prev)
	for _, action := range []string{"keep", "undo"} {
		p.Action = action
		if _, err := reviewChange(root, p); err == nil {
			t.Fatal("stale sample", action)
		}
	}
	reviewTurn(t, root, params{}, func() {})
	v, err = conversationChanges(root, p)
	if err != nil || v.CanUndoAll || len(v.Files) != 2 || v.Files[1].CanUndo {
		t.Fatal(v, err)
	}
	p.Token = v.Files[1].Token
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("overlapping session rolled back changes")
	}
	if b, err := os.ReadFile(filepath.Join(root, p.Value)); err != nil || string(b) != "two" {
		t.Fatal(string(b), err)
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
				if err == nil && view.Pending && view.Count == count && (count == 0 || len(view.Files) == 1 && view.Files[0].Token != "" && view.Files[0].CanUndo) {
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

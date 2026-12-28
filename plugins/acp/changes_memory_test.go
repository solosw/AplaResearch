package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestChangesSampleAndSummary(t *testing.T) {
	root, _ := extensionFixture(t)
	write := func(text string) { reviewWrite(t, root, "note.txt", text) }
	write("before")
	reviewWrite(t, root, "empty.txt", "")
	reviewWrite(t, root, "other.txt", "stable")
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Demo"}, Text: "track"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if log != nil {
			log.close()
		}
	})
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	p := params{Thread: log.id, Revision: log.revision, Kind: "conversation", Action: "summary"}
	check := func(count, added, removed int, pending bool) {
		t.Helper()
		for range 2 {
			v, err := conversationChanges(root, p)
			if err != nil || v.Pending != pending || v.Count != count || v.Added != added || v.Removed != removed || len(v.Files) != 0 || v.CanUndoAll {
				t.Fatalf("unexpected summary: %+v %v", v, err)
			}
		}
	}
	file := filepath.Join(root, "note.txt")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := func(text string) {
		write(text)
		if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	previous := s.initial
	sample := func() {
		t.Helper()
		next := s.sample(previous)
		if next == previous || next.Files != nil {
			t.Fatal("sample failed or retained file bodies")
		}
		previous = next
	}
	check(0, 0, 0, true)
	rewrite("during")
	if _, err := log.db.Exec("CREATE TRIGGER fail_sample BEFORE INSERT ON change_live BEGIN SELECT RAISE(ABORT, 'retry'); END"); err != nil {
		t.Fatal(err)
	}
	if s.sample(previous) != previous {
		t.Fatal("failed write advanced sample")
	}
	check(0, 0, 0, true)
	if _, err := log.db.Exec("DROP TRIGGER fail_sample"); err != nil {
		t.Fatal(err)
	}
	sample()
	check(1, 1, 1, true)
	reviewWrite(t, root, "empty.txt", "nonempty")
	sample()
	check(2, 2, 1, true)
	rewrite("before")
	sample()
	check(1, 1, 0, true)
	reviewWrite(t, root, "empty.txt", "")
	sample()
	check(0, 0, 0, true)
	write("api_key=DO_NOT_KEEP")
	sample()
	check(1, 1, 1, true)
	view, err := conversationChanges(root, params{Thread: log.id, Value: "note.txt"})
	if err != nil || strings.Contains(fmt.Sprint(view.Detail), "DO_NOT_KEEP") || !strings.Contains(fmt.Sprint(view.Detail), "-before") {
		t.Fatal("unsafe or incomplete live diff", err)
	}
	write("PRIVATE KEY-----")
	sample()
	check(0, 0, 0, true)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	sample()
	check(1, 0, 1, true)
	rewrite("during")
	sample()
	check(1, 1, 1, true)
	rewrite("a\nb\nc\n")
	if err := log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	check(1, 3, 1, false)
	log.close()
	log = nil
	if _, err := reviewChange(root, params{Thread: p.Thread, Revision: p.Revision, Kind: p.Kind, Value: "note.txt", Action: "keep"}); err != nil {
		t.Fatal(err)
	}
	check(0, 0, 0, false)
}

func BenchmarkChangesLive(b *testing.B) {
	b.Chdir(b.TempDir())
	root := b.TempDir()
	data := []byte(strings.Repeat("func Example() { return }       ", changeMaxFile/32))
	for i := range changeMaxBytes / changeMaxFile {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%d.go", i)), data, 0600); err != nil {
			b.Fatal(err)
		}
	}
	var start, held runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&start)
	s, err := beginChanges(root, newThreadID(), 1)
	if err != nil {
		b.Fatal(err)
	}
	previous := s.initial
	if len(s.initial.hashes) != changeMaxBytes/changeMaxFile {
		b.Fatal("incomplete baseline")
	}
	b.ReportAllocs()
	for b.Loop() {
		previous = s.sample(previous)
		if previous.bytes != changeMaxBytes || len(previous.hashes) != len(s.initial.hashes) || len(previous.live) != 0 {
			b.Fatal("incomplete or inconsistent sample")
		}
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&held)
	runtime.KeepAlive(previous)
	runtime.KeepAlive(s)
	b.ReportMetric(float64(int64(held.HeapAlloc)-int64(start.HeapAlloc)), "held-B")
}

func BenchmarkChangesSummary(b *testing.B) {
	b.Chdir(b.TempDir())
	root := b.TempDir()
	p := params{Thread: newThreadID(), Action: "summary"}
	db, err := changeDB(root)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO chats(id,title,agent,updated,revision,active) VALUES(?, '', '', 0, 4, 0)", p.Thread); err != nil {
		b.Fatal(err)
	}
	body := strings.Repeat("example line\n", 20000)
	for rev := 1; rev <= 4; rev++ {
		if _, err = db.Exec("INSERT INTO change_turns VALUES(?,?,NULL,0,0)", p.Thread, rev); err != nil {
			b.Fatal(err)
		}
		for i := range 8 {
			_, err = db.Exec("INSERT INTO change_files VALUES(?,?,?,'modified',1,1,0,?,?)", p.Thread, rev, fmt.Sprintf("%d.go", i), body+fmt.Sprint(rev), body+fmt.Sprint(rev+1))
			if err != nil {
				b.Fatal(err)
			}
		}
	}
	if _, err = conversationChanges(root, p); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		view, err := conversationChanges(root, p)
		if err != nil || view.Count != 8 || view.Added != 8 || view.Removed != 8 {
			b.Fatal(view, err)
		}
	}
}

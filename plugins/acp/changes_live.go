package main

import (
	"crypto/sha256"
	"database/sql"
	"maps"
	"time"
)

// Scan outside the chat mutex. A failed sample is retried on the next tick.
// Stop and join before finish so no provisional row can outlive the final scan.
func trackChanges(s *changeSnapshot, interval time.Duration) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		previous := s.initial
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				previous = s.sample(previous)
			}
		}
	}()
	return func() { close(stop); <-done }
}

// A successfully read file without a new body matched the last committed
// sample byte for byte. Leave any corresponding provisional row alone.
func (tree *changeTree) unchanged(name string) bool {
	_, read := tree.hashes[name]
	_, changed := tree.Files[name]
	return read && !changed
}

// Keep only fingerprints, paths and the read buffer between ticks. Missing paths
// depend on both the cutoff and ignored subtrees. Advance only after commit.
func (s *changeSnapshot) sample(previous *changeTree) *changeTree {
	after := &changeTree{buf: previous.buf, hashes: make(map[string][sha256.Size]byte, len(previous.hashes)), previous: previous.hashes}
	err := s.scan(after)
	after.previous = nil
	clear(after.buf)
	if err != nil {
		return previous
	}
	if !maps.Equal(previous.hashes, after.hashes) || previous.Limited != after.Limited || !maps.Equal(previous.Ignored, after.Ignored) {
		if publishLiveChanges(s, previous, after) != nil {
			return previous
		}
	} else {
		after.live = previous.live
	}
	after.Files = nil
	return after
}

type liveFile struct {
	status   string
	binary   bool
	old, now string
}

// Use the same absence test as finish. A skipped or unreadable path is not
// evidence that a file was removed. Binary contents stay out of the database.
func liveChanges(before, after *changeTree) map[string]liveFile {
	files := make(map[string]liveFile)
	add := func(name, status string, a, b changeContent) {
		f := liveFile{status: status, binary: a.Binary || b.Binary}
		if !f.binary {
			f.old, f.now = a.Text, b.Text
		}
		files[name] = f
	}
	for name, a := range before.Files {
		if b, ok := after.Files[name]; ok {
			if a.Binary != b.Binary || a.Text != b.Text {
				add(name, "modified", a, b)
			}
		} else if after.absent(name) {
			add(name, "deleted", a, changeContent{})
		}
	}
	for name, b := range after.Files {
		if _, ok := before.Files[name]; !ok && before.absent(name) {
			add(name, "added", changeContent{}, b)
		}
	}
	return files
}

func publishLiveChanges(s *changeSnapshot, previous, after *changeTree) error {
	db, err := changeDB(s.workspace)
	if err != nil {
		return err
	}
	defer db.Close()
	before, err := s.readBaseline(db, after)
	if err != nil {
		return err
	}
	files := liveChanges(before, after)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active bool
	err = tx.QueryRow("SELECT baseline IS NOT NULL FROM change_turns WHERE chat=? AND revision=?", s.thread, s.revision).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return sql.ErrNoRows
	}
	after.live = make(map[string]bool, len(files))
	for name := range previous.live {
		if after.unchanged(name) {
			after.live[name] = true
		} else if _, keep := files[name]; !keep {
			if _, err = tx.Exec("DELETE FROM change_live WHERE chat=? AND revision=? AND path=?", s.thread, s.revision, name); err != nil {
				return err
			}
		}
	}
	insert, err := tx.Prepare("INSERT OR REPLACE INTO change_live VALUES(?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	for path, f := range files {
		after.live[path] = true
		if _, err = insert.Exec(s.thread, s.revision, path, f.status, f.binary, f.old, f.now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

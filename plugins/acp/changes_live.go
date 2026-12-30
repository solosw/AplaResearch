package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"strings"
	"time"
)

// Re-open only the reviewed path. Fingerprints bind both binary and redacted
// files without ever storing their original bytes in the pending snapshot.
func reviewedContent(workspace, path string, deleted bool, fingerprint []byte) (*changeContent, error) {
	dir, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, errChangeConflict
	}
	defer func() { dir.Close() }()
	for rest := path; ; {
		name, tail, nested := strings.Cut(rest, "/")
		info, err := dir.Lstat(name)
		if os.IsNotExist(err) && deleted {
			return nil, nil
		}
		if err != nil || !changeEntry(info) || info.IsDir() != nested {
			return nil, errChangeConflict
		}
		if !nested {
			parentDir, err := dir.Open(".")
			if err != nil {
				return nil, errChangeConflict
			}
			defer parentDir.Close()
			parent, err := parentDir.Stat()
			tree := changeTree{Files: make(map[string]changeContent), hashes: make(map[string][sha256.Size]byte)}
			if deleted || err != nil || !tree.capture(dir, name, path, info, changeIdentity(parentDir, parent)) || len(fingerprint) != sha256.Size || tree.hashes[path] != [sha256.Size]byte(fingerprint) {
				return nil, errChangeConflict
			}
			content := tree.Files[path]
			return &content, nil
		}
		child, err := dir.OpenRoot(name)
		if err != nil {
			return nil, errChangeConflict
		}
		dir.Close()
		dir = child
		if opened, err := dir.Stat("."); err != nil || !os.SameFile(info, opened) {
			return nil, errChangeConflict
		}
		rest = tail
	}
}

func rebaseChange(tx *sql.Tx, workspace string, p params, file conversationFile) error {
	var content *changeContent
	if p.Action == "keep" {
		var fingerprint []byte
		if err := tx.QueryRow("SELECT fingerprint FROM change_live_info WHERE chat=? AND revision=? AND path=?", p.Thread, p.Revision, file.Path).Scan(&fingerprint); err != nil {
			return err
		}
		var err error
		content, err = reviewedContent(workspace, file.Path, file.gone, fingerprint)
		if err != nil {
			return errors.New("文件已变化，请刷新后重新确认")
		}
	} else if !file.created {
		// The undo operation below installs the original bytes with the same
		// parent and mode. Fresh scans capture the new inode before any later undo.
		var g changeGuard
		if json.Unmarshal([]byte(file.guard), &g) != nil {
			return errChangeConflict
		}
		content = &changeContent{Text: file.old, Stamp: g.File}
	}
	var data []byte
	if content != nil {
		data, _ = json.Marshal(content)
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO change_rebase(chat,revision,path,content) VALUES(?,?,?,?)", p.Thread, p.Revision, file.Path, data); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM change_live WHERE chat=? AND revision=? AND path=?", p.Thread, p.Revision, file.Path)
	return err
}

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

var errReviewDuringScan = errors.New("审阅期间文件基线已更新")

// Keep filesystem reads outside the write transaction. A decision in another
// process invalidates an in-flight scan, even when undo leaves a file with
// exactly the same bytes as the previous sample.
func (s *changeSnapshot) scanWithReviews(db *sql.DB, after *changeTree) error {
	rows, err := db.Query("SELECT path,serial FROM change_rebase WHERE chat=? AND revision=? AND serial>?", s.thread, s.revision, after.serial)
	if err != nil {
		return err
	}
	defer rows.Close()
	copied := false
	for rows.Next() {
		var name string
		var serial int64
		if err = rows.Scan(&name, &serial); err != nil {
			return err
		}
		after.serial = max(after.serial, serial)
		if !copied && after.previous != nil {
			after.previous = maps.Clone(after.previous)
			copied = true
		}
		delete(after.previous, name)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	return s.scan(after)
}

func (s *changeSnapshot) checkReviews(tx *sql.Tx, after *changeTree) error {
	var stale bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM change_rebase WHERE chat=? AND revision=? AND serial>?)", s.thread, s.revision, after.serial).Scan(&stale); err != nil {
		return err
	}
	if stale {
		return errReviewDuringScan
	}
	return nil
}

// Keep only fingerprints, paths and the read buffer between ticks. Missing paths
// depend on both the cutoff and ignored subtrees. Advance only after commit.
func (s *changeSnapshot) sample(previous *changeTree) *changeTree {
	db, err := changeDB(s.workspace)
	if err != nil {
		return previous
	}
	defer db.Close()
	after := &changeTree{buf: previous.buf, hashes: make(map[string][sha256.Size]byte, len(previous.hashes)), previous: previous.hashes, serial: previous.serial}
	err = s.scanWithReviews(db, after)
	after.previous = nil
	clear(after.buf)
	if err != nil {
		return previous
	}
	if after.serial != previous.serial || !maps.Equal(previous.hashes, after.hashes) || previous.Limited != after.Limited || !maps.Equal(previous.Ignored, after.Ignored) {
		if publishLiveChanges(db, s, previous, after) != nil {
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

func publishLiveChanges(db *sql.DB, s *changeSnapshot, previous, after *changeTree) error {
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
	if err = s.checkReviews(tx, after); err != nil {
		return err
	}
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
	// Keep provisional metadata separate so existing seven-column change_live
	// tables continue to work. Rescanning an unchanged deletion keeps its token.
	info, err := tx.Prepare(`INSERT INTO change_live_info VALUES(?,?,?,?,?,?)
 ON CONFLICT(chat,revision,path) DO UPDATE SET guard=excluded.guard,fingerprint=excluded.fingerprint,token=excluded.token
 WHERE guard<>excluded.guard OR fingerprint<>excluded.fingerprint`)
	if err != nil {
		return err
	}
	defer info.Close()
	for path, f := range files {
		after.live[path] = true
		if _, err = insert.Exec(s.thread, s.revision, path, f.status, f.binary, f.old, f.now); err != nil {
			return err
		}
		guard := ""
		if !f.binary && !before.Limited && !after.Limited {
			guard = changeGuardFor(after.rootID, changeFile{Path: path, Status: f.status}, before.Files[path], after.Files[path])
		}
		fingerprint := after.hashes[path]
		if _, err = info.Exec(s.thread, s.revision, path, guard, fingerprint[:], newThreadID()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

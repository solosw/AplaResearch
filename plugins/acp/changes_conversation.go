package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// The tracker and the UI can run in separate processes. Invalidate in the
// writer's transaction, including a review of an earlier revision. Guard-only
// updates affect undo eligibility but never the collapsed totals.
const changeSummarySchema = `
 CREATE TABLE IF NOT EXISTS change_summary (
 chat TEXT PRIMARY KEY, revision INTEGER NOT NULL, token TEXT NOT NULL,
 files INTEGER, added INTEGER, removed INTEGER, truncated INTEGER);
 CREATE TRIGGER IF NOT EXISTS change_summary_turn AFTER DELETE ON change_turns BEGIN
 DELETE FROM change_summary WHERE chat=OLD.chat;
 END;
 CREATE TRIGGER IF NOT EXISTS change_summary_finish AFTER UPDATE OF baseline ON change_turns BEGIN
 DELETE FROM change_summary WHERE chat=NEW.chat;
 END;
 CREATE TRIGGER IF NOT EXISTS change_summary_live AFTER INSERT ON change_live BEGIN
 DELETE FROM change_summary WHERE chat=NEW.chat;
 END;
 CREATE TRIGGER IF NOT EXISTS change_summary_clear AFTER DELETE ON change_live BEGIN
 DELETE FROM change_summary WHERE chat=OLD.chat;
 END;
 CREATE TRIGGER IF NOT EXISTS change_summary_review AFTER INSERT ON change_review WHEN NEW.review<>'' BEGIN
 DELETE FROM change_summary WHERE chat=NEW.chat;
 END;
 CREATE TRIGGER IF NOT EXISTS change_summary_decision AFTER UPDATE OF review ON change_review BEGIN
 DELETE FROM change_summary WHERE chat=NEW.chat;
 END;`

const conversationOwner = `SELECT EXISTS(SELECT 1 FROM change_owner o
 JOIN chats c ON c.id=o.chat AND c.revision=o.revision
 JOIN change_turns t ON t.chat=o.chat AND t.revision=o.revision
 WHERE o.chat=? AND o.revision=? AND (c.active=0 OR t.baseline IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM chats WHERE active=1 AND id<>o.chat)
 AND NOT EXISTS(SELECT 1 FROM change_turns WHERE chat=o.chat AND revision>o.revision))`

// A review closes the entire history of a path up to that decision. Stream one
// path at a time so long conversations need not retain all file bodies in RAM.
const conversationFiles = `WITH reviewed AS (
 SELECT path, max(revision) AS through FROM change_review WHERE chat=?1 AND review<>'' GROUP BY path
)
SELECT f.path,f.revision,f.status,f.binary,f.old,f.new,coalesce(r.guard,''),coalesce(t.token,''),f.revision
 FROM change_files f LEFT JOIN change_review r USING(chat,revision,path) LEFT JOIN reviewed d USING(path)
 LEFT JOIN change_final_token t USING(chat,revision,path)
 WHERE f.chat=?1 AND f.revision>coalesce(d.through,0) AND f.revision<=?2 AND (?3='' OR f.path=?3)
UNION ALL
SELECT path,revision,status,binary,old,new,coalesce(i.guard,''),coalesce(i.token,''),0
 FROM change_live LEFT JOIN change_live_info i USING(chat,revision,path)
 WHERE chat=?1 AND revision=?2 AND (?3='' OR path=?3)
ORDER BY 1,2`

type conversationFile struct {
	changeFile
	old, now, guard string
	last, completed int
	liveToken       string
	created, gone   bool
}

// Only a continuous chain of protected changes can be undone as a unit. In
// particular, never overwrite edits made between two prompts by another writer.
func (f *conversationFile) append(next conversationFile) {
	if f.last == 0 {
		*f = next
		f.created = next.Status == "added"
	} else {
		var a, b changeGuard
		if f.gone != (next.Status == "added") || f.now != next.old ||
			json.Unmarshal([]byte(f.guard), &a) != nil || json.Unmarshal([]byte(next.guard), &b) != nil ||
			a.Root != b.Root || a.File.Parent != b.File.Parent || a.File.Mode != b.File.Mode || a.File.Security != b.File.Security {
			next.guard = ""
		}
		f.Binary = f.Binary || next.Binary
		f.now, f.guard, f.last = next.now, next.guard, next.last
		f.liveToken = next.liveToken
	}
	if next.completed != 0 {
		f.completed = next.completed
	}
	f.gone = next.Status == "deleted"
	switch {
	case f.created:
		f.Status = "added"
	case f.gone:
		f.Status = "deleted"
	default:
		f.Status = "modified"
	}
}

// Bind a decision to the entire displayed chain, including the generation of
// the last live sample. Another path changing must not invalidate a batch.
func (f conversationFile) token(thread string, revision int) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.SetEscapeHTML(false)
	_ = enc.Encode([]any{thread, revision, f.Path, f.last, f.Status, f.Binary, f.guard, f.liveToken})
	h.Write([]byte(f.old))
	h.Write([]byte{0})
	h.Write([]byte(f.now))
	return hex.EncodeToString(h.Sum(nil))
}

func (f conversationFile) changed() bool {
	if f.created || f.gone {
		return f.created != f.gone
	}
	return f.Binary || f.old != f.now
}

func (f conversationFile) protected() bool {
	return !f.Binary && f.guard != "" && len(f.old) <= changeReviewLimit && len(f.now) <= changeReviewLimit && reviewablePath(f.Path)
}

func eachConversationFile(rows *sql.Rows, visit func(conversationFile)) error {
	defer rows.Close()
	var file conversationFile
	for rows.Next() {
		var next conversationFile
		if err := rows.Scan(&next.Path, &next.last, &next.Status, &next.Binary, &next.old, &next.now, &next.guard, &next.liveToken, &next.completed); err != nil {
			return err
		}
		if file.Path != next.Path {
			if file.changed() {
				visit(file)
			}
			file = conversationFile{}
		}
		file.append(next)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if file.changed() {
		visit(file)
	}
	return nil
}

type changeOverview struct {
	Thread     string         `json:"thread"`
	Revision   int            `json:"revision"`
	Pending    bool           `json:"pending"`
	Count      int            `json:"count"`
	Added      int            `json:"added"`
	Removed    int            `json:"removed"`
	Skipped    int            `json:"skipped"`
	Truncated  bool           `json:"truncated"`
	CanUndoAll bool           `json:"canUndoAll,omitempty"`
	Files      []changeFile   `json:"files,omitempty"`
	Detail     map[string]any `json:"detail,omitempty"`
}

func conversationChanges(workspace string, p params) (changeOverview, error) {
	view := changeOverview{Thread: p.Thread}
	if !validThread(p.Thread) || p.Value != "" && !validChangePath(p.Value) {
		return view, errors.New("无效的对话或相对路径")
	}
	db, err := changeDB(workspace)
	if err != nil {
		return view, err
	}
	defer db.Close()
	err = db.QueryRow(`SELECT c.revision,c.active OR t.baseline IS NOT NULL,t.skipped,t.limited
 FROM chats c JOIN change_turns t ON t.chat=c.id AND t.revision=c.revision WHERE c.id=?`, p.Thread).
		Scan(&view.Revision, &view.Pending, &view.Skipped, &view.Truncated)
	if err != nil {
		return view, err
	}
	var token string
	if p.Action == "summary" && p.Value == "" {
		var truncated bool
		err = db.QueryRow("SELECT files,added,removed,truncated FROM change_summary WHERE chat=? AND revision=? AND files IS NOT NULL", p.Thread, view.Revision).
			Scan(&view.Count, &view.Added, &view.Removed, &truncated)
		if err == nil {
			view.Truncated = view.Truncated || truncated
			return view, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return view, err
		}
		// Reserve before reading bodies. A concurrent writer deletes this token,
		// so a slow diff cannot put stale totals back after invalidation.
		token = newThreadID()
		if _, err = db.Exec(`INSERT OR REPLACE INTO change_summary(chat,revision,token)
 SELECT chat,revision,? FROM change_turns WHERE chat=? AND revision=?`, token, p.Thread, view.Revision); err != nil {
			token = "" // A busy cache must not prevent a read.
		}
	}
	var owner bool
	if p.Action != "summary" {
		if err = db.QueryRow(conversationOwner, p.Thread, view.Revision).Scan(&owner); err != nil {
			return view, err
		}
	}
	rows, err := db.Query(conversationFiles, p.Thread, view.Revision, "")
	if err != nil {
		return view, err
	}
	// Bulk review still checks current disk contents before each individual write.
	view.CanUndoAll = owner
	budget, size := changeDiffBudget, 0
	var diffTruncated bool
	err = eachConversationFile(rows, func(f conversationFile) {
		show := p.Value == f.Path
		var diff changePatch
		if !f.Binary {
			diff = changeDiff(f.changeFile, f.old, f.now, &budget, show || view.CanUndoAll && f.protected())
			f.Added, f.Removed = diff.added, diff.removed
			diffTruncated = diffTruncated || diff.truncated
		}
		view.Count++
		view.Added += f.Added
		view.Removed += f.Removed
		if p.Action == "summary" {
			return
		}
		f.Token = f.token(p.Thread, view.Revision)
		eligible := owner && f.protected() && !diff.truncated
		if eligible && (show || view.CanUndoAll) {
			eligible = applyChangeUndo(workspace, f.changeFile, f.guard, f.old, f.now, false) == nil
		}
		view.CanUndoAll = view.CanUndoAll && eligible
		data, _ := json.Marshal(f.changeFile)
		size += len(data) + 1
		if size > 192<<10 {
			view.Truncated = true
			view.Skipped++
			return
		}
		if show {
			f.CanUndo = eligible
			view.Detail = map[string]any{"path": f.Path, "diff": diff.text, "binary": f.Binary, "truncated": diff.truncated}
		}
		view.Files = append(view.Files, f.changeFile)
	})
	view.Truncated = view.Truncated || diffTruncated
	if err == nil && token != "" {
		_, _ = db.Exec("UPDATE change_summary SET files=?,added=?,removed=?,truncated=? WHERE chat=? AND token=?",
			view.Count, view.Added, view.Removed, diffTruncated, p.Thread, token)
	}
	view.CanUndoAll = view.CanUndoAll && view.Count > 0 && len(view.Files) == view.Count
	return view, err
}

// BEGIN IMMEDIATE serializes the decision with other windows and the tracker.
// The active turn holds the thread lock itself until the final scan commits.
func reviewConversationFile(tx *sql.Tx, workspace string, p params) (any, error) {
	var pending bool
	err := tx.QueryRow(`SELECT t.baseline IS NOT NULL FROM chats c JOIN change_turns t ON t.chat=c.id AND t.revision=c.revision
 WHERE c.id=? AND c.revision=? AND (c.active=0 OR t.baseline IS NOT NULL)`, p.Thread, p.Revision).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) || pending && p.Token == "" {
		return nil, errors.New("对话已更新，请刷新后重试")
	}
	if err != nil {
		return nil, err
	}
	if !pending {
		lock, err := threadLock(workspace, p.Thread)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	rows, err := tx.Query(conversationFiles, p.Thread, p.Revision, p.Value)
	if err != nil {
		return nil, err
	}
	var file conversationFile
	if err = eachConversationFile(rows, func(f conversationFile) { file = f }); err != nil {
		return nil, err
	}
	if file.last == 0 {
		return nil, errors.New("此文件已处理或没有待审阅变更")
	}
	if p.Token != "" && p.Token != file.token(p.Thread, p.Revision) || pending && file.last == p.Revision && file.liveToken == "" {
		return nil, errors.New("文件变更已更新，请刷新后重试")
	}
	state := "kept"
	if p.Action == "undo" {
		var owner bool
		if err = tx.QueryRow(conversationOwner, p.Thread, p.Revision).Scan(&owner); err != nil {
			return nil, err
		}
		budget := changeDiffBudget
		if !owner || !file.protected() || changeDiff(file.changeFile, file.old, file.now, &budget, true).truncated {
			return nil, errChangeConflict
		}
		state = "undone"
	}
	if file.completed > 0 {
		_, err = tx.Exec(`INSERT INTO change_review(chat,revision,path,review) VALUES(?,?,?,?)
 ON CONFLICT(chat,revision,path) DO UPDATE SET review=excluded.review,guard=''`, p.Thread, file.completed, file.Path, state)
		if err != nil {
			return nil, err
		}
	}
	if pending && (file.last == p.Revision || p.Action == "undo") {
		if err = rebaseChange(tx, workspace, p, file); err != nil {
			return nil, err
		}
	}
	return commitReview(tx, workspace, p, file.changeFile, file.guard, file.old, file.now)
}

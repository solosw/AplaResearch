package main

import (
	"database/sql"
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

// A review closes the entire history of a path up to that decision. Stream one
// path at a time so long conversations need not retain all file bodies in RAM.
const conversationFiles = `WITH reviewed AS (
 SELECT path, max(revision) AS through FROM change_review WHERE chat=?1 AND review<>'' GROUP BY path
)
SELECT f.path,f.revision,f.status,f.binary,f.old,f.new,coalesce(r.guard,'')
 FROM change_files f LEFT JOIN change_review r USING(chat,revision,path) LEFT JOIN reviewed d USING(path)
 WHERE f.chat=?1 AND f.revision>coalesce(d.through,0) AND f.revision<=?2 AND (?3='' OR f.path=?3)
UNION ALL
SELECT path,revision,status,binary,old,new,'' FROM change_live
 WHERE chat=?1 AND revision=?2 AND (?3='' OR path=?3)
ORDER BY 1,2`

type conversationFile struct {
	changeFile
	old, now, guard string
	last            int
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
			a.Root != b.Root || a.File.Parent != b.File.Parent || a.File.Mode != b.File.Mode {
			next.guard = ""
		}
		f.Binary = f.Binary || next.Binary
		f.now, f.guard, f.last = next.now, next.guard, next.last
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
		if err := rows.Scan(&next.Path, &next.last, &next.Status, &next.Binary, &next.old, &next.now, &next.guard); err != nil {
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
	if p.Action != "summary" && !view.Pending {
		if err = db.QueryRow(changeReviewCurrent, p.Thread, view.Revision).Scan(&owner); err != nil {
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
			diff = changeDiff(f.changeFile, f.old, f.now, &budget, show)
			f.Added, f.Removed = diff.added, diff.removed
			diffTruncated = diffTruncated || diff.truncated
		}
		view.Count++
		view.Added += f.Added
		view.Removed += f.Removed
		if p.Action == "summary" {
			return
		}
		view.CanUndoAll = view.CanUndoAll && f.protected() && !diff.truncated
		data, _ := json.Marshal(f.changeFile)
		size += len(data) + 1
		if size > 192<<10 {
			view.Truncated = true
			view.Skipped++
			return
		}
		if show {
			f.CanUndo = owner && f.protected() && !diff.truncated && applyChangeUndo(workspace, f.changeFile, f.guard, f.old, f.now, false) == nil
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

// The caller holds the thread lock and BEGIN IMMEDIATE. Recompute the decision
// from the database, never from the page's diff or its eligibility flag.
func reviewConversationFile(tx *sql.Tx, workspace string, p params) (any, error) {
	var ready bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM chats c JOIN change_turns t ON t.chat=c.id AND t.revision=c.revision
 WHERE c.id=? AND c.revision=? AND c.active=0 AND t.baseline IS NULL)`, p.Thread, p.Revision).Scan(&ready)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, errors.New("对话已更新或正在回复，请刷新后重试")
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
	state := "kept"
	if p.Action == "undo" {
		var owner bool
		if err = tx.QueryRow(changeReviewCurrent, p.Thread, p.Revision).Scan(&owner); err != nil {
			return nil, err
		}
		budget := changeDiffBudget
		if !owner || !file.protected() || changeDiff(file.changeFile, file.old, file.now, &budget, true).truncated {
			return nil, errChangeConflict
		}
		state = "undone"
	}
	_, err = tx.Exec(`INSERT INTO change_review(chat,revision,path,review) VALUES(?,?,?,?)
 ON CONFLICT(chat,revision,path) DO UPDATE SET review=excluded.review,guard=''`, p.Thread, file.last, file.Path, state)
	if err != nil {
		return nil, err
	}
	if p.Action == "undo" {
		if err = applyChangeUndo(workspace, file.changeFile, file.guard, file.old, file.now, true); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		if p.Action == "undo" {
			return nil, errors.New("文件已恢复，但审阅状态保存失败，请检查文件")
		}
		return nil, err
	}
	return true, nil
}

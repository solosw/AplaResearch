package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
)

const changeReviewLimit = 48 << 10

// Old snapshots have no file identity or redaction marker and cannot be undone.
// Invalidate the workspace's undo slot as soon as a new prompt commits, even if
// that prompt cannot capture a baseline or is subsequently deleted.
const changeReviewSchema = `
 CREATE TABLE IF NOT EXISTS change_review (
 chat TEXT NOT NULL, revision INTEGER NOT NULL, path TEXT NOT NULL,
 guard TEXT NOT NULL DEFAULT '',review TEXT NOT NULL DEFAULT '',PRIMARY KEY(chat,revision,path));
 CREATE TABLE IF NOT EXISTS change_live (
 chat TEXT NOT NULL, revision INTEGER NOT NULL, path TEXT NOT NULL, status TEXT NOT NULL,
 binary INTEGER NOT NULL, old TEXT NOT NULL, new TEXT NOT NULL, PRIMARY KEY(chat,revision,path));
 CREATE TABLE IF NOT EXISTS change_live_info (
 chat TEXT NOT NULL, revision INTEGER NOT NULL, path TEXT NOT NULL, guard TEXT NOT NULL, fingerprint BLOB NOT NULL,
 token TEXT NOT NULL, PRIMARY KEY(chat,revision,path));
 CREATE TRIGGER IF NOT EXISTS change_live_info_clear AFTER DELETE ON change_live BEGIN
 DELETE FROM change_live_info WHERE chat=OLD.chat AND revision=OLD.revision AND path=OLD.path;
 END;
 CREATE TABLE IF NOT EXISTS change_final_token (
 chat TEXT NOT NULL, revision INTEGER NOT NULL, path TEXT NOT NULL, token TEXT NOT NULL,
 PRIMARY KEY(chat,revision,path));
 CREATE TRIGGER IF NOT EXISTS change_final_next AFTER UPDATE OF revision ON chats BEGIN
 DELETE FROM change_final_token WHERE chat=OLD.id;
 END;
 CREATE TRIGGER IF NOT EXISTS change_final_delete AFTER DELETE ON chats BEGIN
 DELETE FROM change_final_token WHERE chat=OLD.id;
 END;
 CREATE TABLE IF NOT EXISTS change_rebase (
 serial INTEGER PRIMARY KEY AUTOINCREMENT, chat TEXT NOT NULL, revision INTEGER NOT NULL, path TEXT NOT NULL,
 content BLOB, UNIQUE(chat,revision,path));
 CREATE TRIGGER IF NOT EXISTS change_rebase_finish AFTER UPDATE OF baseline ON change_turns WHEN NEW.baseline IS NULL BEGIN
 DELETE FROM change_rebase WHERE chat=OLD.chat AND revision=OLD.revision;
 END;
 CREATE TRIGGER IF NOT EXISTS change_rebase_delete AFTER DELETE ON change_turns BEGIN
 DELETE FROM change_rebase WHERE chat=OLD.chat AND revision=OLD.revision;
 END;
 CREATE TRIGGER IF NOT EXISTS change_live_finish AFTER UPDATE OF baseline ON change_turns WHEN NEW.baseline IS NULL BEGIN
 DELETE FROM change_live WHERE chat=OLD.chat AND revision=OLD.revision;
 END;
 CREATE TRIGGER IF NOT EXISTS change_live_delete AFTER DELETE ON change_turns BEGIN
 DELETE FROM change_live WHERE chat=OLD.chat AND revision=OLD.revision;
 END;
 CREATE TABLE IF NOT EXISTS change_owner (slot INTEGER PRIMARY KEY, chat TEXT NOT NULL, revision INTEGER NOT NULL);
 CREATE TRIGGER IF NOT EXISTS change_review_overlap AFTER INSERT ON change_review
 WHEN NEW.guard<>'' AND NOT EXISTS(SELECT 1 FROM change_owner WHERE chat=NEW.chat AND revision=NEW.revision) BEGIN
 UPDATE change_review SET guard='' WHERE chat=NEW.chat AND revision=NEW.revision AND path=NEW.path;
 END;
 CREATE TRIGGER IF NOT EXISTS change_new_chat AFTER INSERT ON chats WHEN NEW.active=1 BEGIN DELETE FROM change_owner; END;
 CREATE TRIGGER IF NOT EXISTS change_next_turn AFTER UPDATE OF revision ON chats BEGIN DELETE FROM change_owner; END;
 CREATE TRIGGER IF NOT EXISTS change_delete_file AFTER DELETE ON change_files BEGIN
 DELETE FROM change_review WHERE chat=OLD.chat AND revision=OLD.revision AND path=OLD.path;
 END;
 CREATE TRIGGER IF NOT EXISTS change_delete_owner AFTER DELETE ON chats BEGIN DELETE FROM change_owner WHERE chat=OLD.id; END;
`

const changeReviewCurrent = `SELECT EXISTS(SELECT 1 FROM change_owner o
 JOIN chats c ON c.id=o.chat AND c.revision=o.revision
 JOIN change_turns t ON t.chat=o.chat AND t.revision=o.revision
 WHERE o.chat=? AND o.revision=? AND t.baseline IS NULL AND NOT EXISTS(SELECT 1 FROM chats WHERE active=1)
 AND NOT EXISTS(SELECT 1 FROM change_turns WHERE chat=o.chat AND revision>o.revision))`

func claimChangeReview(db *sql.DB, s *changeSnapshot) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM change_owner"); err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO change_owner SELECT 1,id,revision FROM chats
 WHERE id=? AND revision=? AND active=1
 AND NOT EXISTS(SELECT 1 FROM chats WHERE id<>? AND active=1)
 AND NOT EXISTS(SELECT 1 FROM change_turns WHERE chat<>? AND baseline IS NOT NULL)`, s.thread, s.revision, s.thread, s.thread)
	if err != nil {
		return err
	}
	// A new prompt in another conversation invalidates earlier undo rights,
	// even if this conversation later becomes the sole owner again.
	if _, err = tx.Exec(`UPDATE change_review SET guard='' WHERE guard<>'' AND
 (chat<>? OR NOT EXISTS(SELECT 1 FROM change_owner WHERE chat=?))`, s.thread, s.thread); err != nil {
		return err
	}
	return tx.Commit()
}

type changeStamp struct {
	Parent, ID string
	Security   string `json:",omitempty"`
	Mode       os.FileMode
	Modified   int64
}

type changeGuard struct {
	Root string
	File changeStamp
}

var errChangeConflict = errors.New("无法安全撤销。文件、目录或权限已变化，或文件正在使用。")

func reviewablePath(rel string) bool {
	if !validChangePath(rel) {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(part, ".") || privateChangeName(part) {
			return false
		}
	}
	return true
}

func changeGuardFor(root string, file changeFile, a, b changeContent) string {
	if !reviewablePath(file.Path) {
		return ""
	}
	stamp := b.Stamp
	if file.Status == "deleted" {
		stamp = a.Stamp
	}
	if root == "" || stamp.ID == "" || file.Status == "modified" && (a.Stamp.ID == "" || a.Stamp.Parent != b.Stamp.Parent || a.Stamp.Mode != b.Stamp.Mode || a.Stamp.Security != b.Stamp.Security) {
		return ""
	}
	raw, _ := json.Marshal(changeGuard{Root: root, File: stamp})
	return string(raw)
}

// Only the explicit single-file review RPC calls this function. Never accept
// replacement text or a filesystem path other than the recorded relative key.
func reviewChange(workspace string, p params) (any, error) {
	if !validThread(p.Thread) || p.Revision <= 0 || !validChangePath(p.Value) || p.Folder != "" && p.Folder != workspace || p.Action != "keep" && p.Action != "undo" {
		return nil, errors.New("无效的审阅操作、文件路径或对话轮次")
	}
	db, err := changeDB(workspace)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if p.Kind != "conversation" {
		lock, err := threadLock(workspace, p.Thread)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
	}
	// historyDB uses BEGIN IMMEDIATE. A concurrent prompt cannot start between
	// the ownership check and the filesystem operation, even in another process.
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if p.Kind == "conversation" {
		return reviewConversationFile(tx, workspace, p)
	}
	file := changeFile{Path: p.Value}
	var old, now, guard string
	err = tx.QueryRow(`SELECT f.status,f.binary,f.old,f.new,COALESCE(r.guard,''),COALESCE(r.review,'')
 FROM change_files f JOIN change_turns t USING(chat,revision) LEFT JOIN change_review r USING(chat,revision,path)
 JOIN chats c ON c.id=f.chat AND c.revision=f.revision
 WHERE f.chat=? AND f.revision=? AND f.path=? AND c.active=0 AND t.baseline IS NULL
 AND NOT EXISTS(SELECT 1 FROM change_turns WHERE chat=f.chat AND revision>f.revision)`, p.Thread, p.Revision, p.Value).Scan(&file.Status, &file.Binary, &old, &now, &guard, &file.Review)
	if errors.Is(err, sql.ErrNoRows) || file.Review != "" {
		return nil, errors.New("请刷新后选择当前对话最新一轮中尚未审阅的文件")
	}
	if err != nil {
		return nil, err
	}
	state := "kept"
	if p.Action == "undo" {
		var current bool
		if err = tx.QueryRow(changeReviewCurrent, p.Thread, p.Revision).Scan(&current); err != nil {
			return nil, err
		}
		if !current || file.Binary || guard == "" || len(old) > changeReviewLimit || len(now) > changeReviewLimit || !reviewablePath(file.Path) {
			return nil, errors.New("此文件不满足安全撤销条件，请保留或手动检查")
		}
		state = "undone"
	}
	if _, err = tx.Exec(`INSERT INTO change_review(chat,revision,path,review) VALUES(?,?,?,?)
 ON CONFLICT(chat,revision,path) DO UPDATE SET review=excluded.review,guard=''`, p.Thread, p.Revision, p.Value, state); err != nil {
		return nil, err
	}
	return commitReview(tx, workspace, p, file, guard, old, now)
}

// A failed backup cleanup is reported to the caller, but the restored file
// must no longer be offered for undo.
type undoCleanupError struct{ error }

func commitReview(tx *sql.Tx, workspace string, p params, file changeFile, guard, old, now string) (any, error) {
	var warning error
	if p.Action == "undo" {
		warning = applyChangeUndo(workspace, file, guard, old, now, true)
		if _, ok := warning.(*undoCleanupError); warning != nil && !ok {
			return nil, warning
		}
	}
	if err := tx.Commit(); err != nil {
		if p.Action == "undo" {
			return nil, errors.Join(errors.New("文件已恢复，但审阅状态保存失败，请检查文件"), warning)
		}
		return nil, err
	}
	if warning != nil {
		return nil, warning
	}
	return true, nil
}

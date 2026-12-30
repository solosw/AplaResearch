package main

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	changeMaxFile    = 512 << 10
	changeMaxBytes   = 16 << 20
	changeMaxEntries = 8192
	changeMaxPath    = 1024
)

type changeSnapshot struct {
	workspace, thread string
	revision          int
	root              os.FileInfo
	initial           *changeTree
}

type changeContent struct {
	Text   string
	Binary bool
	Stamp  changeStamp
}

type changeTree struct {
	rootID         string
	Files          map[string]changeContent
	Ignored        map[string]bool
	Limited        bool
	entries, bytes int
	deadline       time.Time
	buf            []byte
	hashes         map[string][sha256.Size]byte
	previous       map[string][sha256.Size]byte
	live           map[string]bool
	serial         int64
}

func validChangePath(name string) bool {
	if len(name) > changeMaxPath || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\u2028\u2029") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	return true
}

func privateChangeName(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case ".git", ".hg", ".svn", ".bzr", ".cache", ".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache",
		"node_modules", "vendor", "target", "build", "dist", "out", "coverage", ".next", ".nuxt", ".gradle", ".dart_tool", ".turbo", "deriveddata", ".ds_store",
		".ssh", ".aws", ".gnupg", ".kube", ".docker", ".config", ".netrc", ".npmrc", ".pypirc", ".git-credentials", ".gitconfig", ".bash_history", ".zsh_history",
		"auth.json", "agents.json", "mcp.json", ".mcp.json", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "kubeconfig":
		return true
	}
	switch path.Ext(n) {
	case ".pem", ".key", ".pfx", ".p12", ".jks", ".keystore", ".env", ".sqlite", ".sqlite3", ".db", ".log", ".pyc":
		return true
	}
	return strings.HasPrefix(n, ".env") || strings.Contains(n, "credential") || strings.Contains(n, "secret") || strings.Contains(n, "password") || strings.HasPrefix(n, "token.")
}

// Run history redaction before persisting even the temporary baseline. Avoid
// scanning ordinary source files with the credential regexp on every prompt.
func changeText(text string) string {
	lower := strings.ToLower(text)
	for _, hint := range []string{"passw", "secret", "api_key", "api-key", "apikey", "token", "authorization", "bearer", "basic", "sk-", "ghp_", "github_pat_", "密码", "密钥", "令牌"} {
		if strings.Contains(lower, hint) {
			return archiveText(text)
		}
	}
	if strings.Contains(lower, "@") && strings.Contains(lower, "://") {
		return archiveText(text)
	}
	return text
}

// Pin directories and verify file identity again after open to reject link swaps.
func (tree *changeTree) capture(dir *os.Root, name, rel string, info os.FileInfo, parent string) bool {
	if info.Size() < 0 || info.Size() > changeMaxFile || info.Size() > int64(changeMaxBytes-tree.bytes) {
		return false
	}
	f, err := dir.OpenFile(name, changeReadFlags, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || !changeOpened(f, current) {
		return false
	}
	// Probe one byte past the stat size so a concurrent grow is skipped too.
	size := int(info.Size())
	if cap(tree.buf) < size+1 {
		tree.buf = make([]byte, min(changeMaxFile+1, max(size+1, 2*cap(tree.buf))))
	}
	n, err := io.ReadFull(f, tree.buf[:size+1])
	if n != size || err != io.ErrUnexpectedEOF && err != io.EOF {
		return false
	}
	tree.bytes += n
	data := tree.buf[:n]
	binary := !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0
	if !binary && bytes.Contains(data, []byte("PRIVATE KEY-----")) {
		return false
	}
	var sum [sha256.Size]byte
	if tree.hashes != nil || binary {
		sum = sha256.Sum256(data)
	}
	if tree.hashes != nil {
		// A replacement with identical text still invalidates a displayed review.
		fingerprint := sha256.Sum256(fmt.Appendf(sum[:], "|%s|%s|%d|%d", parent, changeIdentity(f, current), current.Mode(), current.ModTime().UnixNano()))
		tree.hashes[rel] = fingerprint
		if old, ok := tree.previous[rel]; ok && old == fingerprint {
			return true
		}
	}
	if binary {
		tree.Files[rel] = changeContent{Text: fmt.Sprintf("%x", sum), Binary: true}
	} else {
		content := changeContent{Text: changeText(string(data))}
		if content.Text == string(data) && len(data) <= changeReviewLimit {
			content.Stamp = changeFileStamp(f, current, parent)
		}
		tree.Files[rel] = content
	}
	return true
}

func (tree *changeTree) walk(dir *os.Root, prefix string, depth int) bool {
	f, err := dir.Open(".")
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false
	}
	parent := changeIdentity(f, info)
	if depth == 0 {
		tree.rootID = parent
	}
	for !tree.Limited {
		names, err := f.Readdirnames(128)
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		for _, name := range names {
			tree.entries++
			if tree.Limited || tree.entries > changeMaxEntries || time.Now().After(tree.deadline) {
				tree.Limited = true
				return true
			}
			rel := prefix + name
			if privateChangeName(name) || !validChangePath(rel) {
				tree.Ignored[rel] = true
				continue
			}
			info, err := dir.Lstat(name)
			ok := false
			if err == nil && changeEntry(info) {
				if info.IsDir() {
					if depth < 32 {
						if child, err := dir.OpenRoot(name); err == nil {
							opened, err := child.Stat(".")
							ok = err == nil && os.SameFile(info, opened) && tree.walk(child, rel+"/", depth+1)
							child.Close()
						}
					}
				} else {
					ok = tree.capture(dir, name, rel, info, parent)
				}
			}
			if !ok {
				tree.Ignored[rel] = true
			}
		}
	}
	return true
}

// Missing entries below an unreadable subtree or after a cutoff are unknown,
// never evidence that an Agent created or deleted those files.
func (tree *changeTree) absent(name string) bool {
	if tree.Limited {
		return false
	}
	for p := name; p != "."; p = path.Dir(p) {
		if tree.Ignored[p] {
			return false
		}
	}
	return true
}

func (s *changeSnapshot) scan(tree *changeTree) error {
	dir, err := os.OpenRoot(s.workspace)
	if err != nil {
		return err
	}
	defer dir.Close()
	current, err := dir.Stat(".")
	if err != nil || !os.SameFile(s.root, current) {
		return errors.New("工作区已被替换，无法比较变更")
	}
	tree.Files = make(map[string]changeContent)
	tree.Ignored = make(map[string]bool)
	tree.deadline = time.Now().Add(time.Second)
	if !tree.walk(dir, "", 0) {
		return errors.New("无法读取工作区快照")
	}
	return nil
}

func changeDB(workspace string) (*sql.DB, error) {
	if !filepath.IsAbs(workspace) {
		return nil, errors.New("请先打开工作区")
	}
	project, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, err
	}
	data, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	data, err = filepath.EvalSymlinks(data)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(project, data); err == nil && filepath.IsLocal(rel) {
		return nil, errors.New("插件数据目录位于工作区内，已停用文件快照")
	}
	// The plugin data directory is trusted, but an existing linked history
	// directory could point into the project or another user's files.
	dir := historyDir(workspace)
	for _, name := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "history.db")} {
		info, err := os.Lstat(name)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil && !changeEntry(info) {
			return nil, errors.New("快照目录或数据库不能是链接")
		}
	}
	db, err := historyDB(workspace)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS change_turns (
 chat TEXT NOT NULL, revision INTEGER NOT NULL, baseline BLOB, skipped INTEGER NOT NULL, limited INTEGER NOT NULL, PRIMARY KEY(chat,revision));
 CREATE TABLE IF NOT EXISTS change_files (
 chat TEXT NOT NULL, revision INTEGER NOT NULL, path TEXT NOT NULL, status TEXT NOT NULL,
 added INTEGER NOT NULL, removed INTEGER NOT NULL, binary INTEGER NOT NULL, old TEXT NOT NULL, new TEXT NOT NULL,
 PRIMARY KEY(chat,revision,path));
 CREATE TRIGGER IF NOT EXISTS delete_chat_changes AFTER DELETE ON chats BEGIN
 DELETE FROM change_files WHERE chat=OLD.id;
 DELETE FROM change_turns WHERE chat=OLD.id;
 END;` + changeReviewSchema + changeSummarySchema)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func beginChanges(workspace, thread string, revision int) (*changeSnapshot, error) {
	if !validThread(thread) || revision <= 0 || !filepath.IsAbs(workspace) {
		return nil, errors.New("无效的工作区或对话轮次")
	}
	root, err := os.Lstat(workspace)
	if err != nil || !root.IsDir() || !changeEntry(root) {
		return nil, errors.New("无法读取工作区目录")
	}
	s := &changeSnapshot{workspace: workspace, thread: thread, revision: revision, root: root}
	db, err := changeDB(workspace)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err = claimChangeReview(db, s); err != nil {
		return nil, err
	}
	tree := &changeTree{hashes: make(map[string][sha256.Size]byte)}
	if err = s.scan(tree); err != nil {
		return nil, err
	}
	var baseline bytes.Buffer
	writer, _ := flate.NewWriter(&baseline, flate.BestSpeed)
	enc := json.NewEncoder(writer)
	enc.SetEscapeHTML(false)
	// This temporary blob belongs to this turn only. Encode records separately
	// so json never buffers the entire uncompressed workspace at once.
	if err = enc.Encode(changeTree{Ignored: tree.Ignored, Limited: tree.Limited}); err != nil {
		return nil, err
	}
	for name, content := range tree.Files {
		if err = enc.Encode(name); err != nil {
			return nil, err
		}
		if err = enc.Encode(content); err != nil {
			return nil, err
		}
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	// A thread can have only one writer. Discard abandoned, incomplete snapshots
	// on a later turn, never compare them against an unrelated final state.
	if _, err = db.Exec("DELETE FROM change_turns WHERE chat=? AND revision<? AND baseline IS NOT NULL", thread, revision); err != nil {
		return nil, err
	}
	_, err = db.Exec("INSERT INTO change_turns VALUES(?,?,?,?,?)", thread, revision, baseline.Bytes(), len(tree.Ignored), tree.Limited)
	if err != nil {
		return nil, err
	}
	s.initial = &changeTree{hashes: tree.hashes, Ignored: tree.Ignored, Limited: tree.Limited}
	return s, nil
}

type changeFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary"`
	Review  string `json:"review"`
	CanUndo bool   `json:"canUndo"`
	Token   string `json:"token,omitempty"`
}

func (s *changeSnapshot) readBaseline(db *sql.DB, after *changeTree) (*changeTree, error) {
	var raw []byte
	if err := db.QueryRow("SELECT baseline FROM change_turns WHERE chat=? AND revision=? AND baseline IS NOT NULL", s.thread, s.revision).Scan(&raw); err != nil {
		return nil, err
	}
	reader := flate.NewReader(bytes.NewReader(raw))
	defer reader.Close()
	dec := json.NewDecoder(io.LimitReader(reader, 128<<20))
	var before changeTree
	if err := dec.Decode(&before); err != nil {
		return nil, err
	}
	before.Files = make(map[string]changeContent)
	var skip json.RawMessage
	for range s.initial.hashes {
		var name string
		if err := dec.Decode(&name); err != nil {
			return nil, err
		}
		if _, ok := s.initial.hashes[name]; !ok {
			return nil, errors.New("变更快照路径不匹配")
		}
		// Only live scans omit unchanged bodies. Reuse one buffer for those
		// values. The final scan compares the original redacted strings.
		if after.unchanged(name) {
			if err := dec.Decode(&skip); err != nil {
				return nil, err
			}
			continue
		}
		var content changeContent
		if err := dec.Decode(&content); err != nil {
			return nil, err
		}
		before.Files[name] = content
	}
	// A decision made while this turn was running replaces just this path's
	// baseline. An absent file is represented by SQL NULL, not an empty body.
	rows, err := db.Query("SELECT path,content FROM change_rebase WHERE chat=? AND revision=?", s.thread, s.revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var data []byte
		if err := rows.Scan(&name, &data); err != nil {
			return nil, err
		}
		if after.unchanged(name) {
			continue
		}
		delete(before.Files, name)
		if data != nil {
			var content changeContent
			if err := json.Unmarshal(data, &content); err != nil {
				return nil, err
			}
			before.Files[name] = content
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A case-only rename on Windows aliases the original name. Neither
	// half of that rename can safely be undone as a separate file.
	if runtime.GOOS == "windows" {
		missing := make(map[string]string)
		for name := range before.Files {
			if _, exists := after.Files[name]; !exists {
				missing[strings.ToUpper(name)] = name
			}
		}
		for name, content := range after.Files {
			if from, ok := missing[strings.ToUpper(name)]; ok {
				old := before.Files[from]
				old.Stamp, content.Stamp = changeStamp{}, changeStamp{}
				before.Files[from], after.Files[name] = old, content
			}
		}
	}
	return &before, nil
}

func (s *changeSnapshot) finish() error {
	db, err := changeDB(s.workspace)
	if err != nil {
		return err
	}
	defer db.Close()
	for {
		err := s.finishScan(db)
		if !errors.Is(err, errReviewDuringScan) {
			return err
		}
	}
}

func (s *changeSnapshot) finishScan(db *sql.DB) error {
	// Always recapture full contents and undo stamps, independent of live samples.
	after := &changeTree{hashes: make(map[string][sha256.Size]byte)}
	if err := s.scanWithReviews(db, after); err != nil {
		return err
	}
	before, err := s.readBaseline(db, after)
	if err != nil {
		return err
	}
	paths := make([]string, 0)
	for name, old := range before.Files {
		if now, ok := after.Files[name]; ok && (old.Text != now.Text || old.Binary != now.Binary) || !ok && after.absent(name) {
			paths = append(paths, name)
		}
	}
	for name := range after.Files {
		if _, ok := before.Files[name]; !ok && before.absent(name) {
			paths = append(paths, name)
		}
	}
	slices.Sort(paths)
	for name := range after.Ignored {
		before.Ignored[name] = true
	}
	skipped := len(before.Ignored)
	limited := before.Limited || after.Limited
	if limited {
		skipped++
	}
	// Compute counts before taking the SQLite write lock so other conversations
	// can keep streaming. The completed transaction retains only changed files.
	type record struct {
		changeFile
		old, new string
		guard    string
	}
	var records []record
	budget := changeDiffBudget
	for _, name := range paths {
		a, present := before.Files[name]
		b, exists := after.Files[name]
		item := record{changeFile: changeFile{Path: name, Status: "modified", Binary: a.Binary || b.Binary}}
		if !present {
			item.Status = "added"
		} else if !exists {
			item.Status = "deleted"
		}
		if !item.Binary {
			item.old, item.new = a.Text, b.Text
			result := changeDiff(item.changeFile, item.old, item.new, &budget, false)
			item.Added, item.Removed = result.added, result.removed
			limited = limited || result.truncated
			if !result.truncated && !before.Limited && !after.Limited {
				item.guard = changeGuardFor(after.rootID, item.changeFile, a, b)
			}
		}
		records = append(records, item)
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.checkReviews(tx, after); err != nil {
		return err
	}
	// A confirmation may outlive the turn. Preserve only the generation of
	// matching samples before clearing the live rows and their fingerprints.
	carry, err := tx.Prepare(`INSERT INTO change_final_token
 SELECT chat,revision,path,token FROM change_live_info
 WHERE chat=? AND revision=? AND path=? AND fingerprint=?`)
	if err != nil {
		return err
	}
	defer carry.Close()
	for _, item := range records {
		fingerprint := after.hashes[item.Path]
		if _, err = carry.Exec(s.thread, s.revision, item.Path, fingerprint[:]); err != nil {
			return err
		}
	}
	updated, err := tx.Exec("UPDATE change_turns SET baseline=NULL,skipped=?,limited=? WHERE chat=? AND revision=? AND baseline IS NOT NULL", skipped, limited, s.thread, s.revision)
	if err != nil {
		return err
	}
	if n, err := updated.RowsAffected(); err != nil || n != 1 {
		return errors.New("变更快照已失效")
	}
	insert, err := tx.Prepare("INSERT INTO change_files VALUES(?,?,?,?,?,?,?,?,?)")
	if err != nil {
		return err
	}
	defer insert.Close()
	saveGuard, err := tx.Prepare("INSERT INTO change_review(chat,revision,path,guard) VALUES(?,?,?,?)")
	if err != nil {
		return err
	}
	defer saveGuard.Close()
	for _, item := range records {
		if item.guard != "" {
			if _, err = saveGuard.Exec(s.thread, s.revision, item.Path, item.guard); err != nil {
				return err
			}
		}
		if _, err = insert.Exec(s.thread, s.revision, item.Path, item.Status, item.Added, item.Removed, item.Binary, item.old, item.new); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func readChanges(workspace string, p params) (any, error) {
	if !validThread(p.Thread) || p.Revision < 0 || p.Value != "" && !validChangePath(p.Value) {
		return nil, errors.New("无效的对话、轮次或相对路径")
	}
	db, err := changeDB(workspace)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var skipped int
	var pending, limited bool
	err = db.QueryRow(`SELECT revision, skipped, limited, baseline IS NOT NULL FROM change_turns
 WHERE chat=? AND (?=0 OR revision=?) ORDER BY revision DESC LIMIT 1`, p.Thread, p.Revision, p.Revision).Scan(&p.Revision, &skipped, &limited, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("此轮没有文件快照")
	}
	if err != nil {
		return nil, err
	}
	if p.Action == "summary" && p.Value == "" {
		// The collapsed composer needs counts only, without paths, file bodies or undo checks.
		var count, added, removed int
		err = db.QueryRow("SELECT count(*),coalesce(sum(added),0),coalesce(sum(removed),0) FROM change_files WHERE chat=? AND revision=?", p.Thread, p.Revision).Scan(&count, &added, &removed)
		if err != nil {
			return nil, err
		}
		return map[string]any{"thread": p.Thread, "revision": p.Revision, "pending": pending, "count": count, "added": added, "removed": removed, "truncated": limited}, nil
	}
	if p.Value != "" {
		file := changeFile{Path: p.Value}
		var old, now string
		if err = db.QueryRow("SELECT status,binary,old,new FROM change_files WHERE chat=? AND revision=? AND path=?", p.Thread, p.Revision, p.Value).Scan(&file.Status, &file.Binary, &old, &now); err != nil {
			return nil, errors.New("没有该文件的变更记录")
		}
		var diff changePatch
		if !file.Binary {
			budget := changeDiffBudget
			diff = changeDiff(file, old, now, &budget, true)
		}
		return map[string]any{"path": file.Path, "revision": p.Revision, "diff": diff.text, "binary": file.Binary, "truncated": diff.truncated}, nil
	}
	var latest bool
	if err = db.QueryRow(changeReviewCurrent, p.Thread, p.Revision).Scan(&latest); err != nil {
		return nil, err
	}
	if latest {
		if lock, err := threadLock(workspace, p.Thread); err == nil {
			lock.Close()
		} else {
			latest = false
		}
	}
	rows, err := db.Query(`SELECT f.path,status,added,removed,binary,COALESCE(review,''), COALESCE(guard,''),
 CASE WHEN ? AND guard<>'' THEN f.new ELSE '' END
 FROM change_files f LEFT JOIN change_review USING(chat,revision,path) WHERE f.chat=? AND f.revision=? ORDER BY f.path`, latest, p.Thread, p.Revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []changeFile{}
	size := 0
	for rows.Next() {
		var f changeFile
		var guard, now string
		if err = rows.Scan(&f.Path, &f.Status, &f.Added, &f.Removed, &f.Binary, &f.Review, &guard, &now); err != nil {
			return nil, err
		}
		if latest && f.Review == "" && guard != "" && size <= 512<<10 {
			f.CanUndo = applyChangeUndo(workspace, f, guard, "", now, false) == nil
		}
		data, _ := json.Marshal(f)
		size += len(data) + 1
		if size > 512<<10 {
			skipped++
			limited = true
			continue
		}
		files = append(files, f)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return map[string]any{"thread": p.Thread, "revision": p.Revision, "pending": pending, "files": files, "skipped": skipped, "truncated": limited}, nil
}

// Package state stores host and plugin JSON in Config/state.vscdb.
package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"

	_ "modernc.org/sqlite"
)

const schema = `CREATE TABLE IF NOT EXISTS host_state (
 key TEXT PRIMARY KEY, value BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS ssh_passwords (
 account TEXT PRIMARY KEY, password TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS plugin_state (
 plugin_id TEXT NOT NULL, workspace TEXT NOT NULL, key TEXT NOT NULL, value BLOB NOT NULL,
 PRIMARY KEY (plugin_id, workspace, key)
);`

func checkFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	single, err := singleLink(path, info)
	if err != nil {
		return nil, err
	}
	if !single {
		return nil, fmt.Errorf("linked file: %s", path)
	}
	return info, nil
}

func open(ctx context.Context, configDir string) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(configDir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a directory: %s", dir)
	}
	path := filepath.Join(dir, "state.vscdb")
	// Never open and close an existing database outside SQLite. On Unix this
	// would release the process's SQLite file locks on other connections.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := checkFile(path + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if suffix == "" && runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			if err := os.Chmod(path, 0600); err != nil {
				return nil, err
			}
		}
	}
	p := filepath.ToSlash(path)
	if p[0] != '/' { // Drive-letter paths must use file:///C:/...
		p = "/" + p
	}
	uri := url.URL{Scheme: "file", Path: p, RawQuery: "mode=rw&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func hostKey(key string) bool {
	return key == "desktop" || key == "workspaces" || key == "enabled"
}

const readHost = "SELECT value FROM host_state WHERE key = ?"

// Read imports a legacy file only when the corresponding database row is absent.
func Read(configDir, key string, dest any) error {
	if !hostKey(key) {
		return fmt.Errorf("unknown state key %q", key)
	}
	db, err := open(context.Background(), configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	var data []byte
	err = db.QueryRow(readHost, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		data, err = migrate(db, configDir, key, dest)
	}
	if err != nil {
		return err
	}
	return decodeHost(data, dest)
}

func decodeHost(data []byte, dest any) error {
	if b := bytes.TrimSpace(data); len(b) == 0 || b[0] != '{' {
		return errors.New("configuration must be a JSON object")
	}
	return json.Unmarshal(data, dest)
}

func migrate(db *sql.DB, configDir, key string, dest any) ([]byte, error) {
	dir, err := os.OpenRoot(configDir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := key + ".json"
	_, err = checkFile(filepath.Join(configDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	data, err := dir.ReadFile(name)
	if err != nil {
		return nil, err
	}
	// Validate separately so a concurrent winner's data cannot inherit fields
	// from a losing migration. Do file I/O and decoding outside the transaction.
	v := reflect.ValueOf(dest)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, os.ErrInvalid
	}
	if err := decodeHost(data, reflect.New(v.Type().Elem()).Interface()); err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT OR IGNORE INTO host_state(key,value) VALUES(?,?)", key, data); err != nil {
		return nil, err
	}
	if err := tx.QueryRow(readHost, key).Scan(&data); err != nil {
		return nil, err
	}
	return data, tx.Commit()
}

func Write(configDir, key string, value any) error {
	if !hostKey(key) {
		return fmt.Errorf("unknown state key %q", key)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	db, err := open(context.Background(), configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO host_state(key,value) VALUES(?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, data)
	return err
}

// SSH passwords are plaintext desktop data, separate from preferences and plugin storage.
func ReadSSHPassword(configDir, account string) ([]byte, error) {
	db, err := open(context.Background(), configDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var password []byte
	err = db.QueryRow("SELECT password FROM ssh_passwords WHERE account = ?", account).Scan(&password)
	return password, err
}

func SaveSSHPassword(configDir, account string, password []byte) error {
	db, err := open(context.Background(), configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO ssh_passwords(account, password) VALUES(?, ?)", account, string(password))
	return err
}

func DeleteSSHPassword(configDir, account string) error {
	db, err := open(context.Background(), configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA secure_delete = ON"); err != nil {
		return err
	}
	_, err = db.Exec("DELETE FROM ssh_passwords WHERE account = ?", account)
	return err
}

// Get distinguishes a stored JSON null from a missing key. An empty workspace
// selects the plugin's global state.
func Get(ctx context.Context, configDir, pluginID, workspace, key string) (json.RawMessage, bool, error) {
	db, err := open(ctx, configDir)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	var data []byte
	err = db.QueryRowContext(ctx, `SELECT value FROM plugin_state WHERE plugin_id=? AND workspace=? AND key=?`, pluginID, workspace, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !json.Valid(data) {
		return nil, false, errors.New("invalid plugin state JSON")
	}
	return data, true, nil
}

func Set(ctx context.Context, configDir, pluginID, workspace, key string, value json.RawMessage) error {
	if !json.Valid(value) {
		return errors.New("invalid plugin state JSON")
	}
	db, err := open(ctx, configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `INSERT INTO plugin_state(plugin_id,workspace,key,value) VALUES(?,?,?,?)
 ON CONFLICT(plugin_id,workspace,key) DO UPDATE SET value=excluded.value`, pluginID, workspace, key, []byte(value))
	return err
}

func Delete(ctx context.Context, configDir, pluginID, workspace, key string) error {
	db, err := open(ctx, configDir)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `DELETE FROM plugin_state WHERE plugin_id=? AND workspace=? AND key=?`, pluginID, workspace, key)
	return err
}

func Keys(ctx context.Context, configDir, pluginID, workspace string) ([]string, error) {
	db, err := open(ctx, configDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT key FROM plugin_state WHERE plugin_id=? AND workspace=? ORDER BY key`, pluginID, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

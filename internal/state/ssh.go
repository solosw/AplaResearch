package state

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
)

// SSH credentials belong to the desktop even when the core is remote.
func openSSH() (*sql.DB, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"AplaResearch", "Config"} {
		dir = filepath.Join(dir, name)
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("invalid SSH configuration directory")
		}
	}
	return open(context.Background(), dir)
}

// SSHHeader returns nil before initialization. With concurrent creators,
// only the winning header is saved and all callers must authenticate it.
func SSHHeader(candidate []byte) ([]byte, error) {
	db, err := openSSH()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if candidate != nil {
		_, err = db.Exec(`INSERT INTO ssh_vault(id,header)
 SELECT 1,? WHERE NOT EXISTS (SELECT 1 FROM ssh_credentials)
 ON CONFLICT(id) DO NOTHING`, candidate)
		if err != nil {
			return nil, err
		}
	}
	var header []byte
	var exists, occupied bool
	err = db.QueryRow(`SELECT (SELECT header FROM ssh_vault WHERE id=1),
 EXISTS (SELECT 1 FROM ssh_vault), EXISTS (SELECT 1 FROM ssh_credentials)`).Scan(&header, &exists, &occupied)
	if err == nil && len(header) == 0 && (exists || occupied) {
		return nil, errors.New("missing SSH vault header")
	}
	return header, err
}

func SSHCredential(account string) ([]byte, error) {
	db, err := openSSH()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var data []byte
	err = db.QueryRow("SELECT ciphertext FROM ssh_credentials WHERE account=?", account).Scan(&data)
	return data, err
}

// Reject writes from a window unlocked before the database was replaced.
func PutSSHCredential(account string, header, ciphertext, previous []byte) error {
	db, err := openSSH()
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := db.Exec(`INSERT INTO ssh_credentials(account,ciphertext)
 SELECT ?,? FROM ssh_vault WHERE id=1 AND header=?
 AND (SELECT ciphertext FROM ssh_credentials WHERE account=?) IS ?
 ON CONFLICT(account) DO UPDATE SET ciphertext=excluded.ciphertext`, account, ciphertext, header, account, previous)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return errors.New("SSH vault or credential changed")
	}
	return err
}

func DeleteSSHCredential(account string) error {
	db, err := openSSH()
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec("DELETE FROM ssh_credentials WHERE account=?", account)
	return err
}

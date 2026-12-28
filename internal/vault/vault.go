// Package vault encrypts SSH credentials in the desktop SQLite database.
package vault

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrNotFound = errors.New("SSH credential not found")
	errAccount  = errors.New("invalid SSH credential account")
)

func validAccount(account string) bool {
	return strings.TrimSpace(account) != "" && !strings.ContainsRune(account, 0) && utf8.ValidString(account)
}

// Get reads an old macOS Keychain password for migration only.
func Get(account string) (string, error) {
	if !validAccount(account) {
		return "", errAccount
	}
	return get(account)
}

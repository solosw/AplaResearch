// Package vault stores AplaResearch SSH passwords in the local macOS keychain.
package vault

import (
	"errors"
	"strings"
	"unicode/utf8"
)

var (
	ErrNotFound = errors.New("SSH password not found in keychain")
	errAccount  = errors.New("invalid SSH keychain account")
)

func validAccount(account string) bool {
	return strings.TrimSpace(account) != "" && !strings.ContainsRune(account, 0) && utf8.ValidString(account)
}

// Get returns ErrNotFound if the account has no stored password.
func Get(account string) (string, error) {
	if !validAccount(account) {
		return "", errAccount
	}
	return get(account)
}

// Put adds or replaces the password for exactly this account.
func Put(account, password string) error {
	if !validAccount(account) {
		return errAccount
	}
	return put(account, password)
}

// Delete succeeds if the account is already absent.
func Delete(account string) error {
	if !validAccount(account) {
		return errAccount
	}
	err := remove(account)
	if err == ErrNotFound {
		return nil
	}
	return err
}

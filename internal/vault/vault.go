// Package vault stores SSH key passphrases in the local OS credential store.
package vault

import "errors"

var ErrNotFound = errors.New("SSH credential not found")

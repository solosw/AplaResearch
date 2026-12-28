package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"

	"aplaresearch/internal/state"
	"golang.org/x/crypto/argon2"
)

// Version 1 uses Argon2id (3 passes, 64 MiB, 4 lanes). The header contains
// the version, salt and a random AES-256 key wrapped with AES-GCM. Go's GCM
// with random nonces prepends a 12-byte nonce and appends a 16-byte tag.
const (
	version    = 1
	prefixSize = 1 + 16
	keySize    = 32
	headerSize = prefixSize + keySize + 12 + 16
)

// Store retains only the encrypted header and the unlocked data cipher.
type Store struct {
	header []byte
	data   cipher.AEAD
}

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func wrappingCipher(master string, salt []byte) (cipher.AEAD, error) {
	password := []byte(master)
	defer clear(password)
	key := argon2.IDKey(password, salt, 3, 64*1024, 4, keySize)
	defer clear(key)
	return gcm(key)
}

func readHeader() ([]byte, error) {
	header, err := state.SSHHeader(nil)
	if err != nil || header == nil {
		return nil, err
	}
	if len(header) != headerSize || header[0] != version {
		return nil, errors.New("invalid SSH vault header")
	}
	return header, nil
}

func Initialized() (bool, error) {
	header, err := readHeader()
	return header != nil, err
}

// Unlock authenticates the master password even if no credentials remain.
// Setting create permits initialization, never a reset of an existing vault.
func Unlock(master string, create bool) (*Store, error) {
	if strings.TrimSpace(master) == "" {
		return nil, errors.New("empty SSH vault password")
	}
	header, err := readHeader()
	if err != nil {
		return nil, err
	}
	var key []byte
	if header == nil {
		if !create {
			return nil, errors.New("SSH vault is not initialized")
		}
		prefix := make([]byte, prefixSize)
		prefix[0] = version
		rand.Read(prefix[1:])
		wrap, err := wrappingCipher(master, prefix[1:])
		if err != nil {
			return nil, err
		}
		key = make([]byte, keySize)
		defer clear(key)
		rand.Read(key)
		candidate := append(prefix, wrap.Seal(nil, nil, key, prefix)...)
		header, err = state.SSHHeader(candidate)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(header, candidate) {
			return Unlock(master, false)
		}
	} else {
		wrap, err := wrappingCipher(master, header[1:prefixSize])
		if err != nil {
			return nil, err
		}
		key, err = wrap.Open(nil, nil, header[prefixSize:], header[:prefixSize])
		if err != nil {
			return nil, errors.New("incorrect master password or damaged SSH vault")
		}
		defer clear(key)
	}
	data, err := gcm(key)
	if err != nil {
		return nil, err
	}
	return &Store{header, data}, nil
}

func (s *Store) Get(account string) ([]byte, error) {
	if !validAccount(account) {
		return nil, errAccount
	}
	ciphertext, err := state.SSHCredential(account)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.data.Open(nil, nil, ciphertext, []byte(account))
}

// A later save must not replace credentials changed or forgotten during the dial.
func (s *Store) PrepareWrite(account string) (func([]byte) error, error) {
	if !validAccount(account) {
		return nil, errAccount
	}
	before, err := state.SSHCredential(account)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return func(plain []byte) error {
		sealed := s.data.Seal(nil, nil, plain, []byte(account))
		return state.PutSSHCredential(account, s.header, sealed, before)
	}, nil
}

func (s *Store) Delete(account string) error { return DeleteStored(account) }

// DeleteStored allows forgetting a credential while the vault is locked.
func DeleteStored(account string) error {
	if !validAccount(account) {
		return errAccount
	}
	return state.DeleteSSHCredential(account)
}

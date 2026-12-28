package vault

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aplaresearch/internal/state"
)

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Fatal("could not isolate home")
	}
	return filepath.Join(home, "AplaResearch", "Config")
}

func TestRejectInvalidAccount(t *testing.T) {
	isolatedHome(t)
	store := new(Store)
	for _, account := range []string{"", " \t\n", "fixture\x00suffix", "\xff"} {
		if validAccount(account) {
			t.Fatal("invalid account passed validation")
		}
		if value, err := Get(account); value != "" || err != errAccount {
			t.Error("Get did not reject invalid account")
		}
		if _, err := store.Get(account); err != errAccount {
			t.Error("Store.Get did not reject invalid account")
		}
		if _, err := store.PrepareWrite(account); err != errAccount {
			t.Error("PrepareWrite did not reject invalid account")
		}
		if store.Delete(account) != errAccount {
			t.Error("Delete did not reject invalid account")
		}
	}
}

func saveCredential(s *Store, account, value string) error {
	write, err := s.PrepareWrite(account)
	if err != nil {
		return err
	}
	return write([]byte(value))
}

func TestStore(t *testing.T) {
	dir := isolatedHome(t)
	const master = "  fixture master 密码  "
	const account = "user@example:22#pin"
	const secret = "fixture-login-SSH-password"
	if ok, err := Initialized(); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, err := Unlock(master, false); err == nil {
		t.Fatal("created without consent")
	}
	if _, err := Unlock("  ", true); err == nil {
		t.Fatal("blank password")
	}
	s, err := Unlock(master, true)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := Initialized(); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := Unlock(strings.TrimSpace(master), true); err == nil {
		t.Fatal("reinitialized with another password")
	}
	if _, err := s.Get(account); err != ErrNotFound {
		t.Fatal(err)
	}
	first, err := s.PrepareWrite(account)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveCredential(s, account, secret); err != nil {
		t.Fatal(err)
	}
	if first([]byte("late")) == nil {
		t.Fatal("overwrote a concurrent insert")
	}
	late, err := s.PrepareWrite(account)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.SSHCredential(account)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveCredential(s, account, secret); err != nil {
		t.Fatal(err)
	}
	after, err := state.SSHCredential(account)
	if err != nil || bytes.Equal(before, after) {
		t.Fatal("ciphertext repeated", err)
	}
	if late([]byte("late")) == nil {
		t.Fatal("overwrote a concurrent update")
	}
	const pem = "-----BEGIN OPENSSH PRIVATE KEY-----"
	const passphrase = "fixture passphrase"
	key := pem + "\n" + strings.Repeat("a", 512<<10) + "\n" + passphrase
	if err := saveCredential(s, "key:"+account, key); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state.vscdb"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{master, secret, pem, passphrase} {
		if bytes.Contains(raw, []byte(value)) {
			t.Fatal("plaintext in database")
		}
	}
	again, err := Unlock(master, false)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{account: secret, "key:" + account: key} {
		if got, err := again.Get(id); err != nil || string(got) != want {
			t.Fatal("failed to decrypt", err)
		}
	}
	if err := state.PutSSHCredential("other", s.header, after, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("other"); err == nil || err == ErrNotFound || string(got) != "" {
		t.Fatal("accepted moved ciphertext")
	}
	prior := bytes.Clone(after)
	after[len(after)-1] ^= 1
	for _, damaged := range [][]byte{after, after[:1]} {
		if err := state.PutSSHCredential(account, s.header, damaged, prior); err != nil {
			t.Fatal(err)
		}
		prior = damaged
		if got, err := s.Get(account); err == nil || err == ErrNotFound || string(got) != "" {
			t.Fatal("accepted damaged ciphertext")
		}
	}
	if err := DeleteStored(account); err != nil {
		t.Fatal(err)
	}
	if _, err := again.Get(account); err != ErrNotFound {
		t.Fatal(err)
	}
	if err := s.Delete(account); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("key:" + account); err != nil || string(got) != key {
		t.Fatal("deleted unrelated account", err)
	}
}

func TestConcurrentUnlock(t *testing.T) {
	isolatedHome(t)
	var wg sync.WaitGroup
	var stores [2]*Store
	masters := []string{"first password", "second password"}
	for i := range masters {
		wg.Go(func() {
			store, err := Unlock(masters[i], true)
			if err == nil {
				stores[i] = store
			}
		})
	}
	wg.Wait()
	if (stores[0] == nil) == (stores[1] == nil) {
		t.Fatal("expected one winning master password")
	}
	for i, s := range stores {
		if s == nil {
			continue
		}
		if err := saveCredential(s, "fixture", "new"); err != nil {
			t.Fatal(err)
		}
		again, err := Unlock(masters[i], false)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := again.Get("fixture"); err != nil || string(got) != "new" {
			t.Fatal("winner could not decrypt", err)
		}
	}
}

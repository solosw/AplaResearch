package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSSHHeaderIntegrity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Fatal("could not isolate home")
	}
	dir := filepath.Join(home, "AplaResearch", "Config")
	for _, candidate := range []string{"first", "second"} {
		if got, err := SSHHeader([]byte(candidate)); err != nil || string(got) != "first" {
			t.Fatal("wrong header", err)
		}
	}
	if err := PutSSHCredential("account", []byte("first"), []byte("data"), nil); err != nil {
		t.Fatal(err)
	}
	if err := PutSSHCredential("account", []byte("old"), []byte("stale"), []byte("data")); err == nil {
		t.Fatal("stale writer replaced credential")
	}
	if _, ok, err := Get(t.Context(), dir, "ssh_credentials", "", "account"); ok || err != nil {
		t.Fatal("plugin read credential", err)
	}
	db, err := open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DELETE FROM ssh_vault"); err != nil {
		t.Fatal(err)
	}
	if _, err := SSHHeader([]byte("replacement")); err == nil {
		t.Fatal("recreated header over existing credentials")
	}
	if data, err := SSHCredential("account"); err != nil || string(data) != "data" {
		t.Fatal("lost credential", err)
	}
}

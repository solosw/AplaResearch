package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if s.Root != filepath.Join(os.Getenv("HOME"), "AplaResearch") {
		t.Fatal(s.Root)
	}
	for _, d := range []string{"Plugins", "Config", "Logs", "Data"} {
		if fi, err := os.Stat(filepath.Join(s.Root, d)); err != nil || !fi.IsDir() {
			t.Fatalf("%s: %v", d, err)
		}
	}
	return s
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestInstallAndEnable(t *testing.T) {
	s := openStore(t)
	if ps, err := s.Plugins(); err != nil || len(ps) != 0 {
		t.Fatal(ps, err)
	}
	src := t.TempDir()
	write(t, filepath.Join(src, "system"), "binary")
	if err := s.Install(src); err == nil {
		t.Fatal("missing manifest")
	}
	write(t, filepath.Join(src, "plugin.json"), `{"id":"system","name":"legacy","entry":"system","description":"legacy external plugin"}`)
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "system"), "new binary")
	if err := s.Install(src); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	ps, err := s.Plugins()
	if err != nil || len(ps) != 1 {
		t.Fatal(ps, err)
	}
	p := ps[0]
	if p.ID != "system" || p.Description == "" || p.Executable != filepath.Join(s.Root, "Plugins/system/system") || p.DataPath != filepath.Join(s.Root, "Data/system") || p.LogPath != filepath.Join(s.Root, "Logs/system.log") {
		t.Fatal(p)
	}
	if fi, err := os.Stat(p.DataPath); err != nil || !fi.IsDir() {
		t.Fatal(fi, err)
	}
	if b, err := os.ReadFile(p.Executable); err != nil || string(b) != "binary" {
		t.Fatal(string(b), err)
	}
	if s.Enabled(p.ID) {
		t.Fatal("enabled before opt-in")
	}
	for _, v := range []bool{true, false} {
		if err := s.SetEnabled(p.ID, v); err != nil {
			t.Fatal(err)
		}
		if s.Enabled(p.ID) != v {
			t.Fatal("stale status")
		}
		s, err = Open()
		if err != nil || s.Enabled(p.ID) != v {
			t.Fatal("status not persisted", err)
		}
	}
	if _, err := os.Lstat(filepath.Join(s.Root, "Config", "enabled.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected legacy enabled file", err)
	}
}

func TestEnabledMigration(t *testing.T) {
	s := openStore(t)
	if err := s.Install(externalPackage(t, "demo", "1")); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(s.Root, "Config", "enabled.json")
	write(t, legacy, `{"demo":true}`)
	if !s.Enabled("demo") {
		t.Fatal("legacy opt-in missing")
	}
	expectFile(t, legacy, `{"demo":true}`)
	write(t, legacy, "{")
	reopened, err := Open()
	if err != nil || !reopened.Enabled("demo") {
		t.Fatal("lost migrated opt-in", err)
	}
	if err := reopened.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	if enabled, err := s.readEnabled(); err != nil || enabled == nil || len(enabled) != 0 {
		t.Fatal("expected empty enabled map", enabled, err)
	}
	expectFile(t, legacy, "{")
}

func TestInvalidEnabledMigration(t *testing.T) {
	for _, body := range []string{"{", "null", `{"demo":"true"}`} {
		t.Run(body, func(t *testing.T) {
			s := openStore(t)
			legacy := filepath.Join(s.Root, "Config", "enabled.json")
			write(t, legacy, body)
			if _, err := Open(); err == nil || s.SetEnabled("demo", false) == nil {
				t.Fatal("invalid configuration accepted")
			}
			expectFile(t, legacy, body)
			write(t, legacy, "{}")
			if _, err := Open(); err != nil {
				t.Fatal("failed to migrate corrected configuration", err)
			}
		})
	}
}

func TestInvalidPlugin(t *testing.T) {
	s := openStore(t)
	if err := s.SetEnabled("../bad", true); err == nil {
		t.Fatal("invalid ID")
	}
	base := filepath.Join(s.Root, "Plugins")
	write(t, filepath.Join(base, "ok/bin/system"), "binary")
	write(t, filepath.Join(base, "ok/plugin.json"), `{"id":"ok","name":"ok","entry":"bin/system"}`)
	for _, tc := range []struct{ id, entry string }{
		{"bad", "../ok/bin/system"}, {"bad", "/bin/sh"}, {"bad", "bin/../system"}, {"bad", "bin/no-file"}, {"different", "system"}, {"../ok", "system"},
	} {
		write(t, filepath.Join(base, "bad/system"), "binary")
		write(t, filepath.Join(base, "bad/plugin.json"), fmt.Sprintf(`{"id":%q,"name":"bad","entry":%q}`, tc.id, tc.entry))
		ps, err := s.Plugins()
		if err == nil || len(ps) != 1 || ps[0].ID != "ok" || s.Enabled("ok") {
			t.Fatalf("%+v: %v %v", tc, ps, err)
		}
	}
}

func TestSymlinks(t *testing.T) {
	for _, link := range []string{"Plugins/example", "Plugins/example/plugin.json", "Plugins/example/bin", "Plugins/example/bin/tool", "Data/example", "Logs/example.log"} {
		t.Run(link, func(t *testing.T) {
			s := openStore(t)
			write(t, filepath.Join(s.Root, "Plugins/example/plugin.json"), `{"id":"example","name":"example","entry":"bin/tool"}`)
			write(t, filepath.Join(s.Root, "Plugins/example/bin/tool"), "binary")
			path := filepath.Join(s.Root, link)
			other := filepath.Join(t.TempDir(), "external")
			if err := os.Rename(path, other); errors.Is(err, os.ErrNotExist) {
				if link == "Data/example" {
					if err := os.Mkdir(other, 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					write(t, other, "log")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
			if ps, err := s.Plugins(); err == nil || len(ps) > 0 {
				t.Fatal(ps, err)
			}
		})
	}
}

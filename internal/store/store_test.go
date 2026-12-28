package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/testplugin"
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

func TestPluginSettingsManifest(t *testing.T) {
	dir := t.TempDir()
	testplugin.Write(t, filepath.Join(dir, "run.exe"))
	read := func(fields string) (Plugin, error) {
		write(t, filepath.Join(dir, "plugin.json"), `{"id":"demo","name":"Demo","version":"1",`+fields+"}")
		return readPackage(dir, "demo")
	}
	const entry = `"entry":"run.exe"`
	const theme = `"protocol":"theme","colors":{"accent":"#17599c"}`
	const stream = entry + `,"protocol":"stream"`
	if p, err := read(entry); err != nil || p.Persistent || p.SettingsPage || p.Usage != "" || p.UsageEn != "" {
		t.Fatalf("legacy package: %+v %v", p, err)
	}
	zh := strings.Repeat("字", 1365) + "\n"
	en := strings.Repeat("x", 4093) + "\r\ny"
	for _, base := range []string{entry, entry + `,"protocol":"jsonrpc"`, theme, stream} {
		settings := base != theme && base != stream
		fields := fmt.Sprintf(`%s,"usage":%q,"usageEn":%q`, base, zh, en)
		if settings {
			fields += `,"settingsPage":true,"persistent":true`
		}
		p, err := read(fields)
		if err != nil || p.SettingsPage != settings || p.Persistent != settings || p.Usage != zh || p.UsageEn != en {
			t.Errorf("metadata mismatch for %s: %v", base, err)
		}
	}
	for _, fields := range []string{
		theme + `,"settingsPage":true`, stream + `,"settingsPage":true`,
		theme + `,"persistent":true`, stream + `,"persistent":true`,
		entry + `,"persistent":"true"`, entry + `,"persistent":null`,
		entry + `,"settingsPage":"true"`, entry + `,"settingsPage":null`,
		entry + `,"usage":null`, entry + `,"usageEn":[]`,
		entry + `,"usage":"a\u0000b"`, theme + `,"usageEn":"\u001b"`, stream + `,"usage":"\u0080"`,
		entry + `,"usage":"` + "\xff" + `"`,
		fmt.Sprintf(`%s,"usage":%q`, entry, zh+"x"), fmt.Sprintf(`%s,"usageEn":%q`, entry, en+"x"),
	} {
		if _, err := read(fields); err == nil {
			t.Errorf("accepted invalid fields %.100s", fields)
		}
	}
}

func TestInstallAndEnable(t *testing.T) {
	s := openStore(t)
	if ps, err := s.Plugins(); err != nil || len(ps) != 0 {
		t.Fatal(ps, err)
	}
	src := t.TempDir()
	testplugin.Write(t, filepath.Join(src, "system.exe"))
	if err := s.Install(src); err == nil {
		t.Fatal("missing manifest")
	}
	write(t, filepath.Join(src, "plugin.json"), `{"id":"system","name":"legacy","version":"1","entry":"system.exe","description":"legacy external plugin"}`)
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "system.exe"), string(tool(t, "2")))
	if err := s.Install(src); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	ps, err := s.Plugins()
	if err != nil || len(ps) != 1 {
		t.Fatal(ps, err)
	}
	p := ps[0]
	if p.ID != "system" || p.Description == "" || p.Executable != filepath.Join(s.Root, "Plugins/system/system.exe") || p.DataPath != filepath.Join(s.Root, "Data/system") || p.LogPath != filepath.Join(s.Root, "Logs/system.log") {
		t.Fatal(p)
	}
	if fi, err := os.Stat(p.DataPath); err != nil || !fi.IsDir() {
		t.Fatal(fi, err)
	}
	expectTool(t, p.Executable, "")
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
	testplugin.Write(t, filepath.Join(base, "ok/bin/system.exe"))
	write(t, filepath.Join(base, "ok/plugin.json"), `{"id":"ok","name":"ok","entry":"bin/system.exe"}`)
	for _, tc := range []struct{ id, entry string }{
		{"bad", "../ok/bin/system.exe"}, {"bad", "/bin/sh"}, {"bad", "bin/../system.exe"}, {"bad", "bin/no-file"}, {"different", "system.exe"}, {"../ok", "system.exe"},
	} {
		testplugin.Write(t, filepath.Join(base, "bad/system.exe"))
		write(t, filepath.Join(base, "bad/plugin.json"), fmt.Sprintf(`{"id":%q,"name":"bad","entry":%q}`, tc.id, tc.entry))
		ps, err := s.Plugins()
		if err == nil || len(ps) != 1 || ps[0].ID != "ok" || s.Enabled("ok") {
			t.Fatalf("%+v: %v %v", tc, ps, err)
		}
	}
}

func TestSymlinks(t *testing.T) {
	for _, link := range []string{"Plugins/example", "Plugins/example/plugin.json", "Plugins/example/bin", "Plugins/example/bin/tool.exe", "Data/example", "Logs/example.log"} {
		t.Run(link, func(t *testing.T) {
			s := openStore(t)
			write(t, filepath.Join(s.Root, "Plugins/example/plugin.json"), `{"id":"example","name":"example","entry":"bin/tool.exe"}`)
			testplugin.Write(t, filepath.Join(s.Root, "Plugins/example/bin/tool.exe"))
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

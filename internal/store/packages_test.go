package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func externalPackage(t *testing.T, id, version string) string {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, "plugin.json"), fmt.Sprintf(`{"id":%q,"name":"test","entry":"bin/tool","version":%q,"protocol":"stream"}`, id, version))
	write(t, filepath.Join(src, "bin/tool"), "tool "+version)
	write(t, filepath.Join(src, "assets/icon"), "icon "+version)
	return src
}

func expectFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s: got %q, %v", path, got, err)
	}
}

func TestPlatformEntry(t *testing.T) {
	data, err := os.ReadFile("../../plugins/system/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct{ Entries json.RawMessage }
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		entry, err := selectEntry(target, nil, nil, manifest.Entries)
		want := "bin/" + target + "/system"
		if strings.HasPrefix(target, "windows-") {
			want += ".exe"
		}
		if err != nil || entry != want {
			t.Errorf("%s: %q, %v", target, entry, err)
		}
	}
	for _, text := range []string{
		`{"linux-amd64":"hello"}`,
		`{"windows-amd64":"bin/test"}`,
		`{"windows-amd64":"bin/nul.exe"}`,
		`{"windows-amd64":"bin/test.exe", "linux-arm64":"../run"}`,
		`{"windows-amd64":"test.exe", "other":"run"}`,
	} {
		if _, err := selectEntry("windows-amd64", nil, nil, json.RawMessage(text)); err == nil {
			t.Errorf("accepted %s", text)
		}
	}
	if externalID("APLA.storage") {
		t.Error("accepted built-in plugin id")
	}
}

func TestInstallPlatformPackage(t *testing.T) {
	s := openStore(t)
	dir := t.TempDir()
	name := "bin/hello"
	if strings.HasPrefix(Platform, "windows-") {
		name += ".exe"
	}
	write(t, filepath.Join(dir, name), "test")
	manifest := filepath.Join(dir, "plugin.json")
	for _, fields := range []string{
		`"entry":"bin/hello","platform":"invalid"`,
		`"entry":"bin/hello","entries":{"linux-amd64":"bin/hello"}`,
		`"platform":"linux-amd64","entries":{"linux-amd64":"bin/hello"}`,
	} {
		write(t, manifest, `{"id":"test","name":"Test",`+fields+"}")
		if err := s.Install(dir); err == nil {
			t.Fatalf("accepted %s", fields)
		}
	}
	write(t, manifest, `{"id":"test","name":"Test","platform":"`+Platform+`","entry":"`+name+`"}`)
	if err := s.Install(dir); err != nil {
		t.Fatal(err)
	}
	plugins, err := s.Plugins()
	if err != nil || len(plugins) != 1 || plugins[0].Executable != filepath.Join(s.Root, "Plugins", "test", name) {
		t.Fatal(plugins, err)
	}
}

func TestExternalLifecycle(t *testing.T) {
	s := openStore(t)
	old := externalPackage(t, "demo", "1")
	next := externalPackage(t, "demo", "2")
	if err := s.Install(old); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Plugins()
	if err != nil || len(ps) != 1 || ps[0].Version != "1" || ps[0].Protocol != "stream" {
		t.Fatal(ps, err)
	}
	p := ps[0]
	write(t, filepath.Join(p.DataPath, "state"), "saved")
	write(t, p.LogPath, "saved log")
	if err = s.SetEnabled(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if s.Update(p.ID, next) == nil || s.Uninstall(p.ID) == nil {
		t.Fatal("changed an enabled plugin")
	}
	if err = s.SetEnabled(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if s.Update(p.ID, externalPackage(t, "other", "2")) == nil {
		t.Fatal("updated with wrong ID")
	}
	bad := externalPackage(t, p.ID, "bad")
	if err = os.Symlink(old, filepath.Join(bad, "link")); err != nil {
		t.Fatal(err)
	}
	if s.Update(p.ID, bad) == nil {
		t.Fatal("accepted linked resource")
	}
	expectFile(t, p.Executable, "tool 1")
	if err = s.Update(p.ID, next); err != nil {
		t.Fatal(err)
	}
	ps, err = s.Plugins()
	if err != nil || len(ps) != 1 || ps[0].Version != "2" || s.Enabled(p.ID) {
		t.Fatal(ps, err)
	}
	expectFile(t, p.Executable, "tool 2")
	expectFile(t, filepath.Join(s.Root, "Plugins/demo/assets/icon"), "icon 2")
	if err = s.Uninstall(p.ID); err != nil {
		t.Fatal(err)
	}
	expectFile(t, filepath.Join(p.DataPath, "state"), "saved")
	expectFile(t, p.LogPath, "saved log")
	expectFile(t, filepath.Join(next, "bin/tool"), "tool 2")
	if entries, err := os.ReadDir(filepath.Join(s.Root, "Plugins")); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	if s.Uninstall(p.ID) == nil || s.Update(p.ID, next) == nil || s.SetEnabled(p.ID, true) == nil {
		t.Fatal("mutated missing plugin")
	}
}

func TestRejectBadPackages(t *testing.T) {
	s := openStore(t)
	for _, id := range []string{"", "../Data", ".", "apla.layout", "apla.settings", "apla.plugins", "apla.workspace", "apla.connection", "apla.notification", "APLA.NOTIFICATION"} {
		if s.Install(externalPackage(t, id, "1")) == nil || s.Uninstall(id) == nil || s.SetEnabled(id, true) == nil {
			t.Fatalf("invalid ID %q", id)
		}
	}
	base := filepath.Join(s.Root, "Plugins")
	write(t, filepath.Join(base, "notes/file"), "mine")
	if s.Uninstall("notes") == nil {
		t.Fatal("removed a non-plugin directory")
	}
	expectFile(t, filepath.Join(base, "notes/file"), "mine")
	for _, kind := range []string{"link", "resource", "socket", "permission", "protocol", "escape"} {
		t.Run(kind, func(t *testing.T) {
			src := externalPackage(t, "demo", "1")
			var err error
			switch kind {
			case "link":
				alias := filepath.Join(t.TempDir(), "alias")
				err = os.Symlink(src, alias)
				src = alias
			case "resource":
				err = os.Symlink("icon", filepath.Join(src, "assets/link"))
			case "socket":
				var l net.Listener
				l, err = net.Listen("unix", filepath.Join(src, "sock"))
				if err == nil {
					defer l.Close()
				}
			case "permission":
				err = os.Chmod(filepath.Join(src, "bin/tool"), 0600)
			case "protocol":
				write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"demo","entry":"bin/tool","protocol":"nope"}`)
			case "escape":
				write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"demo","entry":"../bin/tool"}`)
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.Install(src) == nil {
				t.Fatalf("accepted %s", kind)
			}
		})
	}
	if entries, err := os.ReadDir(base); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestNoNestedPackageOrStaleEnable(t *testing.T) {
	s := openStore(t)
	write(t, filepath.Join(s.Root, "Config/enabled.json"), `{"demo":true}`)
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{s.Root, filepath.Join(s.Root, "Plugins/sub"), filepath.Join(s.Root, "Plugins")} {
		write(t, filepath.Join(dir, "plugin.json"), `{"id":"demo","name":"demo","entry":"run"}`)
		write(t, filepath.Join(dir, "run"), "run")
		if s.Install(dir) == nil {
			t.Fatal("nested package accepted", dir)
		}
	}
	src := filepath.Join(os.Getenv("HOME"), "package")
	write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"demo","entry":"run"}`)
	write(t, filepath.Join(src, "run"), "run")
	if err = s.Install("~/package"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open()
	if err != nil || reopened.Enabled("demo") {
		t.Fatal("inherited stale opt-in", err)
	}
}

func TestConcurrentInstall(t *testing.T) {
	s := openStore(t)
	src := externalPackage(t, "demo", "1")
	const count = 8
	results := make(chan error, count)
	for range count {
		go func() { results <- s.Install(src) }()
	}
	installed := 0
	for range count {
		err := <-results
		if err == nil {
			installed++
		} else if !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
	}
	if installed != 1 {
		t.Fatal(installed)
	}
}

package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"aplaresearch/internal/testplugin"
)

func tool(t *testing.T, version string) []byte {
	t.Helper()
	return testplugin.Binary(t, runtime.GOOS, runtime.GOARCH, version)
}

func expectTool(t *testing.T, path, version string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, tool(t, version)) {
		t.Fatalf("%s: expected executable %s, %v", path, version, err)
	}
}

func externalPackage(t *testing.T, id, version string) string {
	t.Helper()
	src := t.TempDir()
	write(t, filepath.Join(src, "plugin.json"), fmt.Sprintf(`{"id":%q,"name":"test","entry":"bin/tool.exe","version":%q,"protocol":"stream"}`, id, version))
	write(t, filepath.Join(src, "bin/tool.exe"), string(tool(t, version)))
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
	entries := json.RawMessage(`{
		"darwin-amd64":"bin/darwin-amd64/demo",
		"darwin-arm64":"bin/darwin-arm64/demo",
		"linux-amd64":"bin/linux-amd64/demo",
		"linux-arm64":"bin/linux-arm64/demo",
		"windows-amd64":"bin/windows-amd64/demo.exe",
		"windows-arm64":"bin/windows-arm64/demo.exe"
	}`)
	for _, target := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		entry, err := selectEntry(target, nil, nil, entries)
		want := "bin/" + target + "/demo"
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
	testplugin.Write(t, filepath.Join(dir, name))
	manifest := filepath.Join(dir, "plugin.json")
	for _, fields := range []string{
		`"entry":"bin/hello","platform":"invalid"`,
		`"entry":"bin/hello","entries":{"linux-amd64":"bin/hello"}`,
		`"platform":"linux-amd64","entries":{"linux-amd64":"bin/hello"}`,
	} {
		write(t, manifest, `{"id":"test","name":"Test","version":"1",`+fields+"}")
		if err := s.Install(dir); err == nil {
			t.Fatalf("accepted %s", fields)
		}
	}
	write(t, manifest, `{"id":"test","name":"Test","version":"1","platform":"`+Platform+`","entry":"`+name+`"}`)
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
	if s.Uninstall(p.ID) == nil {
		t.Fatal("removed an enabled plugin")
	}
	if err = s.CheckUpdate(p.ID); err != nil {
		t.Fatal(err)
	}
	if s.Update(p.ID, externalPackage(t, "other", "2")) == nil {
		t.Fatal("updated with wrong ID")
	}
	bad := externalPackage(t, p.ID, "3")
	if err = os.Symlink(old, filepath.Join(bad, "link")); err != nil {
		t.Fatal(err)
	}
	if s.Update(p.ID, bad) == nil {
		t.Fatal("accepted linked resource")
	}
	expectTool(t, p.Executable, "1")
	if err = s.Update(p.ID, next); err != nil {
		t.Fatal(err)
	}
	ps, err = s.Plugins()
	if err != nil || len(ps) != 1 || ps[0].Version != "2" || !s.Enabled(p.ID) {
		t.Fatal(ps, err)
	}
	expectTool(t, p.Executable, "2")
	expectFile(t, filepath.Join(s.Root, "Plugins/demo/assets/icon"), "icon 2")
	if err = s.SetEnabled(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = s.Uninstall(p.ID); err != nil {
		t.Fatal(err)
	}
	expectFile(t, filepath.Join(p.DataPath, "state"), "saved")
	expectFile(t, p.LogPath, "saved log")
	expectTool(t, filepath.Join(next, "bin/tool.exe"), "2")
	if entries, err := os.ReadDir(filepath.Join(s.Root, "Plugins")); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	if s.Uninstall(p.ID) == nil || s.Update(p.ID, next) == nil || s.SetEnabled(p.ID, true) == nil {
		t.Fatal("mutated missing plugin")
	}
}

func TestPackageVersions(t *testing.T) {
	s := openStore(t)
	for _, version := range []string{"v1", "1.9", "v1.10.0-rc.2", "1.10.0-rc.10+ci", "1.10"} {
		if err := s.Install(externalPackage(t, "demo", version)); err != nil {
			t.Fatalf("install %s: %v", version, err)
		}
	}
	for _, tc := range []struct {
		version string
		same    bool
	}{
		{"1.10", true}, {"v1.10.0", true}, {"1.10.0+build.123", true},
		{"1.9.99", false}, {"1.10.0-rc.11", false},
	} {
		src := externalPackage(t, "demo", tc.version)
		for _, err := range []error{s.Install(src), s.Update("demo", src)} {
			if err == nil || errors.Is(err, os.ErrExist) != tc.same || !strings.Contains(err.Error(), "1.10") || !strings.Contains(err.Error(), tc.version) {
				t.Errorf("1.10 -> %s: %v", tc.version, err)
			}
		}
	}
	ps, err := s.Plugins()
	if err != nil || len(ps) != 1 || ps[0].Version != "1.10" || ps[0].Enabled {
		t.Fatal(ps, err)
	}
	expectTool(t, ps[0].Executable, "1.10")
	expectFile(t, filepath.Join(s.Root, "Plugins/demo/assets/icon"), "icon 1.10")
}

func TestInvalidPackageVersion(t *testing.T) {
	s := openStore(t)
	src := externalPackage(t, "demo", "2")
	for _, field := range []string{
		``, `,"version":null`, `,"version":2`, `,"version":""`, `,"version":"dev"`,
		`,"version":"V2"`, `,"version":"vv2"`, `,"version":"02.0.0"`, `,"version":"2.0.0-01"`,
	} {
		write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"Demo","entry":"bin/tool.exe"`+field+"}")
		if err := s.Install(src); err == nil {
			t.Fatalf("installed invalid version %s", field)
		}
	}
	if err := s.Install(externalPackage(t, "demo", "1")); err != nil {
		t.Fatal(err)
	}
	if err := s.Update("demo", src); err == nil {
		t.Fatal("updated to an invalid version")
	}
	expectTool(t, filepath.Join(s.Root, "Plugins/demo/bin/tool.exe"), "1")
}

func TestLegacyPackageVersion(t *testing.T) {
	for _, field := range []string{``, `,"version":"nightly"`} {
		s := openStore(t)
		dir := filepath.Join(s.Root, "Plugins/demo")
		write(t, filepath.Join(dir, "plugin.json"), `{"id":"demo","name":"Demo","entry":"run.exe"`+field+"}")
		testplugin.Write(t, filepath.Join(dir, "run.exe"))
		if ps, err := s.Plugins(); err != nil || len(ps) != 1 {
			t.Fatal(ps, err)
		}
		if err := s.SetEnabled("demo", true); err != nil {
			t.Fatal(err)
		}
		_, release, err := s.Acquire("demo")
		if err != nil {
			t.Fatal(err)
		}
		release()
		if err := s.SetEnabled("demo", false); err != nil {
			t.Fatal(err)
		}
		next := externalPackage(t, "demo", "1.0.0")
		if err := s.Install(next); err == nil || !strings.Contains(err.Error(), "更新") {
			t.Fatalf("implicit legacy upgrade: %v", err)
		}
		expectTool(t, filepath.Join(dir, "run.exe"), "")
		if err := s.Update("demo", next); err != nil {
			t.Fatal(err)
		}
		expectTool(t, filepath.Join(dir, "bin/tool.exe"), "1.0.0")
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
				err = os.Chmod(filepath.Join(src, "bin/tool.exe"), 0600)
			case "protocol":
				write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"demo","version":"1","entry":"bin/tool.exe","protocol":"nope"}`)
			case "escape":
				write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"demo","version":"1","entry":"../bin/tool.exe"}`)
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
		write(t, filepath.Join(dir, "plugin.json"), `{"id":"demo","name":"demo","version":"1","entry":"run.exe"}`)
		testplugin.Write(t, filepath.Join(dir, "run.exe"))
		if s.Install(dir) == nil {
			t.Fatal("nested package accepted", dir)
		}
	}
	src := filepath.Join(os.Getenv("HOME"), "package")
	write(t, filepath.Join(src, "plugin.json"), `{"id":"demo","name":"demo","version":"1","entry":"run.exe"}`)
	testplugin.Write(t, filepath.Join(src, "run.exe"))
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

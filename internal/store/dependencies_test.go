package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"aplaresearch/internal/link"
)

func dependencyPackage(t *testing.T, id, version, deps string) string {
	t.Helper()
	dir := externalPackage(t, id, version)
	write(t, filepath.Join(dir, "plugin.json"), fmt.Sprintf(`{"id":%q,"name":"test","entry":"bin/tool.exe","version":%q,"dependencies":%s}`, id, version, deps))
	return dir
}

func TestDependencyLifecycle(t *testing.T) {
	s := openStore(t)
	other, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.Root, "Plugins/broken/plugin.json"), "{")
	base := externalPackage(t, "base", "1")
	middle := dependencyPackage(t, "middle", "1", `["base"]`)
	app := dependencyPackage(t, "app", "1", `["middle"]`)
	if err := s.Install(app); err == nil || !strings.Contains(err.Error(), "middle") {
		t.Fatalf("missing dependency: %v", err)
	}
	for _, dir := range []string{base, middle, app} {
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
	}
	if s.Enabled("app") || s.Enabled("middle") || s.Enabled("base") || s.Uninstall("base") == nil {
		t.Fatal("new packages must be disabled but protected from uninstall")
	}
	if err := s.Update("base", dependencyPackage(t, "base", "2", `["app"]`)); err == nil {
		t.Fatal("accepted a cycle")
	}
	if err := s.SetEnabled("app", true); err != nil {
		t.Fatal(err)
	}
	if !other.Enabled("app") || !other.Enabled("middle") || !other.Enabled("base") || other.SetEnabled("base", false) == nil || other.SetEnabled("middle", false) == nil {
		t.Fatal("dependency chain not enabled or not protected")
	}
	if err := s.Install(externalPackage(t, "extra", "1")); err != nil {
		t.Fatal(err)
	}
	if err := s.Update("app", dependencyPackage(t, "app", "2", `["extra"]`)); err == nil || s.Enabled("extra") {
		t.Fatal("enabled upgrade silently activated a dependency")
	}
	p, release, err := s.Acquire("app")
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1" || !slices.Equal(p.Dependencies, []string{"middle"}) {
		release()
		t.Fatalf("upgrade changed previous installation: %+v", p)
	}
	newBase := externalPackage(t, "base", "2")
	err = other.Update("base", newBase)
	release()
	if !errors.Is(err, ErrRunning) {
		t.Fatalf("dependency not pinned: %v", err)
	}
	if err := other.Update("base", newBase); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"app", "middle", "base"} {
		if err := s.SetEnabled(id, false); err != nil {
			t.Fatal(err)
		}
		if err := s.Uninstall(id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDependencyRevalidation(t *testing.T) {
	s := openStore(t)
	other, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	base := externalPackage(t, "base", "1")
	app := dependencyPackage(t, "app", "1", `["base"]`)
	if err := s.Install(base); err != nil {
		t.Fatal(err)
	}
	err = s.InstallWithLock(app, func(string) (func(), error) {
		if err := other.Uninstall("base"); err != nil {
			t.Fatal(err)
		}
		return func() {}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "base") {
		t.Fatalf("dependency removed while staging: %v", err)
	}
	for _, dir := range []string{base, app} {
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetEnabled("app", true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Root, "Plugins/base/plugin.json")); err != nil {
		t.Fatal(err)
	}
	if _, release, err := s.Acquire("app"); err == nil {
		release()
		t.Fatal("authorized app with missing dependency")
	}
	if ps, err := s.Plugins(); err == nil || len(ps) != 1 || ps[0].Enabled || !ps[0].DependencyBlocked || s.Enabled("app") {
		t.Fatalf("broken app exposed: %+v %v", ps, err)
	}
}

func TestDependencyActivationSnapshot(t *testing.T) {
	s := openStore(t)
	other, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{externalPackage(t, "base", "1"), dependencyPackage(t, "child", "1", `["base"]`), dependencyPackage(t, "app", "1", `["child"]`)} {
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
	}
	plan := []link.ActivationItem{{ID: "base", Version: "1"}, {ID: "child", Version: "1"}, {ID: "app", Version: "1"}}
	for _, wrong := range [][]link.ActivationItem{nil, plan[1:], {plan[1], plan[0], plan[2]}} {
		if err := s.SetEnabledConfirmed("app", true, wrong); err == nil {
			t.Fatal("invalid confirmation accepted", wrong)
		}
	}
	if err := other.Update("base", externalPackage(t, "base", "2")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabledConfirmed("app", true, plan); err == nil || s.Enabled("base") || s.Enabled("child") || s.Enabled("app") {
		t.Fatal("stale transitive version activated plugins", err)
	}
	plan[0].Version = "2"
	if err := other.SetEnabled("base", true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabledConfirmed("app", true, plan); err == nil || s.Enabled("child") {
		t.Fatal("stale enabled state accepted")
	}
	plan[0].Enabled = true
	if err := s.SetEnabledConfirmed("app", true, plan); err != nil || !s.Enabled("app") {
		t.Fatal("valid confirmation rejected", err)
	}
	_, release, err := other.Acquire("app")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := s.SetEnabled("app", false); err != nil {
		t.Fatal(err)
	}
	plan[1].Enabled = true
	if err := s.SetEnabledConfirmed("app", true, plan); !errors.Is(err, ErrRunning) || s.Enabled("app") {
		t.Fatal("revived a retiring installation", err)
	}
}

func TestDependencyArchive(t *testing.T) {
	s := openStore(t)
	archive := func(deps string) []byte {
		return archiveBytes(t, zipEntry{"plugin.json", `{"id":"app","version":"1","name":"App","protocol":"theme","colors":{"accent":"#111111"},"dependencies":` + deps + "}", 0600})
	}
	for _, bad := range []string{`null`, `true`, `"base"`, `["app"]`, `["base","base"]`, `["../base"]`, `["apla.storage"]`} {
		if _, err := PreviewArchive(t.Context(), archive(bad), Platform); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	data := archive(`["base"]`)
	p, err := PreviewArchive(t.Context(), data, Platform)
	if err != nil || !slices.Equal(p.Dependencies, []string{"base"}) {
		t.Fatal(p, err)
	}
	if err := s.Install(externalPackage(t, "base", "1")); err != nil {
		t.Fatal(err)
	}
	req := link.Request{Op: link.ArchiveOp, Method: "sync", ID: "app", ArchiveVersion: "1", Enabled: true, ArchiveSize: int64(len(data))}
	if err := s.PutArchive(t.Context(), req, bytes.NewReader(data), nil); err == nil || s.Enabled("base") {
		t.Fatal("sync enabled dependency without consent")
	}
	if err := s.SetEnabled("base", true); err != nil {
		t.Fatal(err)
	}
	if err := s.PutArchive(t.Context(), req, bytes.NewReader(data), nil); err != nil || !s.Enabled("app") {
		t.Fatalf("sync: %v", err)
	}
}

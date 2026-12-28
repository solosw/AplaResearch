package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"aplaresearch/internal/state"
)

func TestStoresMergeEnabled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"one", "two"} {
		if err := a.Install(externalPackage(t, id, "1")); err != nil {
			t.Fatal(err)
		}
	}
	for _, enabled := range []bool{true, false, true} {
		result := make(chan error, 2)
		go func() { result <- a.SetEnabled("one", enabled) }()
		go func() { result <- b.SetEnabled("two", enabled) }()
		for range 2 {
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		}
		if a.Enabled("two") != enabled || b.Enabled("one") != enabled {
			t.Fatal("lost concurrent change", enabled)
		}
	}
	next := externalPackage(t, "one", "2")
	if b.Install(next) == nil || b.Update("one", next) == nil || b.Uninstall("one") == nil {
		t.Fatal("changed plugin enabled by other store")
	}
	if err := b.SetEnabled("one", false); err != nil {
		t.Fatal(err)
	}
	if err := a.Update("one", next); err != nil {
		t.Fatal(err)
	}
	if err := a.SetEnabled("two", false); err != nil {
		t.Fatal(err)
	}
	if a.Enabled("one") || b.Enabled("one") {
		t.Fatal("stale write resurrected updated plugin")
	}

	// A broken configuration must neither authorize changes nor be overwritten.
	if err := a.SetEnabled("one", true); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(a.Root, "Config")
	if err := state.Write(config, "enabled", map[string]string{"one": "invalid"}); err != nil {
		t.Fatal(err)
	}
	if _, release, err := a.Acquire("one"); err == nil {
		release()
		t.Fatal("authorized using stale configuration")
	}
	if a.SetEnabled("one", true) == nil || b.Uninstall("one") == nil || a.Update("one", next) == nil {
		t.Fatal("ignored corrupt enabled state")
	}
	var stored map[string]string
	if err := state.Read(config, "enabled", &stored); err != nil || stored["one"] != "invalid" {
		t.Fatal("replaced corrupt enabled state", stored, err)
	}
	expectTool(t, filepath.Join(a.Root, "Plugins/one/bin/tool.exe"), "2")
}

func TestInstallRechecksVersionAfterStaging(t *testing.T) {
	a := openStore(t)
	b, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Install(externalPackage(t, "one", "1")); err != nil {
		t.Fatal(err)
	}
	// A second core wins while the first is staging its new package.
	newer := externalPackage(t, "one", "3")
	err = a.InstallWithLock(externalPackage(t, "one", "2"), func(id string) (func(), error) {
		if err := b.Update(id, newer); err != nil {
			t.Fatal(err)
		}
		return func() {}, nil
	})
	if err == nil {
		t.Fatal("overwrote a concurrently published newer version")
	}
	expectTool(t, filepath.Join(a.Root, "Plugins/one/bin/tool.exe"), "3")
}

func TestReplaceRollback(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "installed")
	old := filepath.Join(dir, "old")
	missing := filepath.Join(dir, "missing")
	write(t, filepath.Join(dest, "run"), "original")
	// Force the second rename to fail after the original was moved aside.
	cleanup, err := replacePackage(dest, missing, old)
	var rename *os.LinkError
	if !cleanup || !errors.As(err, &rename) || rename.Old != missing {
		t.Fatalf("unexpected failure: cleanup=%v, %v", cleanup, err)
	}
	expectFile(t, filepath.Join(dest, "run"), "original")
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old package not restored", err)
	}
}

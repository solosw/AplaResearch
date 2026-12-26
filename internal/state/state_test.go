package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
)

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMigration(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"enabled", "desktop", "workspaces"} {
		path := filepath.Join(dir, key+".json")
		var got map[string]bool
		if err := Read(dir, key, &got); err != os.ErrNotExist {
			t.Fatalf("missing %s: %v", key, err)
		}
		for _, invalid := range []string{"{", "null", "[]", `{"bad":1}`} {
			writeFile(t, path, invalid)
			if err := Read(dir, key, &got); err == nil || errors.Is(err, os.ErrNotExist) || got != nil {
				t.Fatalf("%s accepted %s: %v, %v", key, invalid, got, err)
			}
		}
		old := ` {"old":true} `
		writeFile(t, path, old)
		if err := Read(dir, key, &got); err != nil || !got["old"] {
			t.Fatal(key, got, err)
		}
		if err := Write(dir, key, map[string]bool{"new": true}); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != old {
			t.Fatalf("legacy %s changed: %q %v", key, b, err)
		}
		writeFile(t, path, "{")
		got = nil
		if err := Read(dir, key, &got); err != nil || len(got) != 1 || !got["new"] {
			t.Fatal(key, got, err)
		}
	}
	if err := Read(dir, "../desktop", new(any)); err == nil {
		t.Fatal("accepted unknown key")
	}
}

func TestMigrationUsesWinningRow(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "enabled.json"), `{"legacy":true}`)
	db, err := open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Another writer inserted its row between Read's initial miss and import.
	if err := Write(dir, "enabled", map[string]bool{"new": true}); err != nil {
		t.Fatal(err)
	}
	var got map[string]bool
	data, err := migrate(db, dir, "enabled", &got)
	if err != nil {
		t.Fatal(err)
	}
	if err := decodeHost(data, &got); err != nil || len(got) != 1 || !got["new"] {
		t.Fatal(got, err)
	}
	// A bad row must not revive a retained legacy configuration.
	if err := Write(dir, "enabled", map[string]int{"wrong": 1}); err != nil {
		t.Fatal(err)
	}
	if err := Read(dir, "enabled", &got); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestConcurrentMigration(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "enabled.json"), `{"old":true}`)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			if i == 8 {
				if err := Write(dir, "enabled", map[string]bool{"new": true}); err != nil {
					t.Error(err)
				}
				return
			}
			var m map[string]bool
			if err := Read(dir, "enabled", &m); err != nil || len(m) != 1 || (!m["old"] && !m["new"]) {
				t.Error(m, err)
			}
		})
	}
	wg.Wait()
	var got map[string]bool
	if err := Read(dir, "enabled", &got); err != nil || len(got) != 1 || !got["new"] {
		t.Fatal(got, err)
	}
}

func TestPluginScopes(t *testing.T) {
	dir, ctx := t.TempDir(), t.Context()
	const workspace = "work' OR 1=1 --"
	cases := []struct{ plugin, workspace, key, value string }{
		{"a", "", "desktop", "null"}, {"b", "", "desktop", "false"}, {"a", workspace, "desktop", `{"x":1}`}, {"a", workspace, "a'", "[1, 2]"}, {"a", "other", "desktop", "1"},
	}
	for _, c := range cases {
		if err := Set(ctx, dir, c.plugin, c.workspace, c.key, json.RawMessage(c.value)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Read(dir, "desktop", new(any)); err != os.ErrNotExist {
		t.Fatal(err)
	}
	if err := Set(ctx, dir, "a", "", "desktop", json.RawMessage("{")); err == nil {
		t.Fatal("accepted malformed JSON")
	}
	if keys, err := Keys(ctx, dir, "a", workspace); err != nil || !slices.Equal(keys, []string{"a'", "desktop"}) {
		t.Fatal(keys, err)
	}
	for _, c := range cases {
		got, ok, err := Get(ctx, dir, c.plugin, c.workspace, c.key)
		if err != nil || !ok || string(got) != c.value {
			t.Fatal(c, string(got), ok, err)
		}
		if err := Delete(ctx, dir, c.plugin, c.workspace, c.key); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := Get(ctx, dir, c.plugin, c.workspace, c.key); err != nil || ok || got != nil {
			t.Fatal(got, ok, err)
		}
	}
	if keys, err := Keys(ctx, dir, "a", workspace); err != nil || keys == nil || len(keys) != 0 {
		t.Fatal(keys, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := Set(canceled, dir, "a", "", "x", json.RawMessage("0")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDatabasePath(t *testing.T) {
	name := "配置 #&%2F+"
	if runtime.GOOS != "windows" {
		name += "?mode=memory"
	}
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.vscdb")
	if err := Write(dir, "desktop", map[string]int{"v": 1}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
		if err := os.Chmod(path, 0644); err != nil {
			t.Fatal(err)
		}
	}
	var got map[string]int
	if err := Read(dir, "desktop", &got); err != nil || got["v"] != 1 {
		t.Fatal(got, err)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatal(info, err)
	}
}

func TestRejectLinks(t *testing.T) {
	for _, name := range []string{"desktop.json", "state.vscdb", "state.vscdb-wal", "state.vscdb-shm", "state.vscdb-journal"} {
		t.Run(name, func(t *testing.T) {
			dir, target := t.TempDir(), filepath.Join(t.TempDir(), "target")
			writeFile(t, target, "{}")
			if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
				t.Skip(err)
			}
			if err := Read(dir, "desktop", new(any)); err == nil || errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(target); err != nil || string(b) != "{}" {
				t.Fatal(b, err)
			}
		})
	}
}

func TestRejectHardLinks(t *testing.T) {
	for name, body := range map[string]string{"desktop.json": "{}", "state.vscdb": ""} {
		dir, target := t.TempDir(), filepath.Join(t.TempDir(), "target")
		writeFile(t, target, body)
		if err := os.Link(target, filepath.Join(dir, name)); err != nil {
			t.Skip(err)
		}
		if err := Read(dir, "desktop", new(any)); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatal(name, err)
		}
		if b, err := os.ReadFile(target); err != nil || string(b) != body {
			t.Fatal(b, err)
		}
	}
}

func TestMultipleProcesses(t *testing.T) {
	if worker := os.Getenv("APLA_STATE_TEST_WORKER"); worker != "" {
		for i := range 8 {
			if err := Set(t.Context(), ".", "test", "", fmt.Sprint(worker, "-", i), json.RawMessage("true")); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMultipleProcesses$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), fmt.Sprintf("APLA_STATE_TEST_WORKER=%d", i))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
	wg.Wait()
	if keys, err := Keys(t.Context(), dir, "test", ""); err != nil || len(keys) != 32 {
		t.Fatal(keys, err)
	}
}

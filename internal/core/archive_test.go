package core

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
)

func nativeArchive(t *testing.T, prefix, id, version string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "plugin.zip")
	out, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(out)
	manifest := fmt.Sprintf(`{"id":%q,"version":%q,"name":"Demo","entries":{%q:"bin/demo.exe"}}`, id, version, store.Platform)
	files := map[string][]byte{"plugin.json": []byte(manifest), "bin/demo.exe": testplugin.Binary(t, runtime.GOOS, runtime.GOARCH, version), "note": []byte(version)}
	if prefix != "" {
		files[""] = nil
		files["bin/"] = nil
		files["payload"] = make([]byte, 4<<20)
	}
	for name, data := range files {
		// Stored files without Unix mode bits simulate an ordinary desktop ZIP.
		entry, err := w.CreateHeader(&zip.FileHeader{Name: prefix + name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > 0 {
			if _, err := entry.Write(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return filename
}

func TestArchiveLifecycle(t *testing.T) {
	storageHome(t)
	client, _ := startStorageCore(t)
	other, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	v1 := nativeArchive(t, "release/", "demo", "1")
	v2 := nativeArchive(t, "", "demo", "2")
	wrong := nativeArchive(t, "", "other", "2")
	install := link.Request{Op: "install", ID: "demo", ArchiveVersion: "1"}
	update := link.Request{Op: "update", ID: "demo"}
	reject := func(req link.Request, filename, reason string) {
		t.Helper()
		if _, err := client.UpdateArchive(t.Context(), req, filename); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("%+v: %v, want %q", req, err, reason)
		}
	}
	reject(update, v2, "")
	reject(install, wrong, "id")
	reject(install, v2, "版本")
	check := func(req link.Request, filename, version string) {
		t.Helper()
		snap, err := client.UpdateArchive(t.Context(), req, filename)
		if err != nil || snap.Warning != "" || len(snap.Plugins) != 1 {
			t.Fatalf("install: %+v %v", snap, err)
		}
		p := snap.Plugins[0]
		if p.ID != "demo" || p.Version != version || p.Enabled || snap.Platform != store.Platform {
			t.Fatalf("bad snapshot: %+v", snap)
		}
		data, err := os.ReadFile(p.Executable)
		if err != nil || !bytes.Equal(data, testplugin.Binary(t, runtime.GOOS, runtime.GOARCH, version)) {
			t.Fatalf("wrong executable: %v", err)
		}
		if runtime.GOOS != "windows" {
			for _, name := range []string{"plugin.json", "note"} {
				info, err := os.Stat(filepath.Join(snap.Root, "Plugins", "demo", name))
				if err != nil || info.Mode()&0111 != 0 {
					t.Fatalf("unexpected mode: %s %v %v", name, info, err)
				}
			}
		}
	}
	check(install, v1, "1")
	reject(link.Request{Op: "dependency", ID: "demo", ArchiveVersion: "2"}, v2, "已安装")
	marker := filepath.Join(other.Root, "Data", "demo", "user-file")
	if err := os.WriteFile(marker, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	enable := func(enabled bool) {
		t.Helper()
		if _, err := client.Update(t.Context(), link.Request{Op: "enable", ID: "demo", Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	enable(true)
	if err := other.CheckUpdate("demo"); err != nil {
		t.Fatal(err)
	}
	_, release, err := other.Acquire("demo")
	if err != nil {
		t.Fatal(err)
	}
	reject(update, v2, "运行")
	// This synthetic pin is held by the test, not by a task a core can cancel.
	if err := other.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	reject(update, v2, "运行")
	reject(link.Request{Op: "install"}, v2, "运行")
	release()
	reject(update, wrong, "id")
	reject(link.Request{Op: "update", ID: "demo", ArchiveVersion: "2.0.0"}, v2, "版本")
	check(update, v2, "2")
	reject(update, v1, "降级")
	reject(install, v1, "降级")
	reject(update, v2, "相同")
	snap, err := client.Update(t.Context(), link.Request{Op: "uninstall", ID: "demo"})
	if err != nil || len(snap.Plugins) != 0 {
		t.Fatalf("uninstall: %+v %v", snap, err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "saved" {
		t.Fatalf("data: %s %v", b, err)
	}
}

func TestSyncArchive(t *testing.T) {
	storageHome(t)
	client, _ := startStorageCore(t)
	other, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	syncVersion := func(version string, enabled bool) (*link.Snapshot, error) {
		return client.UpdateArchive(t.Context(), link.Request{Op: "sync", ID: "demo", ArchiveVersion: version, Enabled: enabled}, nativeArchive(t, "", "demo", version))
	}
	check := func(version string, local, remote bool) {
		t.Helper()
		snap, err := syncVersion(version, local)
		if err != nil || len(snap.Plugins) != 1 || snap.Plugins[0].Version != version || snap.Plugins[0].Enabled != remote {
			t.Fatalf("sync %s: %+v, %v", version, snap, err)
		}
	}
	check("1", true, true)
	_, release, err := other.Acquire("demo")
	if err != nil {
		t.Fatal(err)
	}
	_, err = syncVersion("2", false)
	release()
	if err == nil || !strings.Contains(err.Error(), store.ErrRunning.Error()) || !other.Enabled("demo") {
		t.Fatalf("running sync: %v", err)
	}
	check("2", false, true)
	if err := other.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	check("3", true, false)
	for _, version := range []string{"3", "2"} {
		if _, err := syncVersion(version, true); err == nil || other.Enabled("demo") {
			t.Fatalf("overwrote existing version with %s", version)
		}
	}
}

func TestArchiveDistribution(t *testing.T) {
	// Validate actual release artifacts whenever a local build is available.
	indexes, err := filepath.Glob("../../dist/plugins/plugins.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, index := range indexes {
		data, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		var catalog struct {
			Plugins []releases.Plugin
		}
		if err := json.Unmarshal(data, &catalog); err != nil {
			t.Fatal(err)
		}
		if len(catalog.Plugins) == 0 {
			t.Fatal("empty plugin catalog")
		}
		graph := map[string][]string{}
		items := map[string]releases.Plugin{}
		var roots []string
		for _, item := range catalog.Plugins {
			graph[item.ID] = item.Dependencies
			items[item.ID] = item
			roots = append(roots, item.ID)
		}
		order, err := link.DependencyOrder(roots, graph)
		if err != nil || len(order) != len(roots) {
			t.Fatalf("bad distribution: %v, %v", order, err)
		}
		storageHome(t)
		client, _ := startStorageCore(t)
		for i, id := range order {
			item := items[id]
			t.Run(item.ID, func(t *testing.T) {
				if item.Asset != item.ID+".zip" || filepath.Base(item.Asset) != item.Asset {
					t.Fatalf("invalid release asset %q", item.Asset)
				}
				filename, err := filepath.Abs(filepath.Join(filepath.Dir(index), item.Asset))
				if err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(filename)
				if err != nil {
					t.Fatal(err)
				}
				if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != item.SHA256 {
					t.Fatalf("catalog SHA-256 %q does not match ZIP %q", item.SHA256, got)
				}
				snap, err := client.UpdateArchive(t.Context(), link.Request{Op: "install", ID: item.ID, ArchiveVersion: item.Version}, filename)
				if err != nil || snap.Warning != "" || len(snap.Plugins) != i+1 || !slices.ContainsFunc(snap.Plugins, func(p link.Plugin) bool {
					return p.ID == item.ID && p.Version == item.Version && !p.Enabled && slices.Equal(p.Dependencies, item.Dependencies)
				}) {
					t.Fatalf("release: %+v %v", snap, err)
				}
			})
		}
	}
}

func TestArchiveRejectedBeforeUpload(t *testing.T) {
	srv := &server{}
	for _, req := range []link.Request{
		{Version: link.Version, Op: link.ArchiveOp, Method: "install", ArchiveSize: link.MaxArchiveSize + 1},
		{Version: link.Version, Op: link.ArchiveOp, Method: "install", Path: "/unexpected", ArchiveSize: 1},
		{Version: link.Version, Op: "install", Path: "/unexpected", ArchiveSize: 1},
		{Version: link.Version, Op: "install", Path: "/tmp/plugin"},
		{Version: link.Version, Op: "install", Path: "https://example.invalid/plugin.git"},
		{Version: link.Version, Op: "update", ID: "demo", Path: "/tmp/plugin"},
		{Version: link.Version, Op: "update", ID: "demo", Path: "https://example.invalid/plugin.git"},
		{Version: link.Version, Op: link.ArchiveOp, Method: "update", ArchiveSize: 1},
		{Version: link.Version, Op: link.ArchiveOp, Method: "sync", ID: "demo", ArchiveSize: 1},
		{Version: link.Version, Op: link.ArchiveOp, Method: "sync", ArchiveVersion: "1", ArchiveSize: 1},
		{Version: link.Version, Op: link.ArchiveOp, Method: "dependency", ID: "demo", ArchiveSize: 1},
		{Version: link.Version - 1, Op: link.ArchiveOp, Method: "install", ArchiveSize: 1},
	} {
		if err := srv.dispatch(t.Context(), nil, req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(key, dir)
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	done := make(chan error, 1)
	go func() {
		done <- srv.receiveArchive(t.Context(), a, link.Request{Version: link.Version, Op: link.ArchiveOp, Method: "install", ArchiveSize: 100})
	}()
	var reply link.Reply
	if err := link.Read(b, &reply); err != nil || !reply.ArchiveReady {
		t.Fatalf("ready: %+v %v", reply, err)
	}
	if _, err := io.WriteString(b, "short"); err != nil {
		t.Fatal(err)
	}
	b.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted incomplete upload")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("receiver blocked after disconnect")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("temporary ZIP left behind: %v %v", entries, err)
	}
}

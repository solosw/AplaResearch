// Package testplugin builds native fixtures for plugin lifecycle tests.
package testplugin

import (
	"archive/zip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// Keep the real Go cache when tests switch HOME.
var buildEnv = os.Environ()
var mu sync.Mutex
var binaries = make(map[string][]byte)

// Binary returns read-only bytes. Linking in the version lets update tests
// distinguish the actual executables even when their manifests change.
func Binary(t *testing.T, system, arch, version string) []byte {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	key := system + "-" + arch + "-" + version
	if b := binaries[key]; b != nil {
		return b
	}
	path := filepath.Join(t.TempDir(), "fixture.exe")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-ldflags=-s -w -X main.version="+version, "-o", path, "aplaresearch/internal/testplugin/testdata")
	cmd.Env = append(buildEnv, "CGO_ENABLED=0", "GOPROXY=off", "GOOS="+system, "GOARCH="+arch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s fixture: %v: %s", key, err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	binaries[key] = b
	return b
}

// Archive packages a fixture for the same ZIP upload path as the desktop.
func Archive(t *testing.T, dir string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "plugin.zip")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	if err := w.AddFS(os.DirFS(dir)); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return name
}

// WriteSystem packages the same host-callback fixture under any plugin ID.
func WriteSystem(t *testing.T, dir, id string) {
	t.Helper()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	entry := "bin/" + platform + "/system"
	if runtime.GOOS == "windows" {
		entry += ".exe"
	}
	Write(t, filepath.Join(dir, entry))
	manifest, err := json.Marshal(map[string]any{
		"id": id, "name": "系统信息", "version": "1.0.0",
		"entries": map[string]string{platform: entry},
		"sidebar": map[string]bool{"folders": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
}

func Write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, Binary(t, runtime.GOOS, runtime.GOARCH, ""), 0700); err != nil {
		t.Fatal(err)
	}
}

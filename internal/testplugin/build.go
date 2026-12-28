// Package testplugin builds native fixtures for plugin lifecycle tests.
package testplugin

import (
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

func Write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, Binary(t, runtime.GOOS, runtime.GOARCH, ""), 0700); err != nil {
		t.Fatal(err)
	}
}

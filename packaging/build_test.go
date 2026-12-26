package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExampleManifest(t *testing.T) {
	data, err := os.ReadFile("../plugins/system/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID       string
		Entry    json.RawMessage
		Platform json.RawMessage
		Entries  map[string]string
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "system" || m.Entry != nil || m.Platform != nil || len(m.Entries) != 6 {
		t.Fatalf("invalid multi-platform manifest: %s", data)
	}
	for _, goos := range systems {
		for _, arch := range architectures {
			key := goos + "-" + arch
			if got, want := m.Entries[key], (target{goos, arch}).exampleEntry(); got != want {
				t.Errorf("%s: manifest points to %q, build produces %q", key, got, want)
			}
		}
	}
}

func TestPackageRebuild(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "system")
	if err := os.Mkdir(dest, 0755); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dest, "system")
	if err := os.WriteFile(legacy, nil, 0755); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("build failed")
	if err := packageDir(dest, func(string) error { return failed }); !errors.Is(err, failed) {
		t.Fatalf("expected build error, got %v", err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("failed build removed previous package: %v", err)
	}
	if err := packageDir(dest, func(dir string) error {
		return os.MkdirAll(filepath.Join(dir, "bin"), 0755)
	}); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dest)
	if err != nil || len(files) != 1 || files[0].Name() != "bin" {
		t.Fatalf("unexpected package contents: %v, %v", files, err)
	}
}

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPluginManifests(t *testing.T) {
	t.Chdir("..")
	paths, err := filepath.Glob("plugins/*/plugin.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("plugin manifests: %v, %v", paths, err)
	}
	for _, path := range paths {
		name := filepath.Base(filepath.Dir(path))
		t.Run(name, func(t *testing.T) {
			if _, err := readManifest(name); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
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
			if m.ID != name || m.Entry != nil || m.Platform != nil || len(m.Entries) != 6 {
				t.Fatalf("invalid multi-platform manifest: %s", data)
			}
			for _, goos := range systems {
				for _, arch := range architectures {
					key := goos + "-" + arch
					if got, want := m.Entries[key], (target{goos, arch}).pluginEntry(name); got != want {
						t.Errorf("%s: manifest points to %q, build produces %q", key, got, want)
					}
				}
			}
		})
	}
}

func TestPluginIcon(t *testing.T) {
	t.Chdir(t.TempDir())
	src := filepath.Join("plugins", "demo")
	if err := os.MkdirAll(filepath.Join(src, "art"), 0755); err != nil {
		t.Fatal(err)
	}
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "art", "test.png"), icon.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, system := range systems {
		for _, arch := range architectures {
			entries[system+"-"+arch] = target{system, arch}.pluginEntry("demo")
		}
	}
	manifest, err := json.Marshal(map[string]any{"id": "demo", "name": "Demo", "version": "1", "icon": "art/test.png", "entries": entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), manifest, 0644); err != nil {
		t.Fatal(err)
	}
	info, err := readManifest("demo")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(info)
	var indexed struct{ Icon string }
	if err != nil || json.Unmarshal(data, &indexed) != nil || indexed.Icon != base64.StdEncoding.EncodeToString(icon.Bytes()) {
		t.Fatalf("invalid index: %s, %v", data, err)
	}
	dir := t.TempDir()
	if err := copyPluginAssets(src, dir, info); err != nil {
		t.Fatal(err)
	}
	if copied, err := os.ReadFile(filepath.Join(dir, "art", "test.png")); err != nil || !bytes.Equal(copied, icon.Bytes()) {
		t.Fatalf("packaged icon: %v", err)
	}
}

func TestPluginArchive(t *testing.T) {
	src, dir := t.TempDir(), t.TempDir()
	assets := []string{"plugin.json", "page.js", "chat.css", "assets/icons/test.svg", "static/data.json"}
	for _, name := range append(assets, "bin/old", "main.go", "agents.json", "Memory.md", "history/test.js") {
		path := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyPluginAssets(src, dir, pluginInfo{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "runner"), []byte("test"), 0755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "test.zip")
	digest, err := zipDir(dir, dest)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil || digest != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatalf("incorrect ZIP digest %s: %v", digest, err)
	}
	z, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var count int
	for _, file := range z.File {
		if !file.FileInfo().IsDir() {
			count++
		}
	}
	if count != len(assets)+1 {
		t.Fatalf("unexpected ZIP files: %v", z.File)
	}
	for _, name := range assets {
		if b, err := fs.ReadFile(&z.Reader, name); err != nil || string(b) != name {
			t.Fatalf("bad asset %s: %q, %v", name, b, err)
		}
	}
	if info, err := fs.Stat(&z.Reader, "runner"); err != nil || (runtime.GOOS != "windows" && info.Mode()&0111 == 0) {
		t.Fatalf("runner mode: %v, %v", info, err)
	}
}

func TestPackageRebuild(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "sample")
	if err := os.Mkdir(dest, 0755); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dest, "sample")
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

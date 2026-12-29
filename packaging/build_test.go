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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPluginManifests(t *testing.T) {
	t.Chdir("..")
	if _, err := os.Stat("plugins"); os.IsNotExist(err) {
		t.Skip("desktop-only source tree")
	}
	plugins, err := distributionManifests()
	if err != nil {
		t.Fatal(err)
	}
	for _, plugin := range plugins {
		name := plugin.ID
		path := filepath.Join("plugins", name, "plugin.json")
		t.Run(name, func(t *testing.T) {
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

func writePluginManifest(t *testing.T, id string, deps any, omit string) {
	t.Helper()
	entries := map[string]string{}
	for _, system := range systems {
		for _, arch := range architectures {
			key := system + "-" + arch
			if key != omit {
				entries[key] = target{system, arch}.pluginEntry(id)
			}
		}
	}
	m := map[string]any{"id": id, "name": id, "version": "1", "entries": entries}
	if deps != nil {
		m["dependencies"] = deps
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("plugins", id)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestDistributionDependencies(t *testing.T) {
	t.Chdir(t.TempDir())
	write := func(id string, deps any, omit string) {
		t.Helper()
		writePluginManifest(t, id, deps, omit)
	}
	write("app", []string{"lib"}, "")
	if err := os.MkdirAll(pluginOut, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginOut, "lib.zip"), []byte("stale"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := distributionManifests(); err == nil {
		t.Fatal("stale ZIP satisfied missing dependency")
	}
	if _, err := packagePlugin("app"); err == nil || !strings.Contains(err.Error(), "lib") {
		t.Fatalf("single build did not validate dependency: %v", err)
	}
	write("lib", nil, "windows-arm64")
	if _, err := distributionManifests(); err == nil {
		t.Fatal("accepted dependency missing a platform entry")
	}
	write("lib", nil, "")
	plugins, err := distributionManifests()
	if err != nil || len(plugins) != 2 {
		t.Fatal(plugins, err)
	}
	data, err := json.Marshal(plugins)
	if err != nil || !bytes.Contains(data, []byte(`"dependencies":["lib"]`)) || bytes.Count(data, []byte(`"dependencies"`)) != 1 {
		t.Fatalf("dependency metadata lost: %s, %v", data, err)
	}
	for _, bad := range []any{"lib", json.RawMessage("null"), []string{"Lib"}, []string{"lib", "lib"}, []string{"app"}, []string{"../lib"}, []string{"apla.layout"}} {
		write("app", bad, "")
		if _, err := distributionManifests(); err == nil {
			t.Errorf("accepted invalid dependencies %v", bad)
		}
	}
	write("app", []string{"lib"}, "")
	write("lib", []string{"app"}, "")
	if _, err := distributionManifests(); err == nil {
		t.Fatal("accepted circular dependencies")
	}
	write("lib", nil, "")
	write("lib.zip", nil, "")
	if _, err := distributionManifests(); err == nil {
		t.Fatal("build directory would overwrite a dependency ZIP")
	}
}

func TestPluginDiscovery(t *testing.T) {
	makefile, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	const id = "example-new.2"
	writePluginManifest(t, id, nil, "")
	src := filepath.Join("plugins", id)
	write := func(path, value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("Makefile", string(makefile))
	write("go.mod", "module example.org/host\n\ngo 1.26.0\n")
	write(filepath.Join(src, "main.go"), "package main\nfunc main() {}\n")
	if _, err := packagePlugin(id); err == nil || !strings.Contains(err.Error(), "go.mod") {
		t.Fatalf("plugin without its own module: %v", err)
	}
	write(filepath.Join(src, "go.mod"), "module example.org/demo\n\ngo 1.26.0\n")
	write(filepath.Join(src, "bundle.js"), "example")
	write(filepath.Join(src, "build.sh"), "exit 1")
	config := filepath.Join(src, "build.json")
	write(config, fmt.Sprintf(`{"strip":true,"windowsGUI":true,"assetsSHA256":{"bundle.js":"%x"}}`, sha256.Sum256([]byte("example"))))
	items, err := distributionManifests()
	if err != nil || len(items) != 1 || items[0].ID != id || !items[0].build.Strip || !items[0].build.WindowsGUI {
		t.Fatal(items, err)
	}
	if _, err := exec.LookPath("make"); err == nil {
		// The shortcut must still build if a file already has this name.
		write(id, "")
		if out, err := exec.Command("make", "-n", id).CombinedOutput(); err != nil || !strings.Contains(string(out), "./packaging plugin") || !strings.Contains(string(out), id) {
			t.Fatalf("plugin Make goal: %s, %v", out, err)
		}
	}
	t.Setenv("GOWORK", "off")
	if err := run([]string{id}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pluginOut, "plugins.json")); !os.IsNotExist(err) {
		t.Fatal("single build unexpectedly updated the index")
	}
	z, err := zip.OpenReader(filepath.Join(pluginOut, id+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, entry := range z.File {
		if entry.Modified.Year() != 1980 || entry.Name == "build.json" || entry.Name == "build.sh" {
			t.Fatalf("unexpected ZIP metadata %s, %s", entry.Name, entry.Modified)
		}
	}
	expected := []string{"plugin.json", "bundle.js"}
	for _, system := range systems {
		for _, arch := range architectures {
			expected = append(expected, target{system, arch}.pluginEntry(id))
		}
	}
	for _, name := range expected {
		if _, err := fs.Stat(&z.Reader, name); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "bundle.js"), "modified")
	if err := run([]string{"plugin", id}); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("asset digest: %v", err)
	}
	for _, bad := range []string{`{"command":"build.sh"}`, `{"cgo":["bad-os"]}`, `null`, `{} {}`} {
		write(config, bad)
		if _, err := readManifest(id); err == nil {
			t.Fatalf("accepted invalid source build options %q", bad)
		}
	}
	if err := run([]string{"plugin", "../bad"}); err == nil || !strings.Contains(err.Error(), "invalid plugin id") {
		t.Fatalf("unsafe target: %v", err)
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
	assets := []string{
		"plugin.json", "page.js", "chat.css", "app.config.js", "assets/icons/test.svg", "static/data.json",
		"static/chat/index.html", "static/chat/assets/app.js", "dist/index.html", "dist/assets/index-12ab.js",
		"dist/assets/chunk.mjs", "dist/assets/chat.css", "dist/fonts/main.woff2", "dist/images/user.avif",
	}
	private := []string{
		"bin/old", "main.go", "agents.json", "Memory.md", "history/test.js", "vite.config.js",
		"dist/vite.config.js", "dist/webpack.config.mjs", "dist/node_modules/demo/index.js",
		"dist/data.json", "dist/i18n/zh.json", "dist/.hidden.js", "dist/.cache/app.js", "dist/main.go",
		"dist/assets/index.js.map", "dist/src/chat.js", "dist/assets/Config/secret.js", "dist/secret.pem",
	}
	for _, name := range append(assets, private...) {
		path := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		for link, target := range map[string]string{"link.js": "main.go", "linked": "history"} {
			if err := os.Symlink(filepath.Join(src, target), filepath.Join(src, "dist", link)); err != nil {
				t.Fatal(err)
			}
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

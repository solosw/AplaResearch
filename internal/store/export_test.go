package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
)

func TestExportPluginLinux(t *testing.T) {
	s := openStore(t)
	src := t.TempDir()
	entries := map[string]string{Platform: "bin/local.exe"}
	entries["linux-amd64"] = "bin/linux-amd64/demo"
	entries["linux-arm64"] = "bin/linux-arm64/demo"
	entries["windows-amd64"] = "assets/windows.exe"
	for platform, name := range entries {
		system, arch, _ := strings.Cut(platform, "-")
		write(t, filepath.Join(src, name), string(testplugin.Binary(t, system, arch, "")))
	}
	mapping, _ := json.Marshal(entries)
	manifest := fmt.Sprintf(`{"id":"demo","name":"Demo","version":"1.2.3","entries":%s}`, mapping)
	write(t, filepath.Join(src, "plugin.json"), manifest)
	assets := []string{
		"page.js", "chat.css", "settings.js", "settings.css", "app.config.js", "assets/icons/icon.svg", "static/data.json", "assets/i18n/zh.json", "static/fonts/demo.woff2",
		"static/chat/index.html", "static/chat/assets/app.js", "dist/index.html", "dist/assets/index-12ab.js",
		"dist/assets/chunk.mjs", "dist/assets/chat.css", "dist/fonts/main.woff2", "dist/images/user.avif",
	}
	for _, name := range assets {
		write(t, filepath.Join(src, name), name)
	}
	for _, name := range []string{
		".hidden.js", "README.md", "main.go", "agents.json", "history/test.js", "config/key.js", "history.db",
		"assets/.hidden/a.svg", "assets/.hidden.js", "assets/agents.json", "static/config.json", "static/logs/debug.js",
		"assets/key.pem", "static/main.go", "static/secret.json", "bin/linux-amd64/other.js", "vite.config.js",
		"dist/vite.config.js", "dist/webpack.config.mjs", "dist/node_modules/demo/index.js",
		"dist/data.json", "dist/i18n/zh.json", "dist/.hidden.js", "dist/.cache/app.js", "dist/main.go",
		"dist/assets/index.js.map", "dist/src/chat.js", "dist/assets/Config/secret.js", "dist/secret.pem",
	} {
		write(t, filepath.Join(src, name), "private")
	}
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	plugins, err := s.Plugins()
	if err != nil || len(plugins) != 1 {
		t.Fatalf("plugins %v, %v", plugins, err)
	}
	p := plugins[0]
	write(t, filepath.Join(p.DataPath, "tokens.js"), "private")
	write(t, p.LogPath, "private")
	for _, arch := range []string{"amd64", "arm64"} {
		target := "linux-" + arch
		t.Run(target, func(t *testing.T) {
			entry := entries[target]
			file := filepath.Join(s.Root, "Plugins", p.ID, entry)
			if err := os.Chmod(file, 0600); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := s.ExportPlugin(t.Context(), p, target, &buf); err != nil {
				t.Fatal(err)
			}
			if st, err := os.Stat(file); err != nil || st.Mode()&0111 != 0 {
				t.Fatalf("source permissions changed: %v %v", st, err)
			}
			zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil || len(zr.File) != len(assets)+2 {
				t.Fatalf("unexpected ZIP: %v %v", zr, err)
			}
			dir := filepath.Join(t.TempDir(), "extracted")
			if err := extractArchive(t.Context(), bytes.NewReader(buf.Bytes()), int64(buf.Len()), dir); err != nil {
				t.Fatal(err)
			}
			expectFile(t, filepath.Join(dir, "plugin.json"), manifest)
			for _, name := range assets {
				expectFile(t, filepath.Join(dir, name), name)
			}
			if err := checkNative(filepath.Join(dir, entry), target); err != nil {
				t.Fatal(err)
			}
			if mode, err := regular(filepath.Join(dir, entry)); err != nil || (mode&0111 == 0 && !strings.HasPrefix(Platform, "windows-")) {
				t.Fatalf("entry not executable: %v %v", mode, err)
			}
		})
	}
}

func TestExportPluginTheme(t *testing.T) {
	s := openStore(t)
	dir := filepath.Join(s.Root, "Plugins", "ocean")
	write(t, filepath.Join(dir, "plugin.json"), `{"id":"ocean","name":"Ocean","version":"1","protocol":"theme","colors":{"accent":"#17599c"}}`)
	write(t, filepath.Join(dir, "page.js"), "private")
	var buf bytes.Buffer
	p := Plugin{ID: "ocean", Version: "1"}
	if err := s.ExportPlugin(t.Context(), p, "linux-arm64", &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "plugin.json" {
		t.Fatalf("unexpected ZIP: %v %v", zr, err)
	}
	remote := openStore(t)
	req := link.Request{Op: link.ArchiveOp, Method: "install", ID: p.ID, ArchiveVersion: p.Version, ArchiveSize: int64(buf.Len())}
	if err := remote.PutArchive(t.Context(), req, bytes.NewReader(buf.Bytes()), nil); err != nil {
		t.Fatal(err)
	}
}

type cancelExportWriter struct{ cancel context.CancelFunc }

func (w cancelExportWriter) Write(b []byte) (int, error) {
	w.cancel()
	return len(b), nil
}

func TestExportPluginInvalid(t *testing.T) {
	s := openStore(t)
	dir := filepath.Join(s.Root, "Plugins", "demo")
	manifest := filepath.Join(dir, "plugin.json")
	const valid = `{"id":"demo","name":"Demo","version":"1","entries":{"linux-amd64":"bin/run"}}`
	p := Plugin{ID: "demo", Version: "1"}
	const target = "linux-amd64"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.ExportPlugin(ctx, p, target, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	write(t, filepath.Join(dir, "bin/run"), string(testplugin.Binary(t, "linux", "amd64", "")))
	for _, text := range []string{
		strings.Replace(valid, "demo", "other", 1),
		strings.Replace(valid, `"1"`, `"2"`, 1),
		strings.Replace(valid, "bin/run", "../outside", 1),
		strings.Replace(valid, target, "linux-arm64", 1),
		valid + strings.Repeat(" ", maxManifestSize),
	} {
		write(t, manifest, text)
		if err := s.ExportPlugin(t.Context(), p, target, io.Discard); err == nil {
			t.Errorf("accepted invalid manifest %.100s", text)
		}
	}
	write(t, manifest, valid)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	if err := s.ExportPlugin(ctx, p, target, cancelExportWriter{cancel}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during export: %v", err)
	}
	for _, platform := range []string{"", "linux-386", "darwin-arm64", "windows-amd64"} {
		if err := s.ExportPlugin(t.Context(), p, platform, io.Discard); err == nil {
			t.Errorf("accepted %q", platform)
		}
	}
	for _, bad := range []Plugin{{ID: "../demo", Version: "1"}, {ID: "demo", Version: "junk"}} {
		if err := s.ExportPlugin(t.Context(), bad, target, io.Discard); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	write(t, filepath.Join(dir, "bin/run"), string(testplugin.Binary(t, "linux", "arm64", "")))
	if err := s.ExportPlugin(t.Context(), p, target, io.Discard); err == nil {
		t.Fatal("accepted wrong ELF architecture")
	}
}

func TestExportPluginLinks(t *testing.T) {
	s := openStore(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "run"), string(testplugin.Binary(t, "linux", "amd64", "")))
	write(t, filepath.Join(outside, "leak.js"), "private")
	dir := filepath.Join(s.Root, "Plugins", "demo")
	manifest := filepath.Join(dir, "plugin.json")
	p := Plugin{ID: "demo", Version: "1"}
	const data = `{"id":"demo","name":"Demo","version":"1","entry":"bin/run"}`
	write(t, manifest, data)
	if err := os.Symlink(outside, filepath.Join(dir, "bin")); err != nil {
		t.Skip(err)
	}
	if err := s.ExportPlugin(t.Context(), p, "linux-amd64", io.Discard); err == nil {
		t.Fatal("followed linked entry parent")
	}
	write(t, manifest, strings.Replace(data, "bin/run", "run", 1))
	write(t, filepath.Join(dir, "run"), string(testplugin.Binary(t, "linux", "amd64", "")))
	if err := os.Mkdir(filepath.Join(dir, "dist"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"assets": outside, "page.js": filepath.Join(outside, "leak.js"),
		"dist/assets": outside, "dist/app.js": filepath.Join(outside, "leak.js"),
	} {
		if err := os.Symlink(src, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := s.ExportPlugin(t.Context(), p, "linux-amd64", &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("exported linked assets: %v %v", zr, err)
	}

	// A relative symlink into the package would pass os.Root's confinement.
	// Reject it as well if a resource gets swapped between scan and open.
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write(t, filepath.Join(dir, "app.js"), "runtime")
	write(t, filepath.Join(dir, "private"), "private")
	info, err := root.Lstat("app.js")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("app.js", "original"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("private", "app.js"); err != nil {
		t.Fatal(err)
	}
	if f, err := openExportFile(root, "app.js", info); err == nil {
		f.Close()
		t.Fatal("accepted a replaced file")
	}
}

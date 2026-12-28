package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
)

type zipEntry struct {
	name string
	body string
	mode fs.FileMode
}

func archiveBytes(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, item := range entries {
		h := &zip.FileHeader{Name: item.name}
		h.SetMode(item.mode)
		out, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte(item.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPreviewArchive(t *testing.T) {
	manifest := zipEntry{"demo/plugin.json", `{"id":"demo","name":"Demo","version":"1.0","icon":"logo.png","entries":{"linux-arm64":"bin/tool"}}`, 0600}
	icon := zipEntry{"demo/logo.png", string(iconPNG(t, 32, 32)), 0600}
	bin := zipEntry{"demo/bin/tool", "tool", 0700}
	data := archiveBytes(t, manifest, icon, bin)
	p, err := PreviewArchive(t.Context(), data, "linux-arm64")
	if err != nil || p.ID != "demo" || p.Version != "1.0" || p.Icon == "" {
		t.Fatal(p, err)
	}
	if _, err := PreviewArchive(t.Context(), data, "darwin-arm64"); err == nil {
		t.Fatal("accepted unsupported platform")
	}
	for _, bad := range [][]byte{archiveBytes(t, manifest, icon), archiveBytes(t, manifest, bin), archiveBytes(t, manifest, bin, icon, zipEntry{"outside", "", 0600})} {
		if _, err := PreviewArchive(t.Context(), bad, "linux-arm64"); err == nil {
			t.Fatal("accepted incomplete or mixed package")
		}
	}
}

func TestArchiveSafety(t *testing.T) {
	s := openStore(t)
	theme := zipEntry{"plugin.json", `{"id":"sample","name":"Theme","protocol":"theme","version":"1","colors":{"accent":"#ABCDEF"}}`, 0600}
	put := func(ctx context.Context, data []byte, lock func(string) (func(), error)) error {
		req := link.Request{Op: link.ArchiveOp, Method: "install", ArchiveSize: int64(len(data))}
		return s.PutArchive(ctx, req, bytes.NewReader(data), lock)
	}
	reject := func(data []byte) {
		t.Helper()
		if err := put(t.Context(), data, nil); err == nil {
			t.Fatal("accepted insecure ZIP")
		}
		if entries, err := os.ReadDir(filepath.Join(s.Root, "Plugins")); err != nil || len(entries) != 0 {
			t.Fatalf("leaked package: %v %v", entries, err)
		}
	}
	for _, name := range []string{"../outside", "sub/../../outside", "/absolute", `..\outside`, "C:/outside", "foo:bar", "a//b", "./foo", "bad\x00name", "trailing.", "trailing ", "con.txt", "a/Lpt²", "NUL .txt", "a/AUX/b", "com1/too", "x?", "*", "plugin.json", "Plugin.JSON", "other/plugin.json", strings.Repeat("a/", 33) + "file"} {
		t.Run(name, func(t *testing.T) { reject(archiveBytes(t, theme, zipEntry{name, "bad", 0600})) })
	}
	for _, mode := range []fs.FileMode{fs.ModeSymlink, fs.ModeNamedPipe, fs.ModeDevice, fs.ModeSocket} {
		reject(archiveBytes(t, theme, zipEntry{"link", "../../outside", mode | 0777}))
	}
	for _, names := range [][]string{{"x", "x"}, {"x", "x/y"}, {"x/y", "x"}, {"x/y", "X"}, {"x/y", "X/z"}, {"x/", "x/"}} {
		reject(archiveBytes(t, theme, zipEntry{name: names[0]}, zipEntry{name: names[1]}))
	}
	wrapper := theme
	wrapper.name = "wrap/plugin.json"
	reject(archiveBytes(t, wrapper, zipEntry{name: "other"}))
	wrapper.name = "deep/dir/plugin.json"
	reject(archiveBytes(t, wrapper))
	reject(archiveBytes(t, zipEntry{name: "missing"}))
	reject(archiveBytes(t, zipEntry{"plugin.json", strings.Replace(theme.body, "#ABCDEF", "#bad", 1), 0600}))
	reject(archiveBytes(t, zipEntry{"plugin.json", theme.body + strings.Repeat(" ", maxManifestSize), 0600}))
	reject([]byte("not a ZIP"))
	corrupt := archiveBytes(t, theme, zipEntry{"asset", "data", 0600})
	corrupt[bytes.Index(corrupt, []byte("data"))] ^= 1
	reject(corrupt)
	for _, size := range []uint32{1, maxExpandedSize, ^uint32(0)} {
		data := archiveBytes(t, theme, zipEntry{"asset", "data", 0600})
		offset := bytes.LastIndex(data, []byte("PK\x01\x02"))
		binary.LittleEndian.PutUint32(data[offset+24:], size)
		reject(data)
	}
	if _, err := archivePrefix(make([]*zip.File, maxArchiveEntries+1)); err == nil {
		t.Fatal("accepted too many entries")
	}
	app := zipEntry{"plugin.json", `{"id":"demo","name":"Demo","version":"1","entry":"main.exe"}`, 0600}
	reject(archiveBytes(t, app, zipEntry{"main.exe", "#!/bin/sh", 0600}))
	other := "arm64"
	if runtime.GOARCH == other {
		other = "amd64"
	}
	reject(archiveBytes(t, app, zipEntry{"main.exe", string(testplugin.Binary(t, runtime.GOOS, other, "")), 0600}))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	data := archiveBytes(t, theme)
	err := put(ctx, data, func(id string) (func(), error) {
		cancel()
		return func() {}, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled publication: %v", err)
	}
	if err := put(t.Context(), data, nil); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Plugins()
	if err != nil || len(ps) != 1 || ps[0].Enabled || ps[0].Colors["accent"] != "#ABCDEF" {
		t.Fatalf("theme: %+v %v", ps, err)
	}
}

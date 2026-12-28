package store

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/link"
)

func iconPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPluginIconValidation(t *testing.T) {
	dir := t.TempDir()
	valid := iconPNG(t, 256, 256)
	file := filepath.Join(dir, "icons", "logo.png")
	write(t, file, string(valid))
	const raw = `"icons/logo.png"`
	name, got, err := ReadPluginIcon(dir, json.RawMessage(raw))
	if err != nil || name != "icons/logo.png" || !bytes.Equal(got, valid) {
		t.Fatal(name, err)
	}
	reject := func(value string) {
		t.Helper()
		if _, _, err := ReadPluginIcon(dir, json.RawMessage(value)); err == nil {
			t.Errorf("accepted invalid icon %s", value)
		}
	}
	for _, bad := range []string{"false", "null", "1", `""`, `"../logo.png"`, `"/logo.png"`, `"icons/../icons/logo.png"`, `"./icons/logo.png"`,
		`"C:/logo.png"`, `"icons\\logo.png"`, `"icons/logo.png:stream.png"`, `"icons/aux.png"`, `"missing.png"`} {
		reject(bad)
	}
	for _, data := range [][]byte{nil, []byte("invalid"), valid[:len(valid)-5], append(bytes.Clone(valid), 1), iconPNG(t, 257, 1), iconPNG(t, 1, 257), make([]byte, link.MaxPluginIconSize+1)} {
		write(t, file, string(data))
		reject(raw)
	}
	write(t, file, string(valid))
	if err := os.Symlink(file, filepath.Join(dir, "linked.png")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Dir(file), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	reject(`"linked.png"`)
	reject(`"linked/logo.png"`)
}

func TestPluginIconArchive(t *testing.T) {
	s := openStore(t)
	src := t.TempDir()
	const manifest = `{"id":"sky","name":"Sky","version":"1","protocol":"theme","colors":{"accent":"#123456"},"icon":"art/sky.png"}`
	write(t, filepath.Join(src, "plugin.json"), manifest)
	if err := s.Install(src); err == nil || !strings.Contains(err.Error(), "icon") {
		t.Fatalf("missing icon accepted: %v", err)
	}
	icon := iconPNG(t, 24, 32)
	write(t, filepath.Join(src, "art", "sky.png"), string(icon))
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := s.ExportPlugin(t.Context(), Plugin{ID: "sky", Version: "1"}, "linux-arm64", &out); err != nil {
		t.Fatal(err)
	}
	remote := openStore(t)
	req := link.Request{Op: link.ArchiveOp, Method: "install", ID: "sky", ArchiveVersion: "1", ArchiveSize: int64(out.Len())}
	if err := remote.PutArchive(t.Context(), req, bytes.NewReader(out.Bytes()), nil); err != nil {
		t.Fatal(err)
	}
	plugins, err := remote.Plugins()
	if err != nil || len(plugins) != 1 || plugins[0].Icon != base64.StdEncoding.EncodeToString(icon) {
		t.Fatalf("missing SSH icon: %v %v", plugins, err)
	}
}

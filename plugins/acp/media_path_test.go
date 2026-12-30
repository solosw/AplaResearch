package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func write(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestPathRPCDoesNotExposeDocumentCopy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APLA_WORKSPACE", dir)
	write(t, dir, "example.txt", []byte("hello"))
	info, err := settingsRPC("chat.path", json.RawMessage(`{"action":"info","value":"example.txt"}`))
	if err != nil || !bytes.Contains(info, []byte(`"size":5`)) {
		t.Fatal(string(info), err)
	}
	for _, method := range []string{"chat.path", "workspace.editorBridge", "workspace.openEditor", "workspace.openDocument", "workspace.openURL", "workspace.document"} {
		if raw, err := settingsRPC(method, json.RawMessage(`{"action":"copy","value":"example.txt","path":"example.txt"}`)); err == nil || raw != nil {
			t.Fatalf("unexpected document access via %s", method)
		}
	}
}

func TestWindowEditor(t *testing.T) {
	seen := make(chan string, 1)
	page, err := vuepage.Open("export default {}", methods, func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		seen <- method + " " + string(raw)
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	params := json.RawMessage(`{"path":"src/example.go","line":3}`)
	addr := page.EditorURL()
	for _, invalid := range []string{"", page.URL() + "call", addr + "?other", strings.Replace(addr, "127.0.0.1", "example.invalid", 1)} {
		if _, err := windowEditor(t.Context(), invalid, params); err == nil {
			t.Fatal("accepted invalid bridge")
		}
	}
	if _, err := windowEditor(t.Context(), addr, params); err != nil {
		t.Fatal(err)
	}
	received := <-seen
	if received != "workspace.openEditor "+string(params) {
		t.Fatal(received)
	}
	page.Close()
	if _, err := windowEditor(t.Context(), addr, params); err == nil || strings.Contains(err.Error(), addr) {
		t.Fatal("closed or leaked bridge")
	}
}

func TestReadPreviewAndLimits(t *testing.T) {
	dir := t.TempDir()
	src := image.NewRGBA(image.Rect(0, 0, 1024, 512))
	for name, encode := range map[string]func(*bytes.Buffer) error{
		"x.png": func(out *bytes.Buffer) error { return png.Encode(out, src) },
		"x.jpg": func(out *bytes.Buffer) error { return jpeg.Encode(out, src, nil) },
		"x.gif": func(out *bytes.Buffer) error { return gif.Encode(out, src, nil) },
	} {
		var out bytes.Buffer
		if err := encode(&out); err != nil {
			t.Fatal(err)
		}
		write(t, dir, name, out.Bytes())
		result, err := readPath(dir, name, "preview")
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(result)
		if err != nil || len(data) >= 1<<20 {
			t.Fatalf("%s %d %v", name, len(data), err)
		}
		var value struct {
			MimeType string
			Data     []byte
		}
		if err := json.Unmarshal(data, &value); err != nil {
			t.Fatal(err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(value.Data))
		if err != nil || cfg.Width != 768 || cfg.Height != 384 || value.MimeType != "image/"+format {
			t.Fatalf("%s %v %v", value.MimeType, cfg, err)
		}
	}
	// A one-pixel WebP (VP8) with no external fixture or encoder dependency.
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "tiny.webp", webp)
	if _, err := readPath(dir, "tiny.webp", "preview"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "big.txt", []byte("not an image"))
	write(t, dir, "bad.jpg", []byte("not an image"))
	write(t, dir, "big.png", make([]byte, maxImage+1))
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, 8193, 1))); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "wide.png", out.Bytes())
	for _, name := range []string{"big.png", "wide.png", "bad.jpg", "big.txt"} {
		if _, err := readPath(dir, name, "preview"); err == nil {
			t.Error(name)
		}
	}
	if _, err := readPath(dir, "x.png", "copy"); err == nil {
		t.Error("preview accepted a copy operation")
	}
	if _, err := readPath(dir, "x.png", "other"); err == nil {
		t.Error("unknown action")
	}
}

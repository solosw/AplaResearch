//go:build !windows

package core_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/link"
)

func TestPluginIconSnapshot(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, client := startCore(t)
	dir := filepath.Join(s.Root, "Plugins", "sky")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), icon.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	const manifest = `{"id":"sky","name":"Sky","version":"1","protocol":"theme","colors":{"accent":"#123456"},"icon":"logo.png"}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := client.Update(t.Context(), link.Request{Op: "list"})
	if err != nil || len(snap.Plugins) != 1 || snap.Plugins[0].Icon != base64.StdEncoding.EncodeToString(icon.Bytes()) {
		t.Fatal(snap, err)
	}
	// Only the optional icon pushes the frame over the protocol limit.
	snap.Plugins[0].Description = strings.Repeat("x", (4<<20)-4096)
	snap.Plugins[0].Icon = strings.Repeat("A", 8192)
	var wire bytes.Buffer
	if err := link.Write(&wire, link.Reply{Snapshot: snap}); err != nil {
		t.Fatal(err)
	}
	var reply link.Reply
	if err := link.Read(&wire, &reply); err != nil {
		t.Fatal(err)
	}
	plugin := reply.Snapshot.Plugins[0]
	if plugin.Icon != "" || snap.Plugins[0].Icon == "" || plugin.Description != snap.Plugins[0].Description {
		t.Fatal("oversized snapshot lost plugin metadata or mutated the source")
	}
}

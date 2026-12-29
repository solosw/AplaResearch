package core_test

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
)

func TestDocumentCopyRequiresPinnedWorkspaceAndVersion(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	fixture(t, s.Root, "demo", "jsonrpc", "copy-test")
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	server, gui := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	client, err := link.New(gui)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		client.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	root := t.TempDir()
	file := filepath.Join(root, "demo.txt")
	if err := os.WriteFile(file, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := link.WithWorkspace(t.Context(), root)
	reject := func(id, version, path string) {
		t.Helper()
		if data, err := client.DocumentCopy(ctx, id, version, path); err == nil || data != nil {
			t.Fatalf("unexpected copy for %s %s %q", id, version, path)
		}
	}
	reject("demo", "1", "demo.txt")
	if _, err := client.Update(ctx, link.Request{Op: "workspace.open", Path: root}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.DocumentCopy(t.Context(), "demo", "1", "demo.txt"); err == nil {
		t.Fatal("missing workspace fell back to foreground")
	}
	data, err := client.DocumentCopy(ctx, "demo", "1", "demo.txt")
	if err != nil || string(data) != "example" {
		t.Fatal("missing authorized copy", err)
	}
	for _, path := range []string{"../demo.txt", file, "./demo.txt", "file:///tmp/demo.txt", ""} {
		reject("demo", "1", path)
	}
	reject("unknown", "1", "demo.txt")
	reject("demo", "2", "demo.txt")
	reject("demo", "", "demo.txt")
	if _, err := client.Update(ctx, link.Request{Op: "enable", ID: "demo", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	reject("demo", "1", "demo.txt")
}

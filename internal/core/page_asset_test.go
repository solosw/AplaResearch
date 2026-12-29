package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
	"github.com/solosw/AplaResearch/sdk/webasset"
)

func TestPageAsset(t *testing.T) {
	storageHome(t)
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Root, "Plugins", "sample")
	testplugin.Write(t, filepath.Join(dir, "sample.exe"))
	write := func(name string, data []byte) string {
		t.Helper()
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("plugin.json", []byte(`{"id":"sample","name":"Sample","version":"1","protocol":"jsonrpc","entry":"sample.exe"}`))
	const entry = "static/chat/index.html"
	const chunk = "dist/assets/chunk.js"
	content := bytes.Repeat([]byte{0, 1, 2, 255}, 1<<20+1) // exceeds the JSON frame limit
	write(entry, []byte("<title>example</title>"))
	write(chunk, content)
	write("dist/empty.css", nil)
	large := write("dist/large.js", nil)
	if err := os.Truncate(large, webasset.MaxSize+1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("sample", true); err != nil {
		t.Fatal(err)
	}
	client, _ := startStorageCore(t)
	root := t.TempDir()
	ctx := link.WithWorkspace(t.Context(), root)
	reject := func(ctx context.Context, id, version, path string) {
		t.Helper()
		if data, err := client.PageAsset(ctx, id, version, path); err == nil || data != nil {
			t.Errorf("granted asset %s %s %q", id, version, path)
		}
	}
	reject(ctx, "sample", "1", entry)
	if _, err := client.Update(ctx, link.Request{Op: "workspace.open", Path: root}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{entry: []byte("<title>example</title>"), chunk: content, "dist/empty.css": {}} {
		data, err := client.PageAsset(ctx, "sample", "1", name)
		if err != nil || !bytes.Equal(data, want) {
			t.Fatalf("%s returned %d bytes, %v", name, len(data), err)
		}
	}
	reject(t.Context(), "sample", "1", entry)
	reject(ctx, "sample", "", entry)
	reject(ctx, "sample", "2", entry)
	reject(ctx, "missing", "1", entry)
	for _, name := range []string{"plugin.json", "dist/../sample.exe", "dist/large.js", "dist/missing.js", "static/chat/../../dist/assets/chunk.js", "dist/assets/chunk.js/extra.js"} {
		reject(ctx, "sample", "1", name)
	}
	t.Run("symlinks", func(t *testing.T) {
		for linkName, dest := range map[string]string{"dist/alias.js": "assets/chunk.js", "dist/alias": "assets", "dist/outside": ".."} {
			if err := os.Symlink(filepath.FromSlash(dest), filepath.Join(dir, filepath.FromSlash(linkName))); err != nil {
				t.Skip(err)
			}
		}
		for _, name := range []string{"dist/alias.js", "dist/alias/chunk.js", "dist/outside/static/chat/index.html"} {
			reject(ctx, "sample", "1", name)
		}
	})
	// Bypass client-side validation. The core is responsible for enforcing
	// the resource boundary even when a request is forged on the wire.
	t.Run("core checks and revocation", func(t *testing.T) {
		srv := &server{store: s.ForConnection(), tasks: make(map[*workspaceTask]struct{})}
		if err := srv.store.Workspace("workspace.open", root); err != nil {
			t.Fatal(err)
		}
		request := link.Request{Version: link.Version, Op: link.PageAssetOp, ID: "sample", PluginVersion: "1", Workspace: &root, Path: chunk, Params: json.RawMessage("null")}
		server, desktop := net.Pipe()
		defer server.Close()
		defer desktop.Close()
		server.SetDeadline(time.Now().Add(5 * time.Second))
		desktop.SetDeadline(time.Now().Add(5 * time.Second))
		for _, change := range []func(*link.Request){
			func(r *link.Request) { r.Workspace = nil },
			func(r *link.Request) { r.PluginVersion = "" },
			func(r *link.Request) { r.HostCalls = true },
			func(r *link.Request) { r.Path = "plugin.json" },
			func(r *link.Request) { r.Path = "dist/../static/chat/index.html" },
		} {
			forged := request
			change(&forged)
			bad, peer := net.Pipe()
			bad.SetWriteDeadline(time.Now())
			err := srv.dispatch(ctx, bad, forged)
			bad.Close()
			peer.Close()
			if err == nil {
				t.Fatalf("accepted forged request %+v", forged)
			}
		}
		done := make(chan error, 1)
		go func() { done <- srv.dispatch(ctx, server, request) }()
		var header link.Reply
		if err := link.Read(desktop, &header); err != nil || header.Error != "" {
			t.Fatal("missing asset header", err, header.Error)
		}
		if err := s.CheckUpdate("sample"); !errors.Is(err, store.ErrRunning) {
			t.Fatal("resource read did not pin installation", err)
		}
		if _, _, err := srv.closeWorkspaceTasks(root); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("workspace close did not cancel pending resource write")
		}
		if err := s.CheckUpdate("sample"); err != nil {
			t.Fatal("resource lock not released", err)
		}
	})
	if _, err := client.Update(ctx, link.Request{Op: "enable", ID: "sample", Enabled: false}); err != nil {
		t.Fatal(err)
	}
	reject(ctx, "sample", "1", entry)
}

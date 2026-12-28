//go:build !windows

package core_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"github.com/hashicorp/yamux"
)

func startCore(t *testing.T) (*store.Store, *link.Client) {
	t.Helper()
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	server, gui := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	client, err := link.New(gui)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return s, client
}

func TestCloseWorkspaceWithBlockedStdin(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	s, client := startCore(t)
	_, other := startCore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	a, b := filepath.Join(home, "A"), filepath.Join(home, "B")
	for _, path := range []string{a, b} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	fixture(t, s.Root, "blocked", "stream", "blocked")
	fixture(t, s.Root, "echo", "stream", "cat")
	for _, id := range []string{"blocked", "echo"} {
		if err := s.SetEnabled(id, true); err != nil {
			t.Fatal(err)
		}
	}
	update := func(op, path string) {
		t.Helper()
		if _, err := client.Update(ctx, link.Request{Op: op, Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	open := func(c *link.Client, path, id string) net.Conn {
		t.Helper()
		ch, err := c.OpenStream(link.WithWorkspace(ctx, path), id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ch.Close() })
		return ch
	}
	update("workspace.open", a)
	blocked := open(client, a, "blocked")
	peer := open(other, a, "echo")
	// Exhaust both the OS pipe and the Yamux window. FIN is now behind
	// buffered input that the sleeping child will never consume.
	blocked.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
	n, err := blocked.Write(make([]byte, 1<<20))
	if n < 128<<10 || !errors.Is(err, yamux.ErrTimeout) {
		t.Fatalf("expected backpressure, wrote %d: %v", n, err)
	}
	var pidText []byte
	for len(pidText) == 0 {
		pidText, err = os.ReadFile(filepath.Join(s.Root, "Data", "blocked", "pid"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if ctx.Err() != nil {
			t.Fatal("blocked plugin failed to start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	pid, err := strconv.Atoi(string(pidText))
	if err != nil {
		t.Fatal(err)
	}
	update("workspace.open", b)
	streamB := open(client, b, "echo")
	update("workspace.forget", a)
	if err := s.SetEnabled("blocked", false); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckUpdate("blocked"); !errors.Is(err, store.ErrRunning) {
		t.Fatalf("switching or forgetting stopped A: %v", err)
	}
	if err := blocked.Close(); err != nil {
		t.Fatal(err)
	}
	update("workspace.close", "~/A")
	update("workspace.open", a)
	reopened := open(client, a, "echo")
	// Yamux still permits reads after our FIN. The core sends its FIN after Wait.
	blocked.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := blocked.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("blocked plugin did not finish: %v", err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("process %d still exists: %v", pid, err)
	}
	if err := s.CheckUpdate("blocked"); err != nil {
		t.Fatalf("plugin lock not released: %v", err)
	}
	for name, ch := range map[string]net.Conn{"B": streamB, "other A": peer, "reopened A": reopened} {
		if _, err := io.WriteString(ch, name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		buf := make([]byte, len(name))
		if _, err := io.ReadFull(ch, buf); err != nil || string(buf) != name {
			t.Fatalf("%s: %q %v", name, buf, err)
		}
	}
}

func TestConcurrentCores(t *testing.T) {
	setTestHome(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	a, first := startCore(t)
	fixture(t, a.Root, "demo", "stream", "wait")
	fixture(t, a.Root, "other", "stream", "noop")
	if err := a.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	b, second := startCore(t)
	next := t.TempDir()
	if err := os.Mkdir(filepath.Join(next, "Plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	fixture(t, next, "demo", "stream", "marker")
	src := filepath.Join(next, "Plugins/demo")
	manifest := `{"id":"demo","name":"demo","version":"2","protocol":"stream","entry":"marker.exe"}`
	if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	var streams []net.Conn
	// Close the second core first. Its Store must still see the first core's lock.
	for _, c := range []*link.Client{second, first} {
		ch, err := c.OpenStream(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		defer ch.Close()
		streams = append(streams, ch)
	}
	if err := b.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	if ch, err := first.OpenStream(ctx, "demo"); err == nil {
		ch.Close()
		t.Fatal("started another stream after disable")
	}
	if err := b.Uninstall("other"); err != nil {
		t.Fatal(err)
	}
	for _, ch := range streams {
		for _, err := range []error{b.CheckUpdate("demo"), b.Install(src), b.Update("demo", src), b.Uninstall("demo")} {
			if !errors.Is(err, store.ErrRunning) {
				t.Fatalf("expected running plugin: %v", err)
			}
		}
		if _, err := io.WriteString(ch, "done\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(ch); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Update("demo", src); err != nil {
		t.Fatal(err)
	}
	snap, err := first.Update(ctx, link.Request{Op: "list"})
	if err != nil || len(snap.Plugins) != 1 || snap.Plugins[0].Enabled {
		t.Fatalf("stale snapshot: %+v, %v", snap, err)
	}
	if ch, err := first.OpenStream(ctx, "demo"); err == nil {
		ch.Close()
		t.Fatal("old opt-in ran updated package")
	}
	if _, err := os.Stat(filepath.Join(a.Root, "Data/demo/ran")); !os.IsNotExist(err) {
		t.Fatal("updated package started", err)
	}
	if err := b.Uninstall("demo"); err != nil {
		t.Fatal(err)
	}
}

//go:build !windows

package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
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

func waitBlockedPID(t *testing.T, ctx context.Context, s *store.Store, id string) int {
	t.Helper()
	for {
		data, err := os.ReadFile(filepath.Join(s.Root, "Data", id, "pid"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if len(data) != 0 {
			pid, err := strconv.Atoi(string(data))
			if err != nil || pid <= 0 {
				t.Fatalf("invalid pid %q for %s", data, id)
			}
			return pid
		}
		select {
		case <-ctx.Done():
			t.Fatalf("blocked plugin %s failed to start: %v", id, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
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
	pid := waitBlockedPID(t, ctx, s, "blocked")
	update("workspace.open", b)
	streamB := open(client, b, "echo")
	update("workspace.forget", a)
	if err := s.CheckUpdate("blocked"); !errors.Is(err, store.ErrRunning) {
		t.Fatalf("switching or forgetting stopped A: %v", err)
	}
	if err := blocked.Close(); err != nil {
		t.Fatal(err)
	}
	update("workspace.close", "~/A")
	peerNew := open(other, a, "echo")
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
	for name, ch := range map[string]net.Conn{"B": streamB, "other A": peer, "new other A": peerNew, "reopened A": reopened} {
		if _, err := io.WriteString(ch, name); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		buf := make([]byte, len(name))
		if _, err := io.ReadFull(ch, buf); err != nil || string(buf) != name {
			t.Fatalf("%s: %q %v", name, buf, err)
		}
	}
}

func TestWorkspaceAccessIsConnectionLocal(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	s, first := startCore(t)
	fixture(t, s.Root, "info", "jsonrpc", "where")
	if err := s.SetEnabled("info", true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	update := func(c *link.Client, op, path string) *link.Snapshot {
		t.Helper()
		snap, err := c.Update(ctx, link.Request{Op: op, Path: path})
		if err != nil || snap.Warning != "" {
			t.Fatalf("%s: %+v %v", op, snap, err)
		}
		return snap
	}
	reject := func(c *link.Client, path string) {
		t.Helper()
		if err := c.Call(link.WithWorkspace(ctx, path), "info", "where", nil, nil); err == nil {
			t.Fatalf("accepted workspace %q", path)
		}
	}
	a, b := t.TempDir(), t.TempDir()
	update(first, "workspace.open", a)
	_, second := startCore(t)
	if snap := update(second, "list", ""); snap.Workspace != a {
		t.Fatalf("did not restore A: %+v", snap)
	}
	update(first, "workspace.open", b)
	update(first, "workspace.close", a)
	if snap := update(second, "list", ""); snap.Workspace != a || !slices.Equal(snap.OpenWorkspaces, []string{a}) || !slices.Equal(snap.Recent, []string{b, a}) {
		t.Fatalf("peer changed active workspaces: %+v", snap)
	}
	reject(first, a)
	reject(second, b)
	var calls sync.WaitGroup
	for c, path := range map[*link.Client]string{first: b, second: a} {
		c.SetHostHandler(func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
			bound, _ := link.WorkspaceFromContext(ctx)
			return json.Marshal(bound)
		})
		for _, call := range []context.Context{ctx, link.WithWorkspace(ctx, path)} {
			calls.Go(func() {
				var got struct {
					Env  string
					Host struct{ Result string }
				}
				bound, _ := link.WorkspaceFromContext(call)
				if err := c.Call(call, "info", "where", nil, &got); err != nil || got.Env != path || got.Host.Result != bound {
					t.Errorf("RPC in %q: %+v %v", path, got, err)
				}
			})
		}
	}
	calls.Wait()
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	reject(second, a)
	update(second, "workspace.close", "")
	if cur, _, err := s.Workspaces(); err != nil || cur != b {
		t.Fatalf("legacy close changed peer selection: %q %v", cur, err)
	}
	if err := os.Mkdir(a, 0700); err != nil {
		t.Fatal(err)
	}
	update(first, "workspace.open", a)
	reject(second, a)
	if current, _, opened, err := s.WorkspaceSnapshot(); err != nil || current != a || !slices.Equal(opened, []string{b, a}) {
		t.Fatalf("restore state lost another window: %q %v %v", current, opened, err)
	}
}

func TestPageLeaseProtectsInstallation(t *testing.T) {
	setTestHome(t, t.TempDir())
	a, first := startCore(t)
	fixture(t, a.Root, "demo", "jsonrpc", "noop")
	if err := a.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	b, _ := startCore(t)
	path := t.TempDir()
	ctx := link.WithWorkspace(t.Context(), path)
	if _, err := first.Update(ctx, link.Request{Op: "workspace.open", Path: path}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.PinPlugin(ctx, "demo", "old"); err == nil {
		t.Fatal("pinned a changed version")
	}
	pin, err := first.PinPlugin(ctx, "demo", "1")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if err := b.CheckUpdate("demo"); !errors.Is(err, store.ErrRunning) {
		t.Fatalf("unprotected page: %v", err)
	}
	if _, err := first.Update(ctx, link.Request{Op: "workspace.close", Path: path}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for errors.Is(b.CheckUpdate("demo"), store.ErrRunning) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := b.CheckUpdate("demo"); err != nil {
		t.Fatal(err)
	}
}

func TestDisableNonpersistentTasks(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, first := startCore(t)
	_, second := startCore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	fixture(t, s.Root, "demo", "jsonrpc", "blocked")
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	pin, err := second.PinPlugin(ctx, "demo", "1")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	result := make(chan error, 1)
	go func() { result <- second.Call(ctx, "demo", "probe", nil, nil) }()
	pid := waitBlockedPID(t, ctx, s, "demo")
	if _, err := first.Update(ctx, link.Request{Op: "enable", ID: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("disabled RPC %d still running: %v", pid, err)
	}
	if err := <-result; err == nil || ctx.Err() != nil {
		t.Fatalf("expected cancellation by disable: %v, context: %v", err, ctx.Err())
	}
	if err := s.Uninstall("demo"); err != nil {
		t.Fatalf("pending RPC or page lease after disable: %v", err)
	}
}

func TestDisableStreamsAcrossCores(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, first := startCore(t)
	_, second := startCore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, id := range []string{"demo", "other"} {
		fixture(t, s.Root, id, "stream", "cat")
		if err := s.SetEnabled(id, true); err != nil {
			t.Fatal(err)
		}
	}
	open := func(c *link.Client, id string) net.Conn {
		t.Helper()
		ch, err := c.OpenStream(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ch.Close() })
		return ch
	}
	echo := func(ch net.Conn) {
		t.Helper()
		if _, err := io.WriteString(ch, "hello"); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 5)
		if _, err := io.ReadFull(ch, buf); err != nil || string(buf) != "hello" {
			t.Fatalf("echo: %q %v", buf, err)
		}
	}
	local, peer := open(first, "demo"), open(second, "demo")
	other := open(second, "other")
	echo(local)
	echo(peer)
	if _, err := first.Update(ctx, link.Request{Op: "enable", ID: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckUpdate("demo"); err != nil {
		t.Fatalf("disable returned while a stream held the installation: %v", err)
	}
	if ch, err := second.OpenStream(ctx, "demo"); err == nil {
		ch.Close()
		t.Fatal("started another stream after disable")
	}
	if _, err := second.Update(ctx, link.Request{Op: "enable", ID: "demo", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []net.Conn{local, peer} {
		ch.SetDeadline(time.Now().Add(2 * time.Second))
		// Yamux may accept a local write after FIN, but it must never reach a plugin.
		_, _ = io.WriteString(ch, "stale")
		if n, err := ch.Read(make([]byte, 5)); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("old stream survived re-enable: %d %v", n, err)
		}
	}
	echo(other)
	echo(open(first, "demo"))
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
	if err := b.Uninstall("other"); err != nil {
		t.Fatal(err)
	}
	for _, ch := range streams {
		for _, err := range []error{b.CheckUpdate("demo"), b.Install(src), b.Update("demo", src)} {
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
	// A held installation lock must still block removal after the opt-in is
	// revoked, even if the operation holding it is on another connection.
	_, release, err := a.Acquire("demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetEnabled("demo", false); err != nil {
		t.Fatal(err)
	}
	if err := b.Uninstall("demo"); !errors.Is(err, store.ErrRunning) {
		t.Fatalf("removed pinned installation: %v", err)
	}
	release()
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

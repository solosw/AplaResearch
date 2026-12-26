//go:build !windows

package pages

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aplaresearch/internal/link"
)

func TestWorkspaceStreamLifetime(t *testing.T) {
	setTestHome(t, t.TempDir())
	remote := desktopCore(t)
	home := t.TempDir()
	setTestHome(t, home)
	local := desktopCore(t)
	d := newDesktop(t.Context(), func() {})
	t.Cleanup(d.Close)
	d.setClient(local)

	dir := filepath.Join(home, "AplaResearch", "Plugins", "echo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const manifest = `{"id":"echo","name":"Echo","version":"1","entry":"run","protocol":"stream"}`
	const script = `#!/bin/sh
printf '%s\n' "$$"
while IFS= read -r message; do
    printf '%s %s %s\n' "$$" "$APLA_WORKSPACE" "$message"
done
`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	d.manage(link.Request{Op: "enable", ID: "echo", Enabled: true})
	completeOperation(t, d)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type stream struct {
		w          *workspaceSession
		pid        int
		exchange   func(string)
		wantClosed func()
	}
	open := func() stream {
		t.Helper()
		path := t.TempDir()
		d.manage(link.Request{Op: "workspace.open", Path: path})
		completeOperation(t, d)
		w := d.active
		if w == nil || w.path != path || w.client != local {
			t.Fatalf("opening %q: active %q, warning %q", path, d.workspace, d.warning)
		}
		conn, err := d.OpenStream(ctx, "echo")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		r := bufio.NewReader(conn)
		var pid int
		if _, err := fmt.Fscanln(r, &pid); err != nil || pid <= 0 {
			t.Fatalf("handshake for %q: pid %d, error %v", path, pid, err)
		}
		exchange := func(message string) {
			t.Helper()
			if _, err := fmt.Fprintln(conn, message); err != nil {
				t.Fatalf("write %q: %v", message, err)
			}
			want := fmt.Sprintf("%d %s %s\n", pid, path, message)
			if got, err := r.ReadString('\n'); err != nil || got != want {
				t.Fatalf("got %q (%v), want %q", got, err, want)
			}
			if !d.sessionRunning(w) {
				t.Fatalf("live stream in %q not counted as running", path)
			}
		}
		wantClosed := func() {
			t.Helper()
			if _, err := r.ReadByte(); err == nil || ctx.Err() != nil {
				t.Fatalf("stream in %q did not stop before caller cancellation: %v", path, err)
			}
		}
		exchange("ready")
		return stream{w, pid, exchange, wantClosed}
	}

	a := open()
	b := open()
	if a.pid == b.pid {
		t.Fatal("two workspaces shared a plugin process")
	}
	a.exchange("after opening B")
	b.exchange("while A is running")

	// Another offline core opens the same path under a different connection.
	snap, err := remote.Update(ctx, link.Request{Op: "workspace.open", Path: a.w.path})
	if err != nil {
		t.Fatal(err)
	}
	d.complete(response{connecting: true, client: remote, endpoint: sshPrefix + "test", snapshot: snap})
	if d.client != remote || d.workspace != a.w.path {
		t.Fatal("did not switch to the simulated SSH connection")
	}
	a.exchange("on SSH")
	b.exchange("on SSH")
	d.focusSession(a.w)
	if d.busy {
		completeOperation(t, d)
	}
	if d.active != a.w {
		t.Fatal("did not return to the original session")
	}
	a.exchange("back in A")
	d.closeSession(a.w)
	completeOperation(t, d)
	a.wantClosed()
	if d.sessionFor(local, a.w.path) != nil || d.sessionFor(remote, a.w.path) == nil || d.sessionFor(local, b.w.path) != b.w {
		t.Fatal("closing A did not preserve the other sessions")
	}
	b.exchange("after closing A")

	d.Close()
	b.wantClosed()
	if d.active != nil || len(d.openSessions()) != 0 {
		t.Fatal("desktop left workspace sessions open")
	}
	for _, client := range []*link.Client{local, remote} {
		select {
		case <-client.Done():
		default:
			t.Fatal("desktop left a core connected")
		}
	}
}

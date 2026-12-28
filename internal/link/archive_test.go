package link

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArchiveHandshake(t *testing.T) {
	client, core := fakeCore(t)
	zipPath := filepath.Join(t.TempDir(), "desktop-only.zip")
	if err := os.WriteFile(zipPath, make([]byte, maxHeader+1), 0600); err != nil {
		t.Fatal(err)
	}
	req := Request{Op: "install", ID: "demo", ArchiveVersion: "1"}
	call := func(ctx context.Context) func() error {
		return func() error { _, err := client.UpdateArchive(ctx, req, zipPath); return err }
	}
	for _, reply := range []Reply{{Error: "unsupported archive.v1"}, {Snapshot: &Snapshot{}}} {
		stream, header, done := beginCall(t, core, call(t.Context()))
		if header.Version != Version || header.Op != ArchiveOp || header.Method != "install" || header.Path != "" ||
			header.ArchiveSize != maxHeader+1 || header.ID != "demo" || header.ArchiveVersion != "1" {
			t.Fatalf("bad archive header: %+v", header)
		}
		send(t, stream, reply)
		if err := <-done; err == nil || !strings.Contains(err.Error(), reply.Error) {
			t.Fatalf("legacy core: %v", err)
		}
		if n, err := stream.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("sent body without acknowledgement: %d %v", n, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, _, done := beginCall(t, core, call(ctx))
	send(t, stream, Reply{ArchiveReady: true})
	if _, err := stream.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("upload: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not interrupt blocked upload")
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	stream, _, done = beginCall(t, core, call(ctx))
	send(t, stream, Reply{ArchiveReady: true})
	send(t, stream, Reply{Error: "disk full"})
	if err := <-done; err == nil || err.Error() != "disk full" {
		t.Fatalf("early rejection: %v", err)
	}
	ctx, expire := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer expire()
	if err := call(ctx)(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}

func TestArchiveBlockedOpen(t *testing.T) {
	local, remote := net.Pipe()
	defer remote.Close()
	client, err := New(local)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	filename := filepath.Join(t.TempDir(), "demo.zip")
	if err := os.WriteFile(filename, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = client.UpdateArchive(ctx, Request{Op: "install"}, filename)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second {
		t.Fatalf("blocked opening stream for %v: %v", time.Since(start), err)
	}
}

func TestArchiveInvalidRequests(t *testing.T) {
	client, _ := fakeCore(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "local.zip")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{{Op: "uninstall"}, {Op: "update"}, {Op: "install", Path: dir}, {Op: "install", ArchiveVersion: "1"}} {
		if _, err := client.UpdateArchive(t.Context(), req, file); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
	req := Request{Op: "install"}
	for _, name := range []string{dir, "relative.zip", filepath.Join(dir, "missing")} {
		if _, err := client.UpdateArchive(t.Context(), req, name); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	for _, size := range []int64{0, MaxArchiveSize + 1} {
		if err := os.Truncate(file, size); err != nil {
			t.Fatal(err)
		}
		if _, err := client.UpdateArchive(t.Context(), req, file); err == nil {
			t.Fatalf("accepted %d bytes", size)
		}
	}
	if _, err := client.Update(t.Context(), Request{Op: "install", Path: dir, ArchiveVersion: "1"}); err == nil {
		t.Fatal("sent archive metadata via legacy operation")
	}
}

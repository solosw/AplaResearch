package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

func TestPeerValidation(t *testing.T) {
	workspace := t.TempDir()
	params, _ := json.Marshal(`{"fixture":true}`)
	open := link.Request{Op: "peer.open", ID: "demo", PluginVersion: "1", Params: params}
	for _, change := range []func(*link.Request){
		func(r *link.Request) { r.Path = "other.exe" },
		func(r *link.Request) { r.HostCalls = true },
		func(r *link.Request) { r.Method = "--other" },
		func(r *link.Request) { r.Workspace = &workspace },
		func(r *link.Request) { r.PluginVersion = "" },
		func(r *link.Request) { r.Op = "peer.attach"; r.Workspace = &workspace },
		func(r *link.Request) { r.Op = "peer.attach"; r.Params = json.RawMessage("null") },
	} {
		req := open
		change(&req)
		if _, err := validatePeer(req, workspace); err == nil {
			t.Fatalf("accepted forged peer request %+v", req)
		}
	}
	for _, text := range []string{"", "{}", "[]", "false", "null", "{", strings.Repeat(" ", 2048) + `{"k":1}`} {
		open.Params, _ = json.Marshal(text)
		if _, err := validatePeer(open, ""); err == nil {
			t.Fatalf("accepted invalid peer JSON %q", text)
		}
	}
}

func TestPeerTicketExpires(t *testing.T) {
	t.Parallel()
	server, client := net.Pipe()
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 14*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { defer server.Close(); done <- attachPeer(ctx, server) }()
	start := time.Now()
	var reply link.Reply
	var ticket sshchannel.Ticket
	if link.Read(client, &reply) != nil || json.Unmarshal(reply.Result, &ticket) != nil || !ticket.Valid() {
		t.Fatal("missing ticket")
	}
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(ticket.Port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, ticket.Secret[:1]) // The deadline includes authentication.
	if err := <-done; err != nil || time.Since(start) < 10*time.Second || ctx.Err() != nil {
		t.Fatalf("unexpected ticket lifetime %v: %v", time.Since(start), err)
	}
}

func TestPeerLifecycle(t *testing.T) {
	// Build before switching HOME so the fixture uses the normal toolchain cache.
	home := t.TempDir()
	dir := filepath.Join(home, "AplaResearch", "Plugins", "demo")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", filepath.Join(dir, "demo.exe"), "./testdata/peer")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build peer: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"id":"demo","name":"Fixture","version":"1","entry":"demo.exe","protocol":"jsonrpc","peer":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	setTestHome(t, home)
	t.Setenv("APLA_TEST_SECRET", "private")
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	rawDir := filepath.Join(s.Root, "Plugins", "plain")
	testplugin.Write(t, filepath.Join(rawDir, "cat.exe"))
	if err := os.WriteFile(filepath.Join(rawDir, "plugin.json"), []byte(`{"id":"plain","name":"Plain","version":"1","protocol":"stream","entry":"cat.exe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("plain", true); err != nil {
		t.Fatal(err)
	}
	client, _ := startStorageCore(t)
	root := t.TempDir()
	ctx := link.WithWorkspace(t.Context(), root)
	update := func(op string, path string) {
		t.Helper()
		if _, err := client.Update(ctx, link.Request{Op: op, ID: "demo", Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(c net.Conn, want string) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		b := make([]byte, len(want))
		if _, err := io.ReadFull(c, b); err != nil || string(b) != want {
			t.Fatalf("read %q, want %q: %v", b, want, err)
		}
	}
	closed := func(c net.Conn) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil || os.IsTimeout(err) {
			t.Fatalf("channel not closed: %d %v", n, err)
		}
	}
	unlocked := func() {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			err := s.CheckUpdate("demo")
			if err == nil {
				return
			}
			if !errors.Is(err, store.ErrRunning) || time.Now().After(deadline) {
				t.Fatalf("peer lock: %v", err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	open := func(ctx context.Context, params string) net.Conn {
		t.Helper()
		c, err := client.OpenPeer(ctx, "demo", "1", json.RawMessage(params))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		read(c, params)
		return c
	}
	attach := func(ctx context.Context) (net.Conn, sshchannel.Ticket) {
		t.Helper()
		c, ticket, err := client.AttachPeer(ctx, "demo", "1")
		if err != nil || !ticket.Valid() {
			t.Fatal("attach", err)
		}
		t.Cleanup(func() { c.Close() })
		return c, ticket
	}
	dial := func(ticket sshchannel.Ticket) net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(ticket.Port), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	params := ` { "text" : "<abc>&" } `
	open(ctx, params).Close() // No workspace exists yet.
	unlocked()
	if c, _, err := client.AttachPeer(ctx, "demo", "1"); err == nil || c != nil {
		t.Fatal("unopened workspace")
	}
	update("workspace.open", root)
	if c, _, err := client.AttachPeer(t.Context(), "demo", "1"); err == nil || c != nil {
		t.Fatal("used default workspace")
	}
	reject := func(version string) {
		t.Helper()
		if c, err := client.OpenPeer(ctx, "demo", version, json.RawMessage(params)); err == nil || c != nil {
			t.Fatal("unexpected peer")
		}
		if c, ticket, err := client.AttachPeer(ctx, "demo", version); err == nil || c != nil || ticket.Valid() {
			t.Fatal("unexpected ticket")
		}
	}
	reject("2")
	reject("")
	if c, err := client.OpenPeer(ctx, "plain", "1", json.RawMessage(params)); err == nil || c != nil {
		t.Fatal("raw stream plugin used as peer")
	}
	if c, _, err := client.AttachPeer(ctx, "plain", "1"); err == nil || c != nil {
		t.Fatal("raw stream plugin used as attachment")
	}
	ordinaryDir := filepath.Join(s.Root, "Plugins", "ordinary")
	testplugin.Write(t, filepath.Join(ordinaryDir, "unprivileged.exe"))
	if err := os.WriteFile(filepath.Join(ordinaryDir, "plugin.json"), []byte(`{"id":"ordinary","name":"Ordinary","version":"1","protocol":"jsonrpc","entry":"unprivileged.exe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("ordinary", true); err != nil {
		t.Fatal(err)
	}
	if c, err := client.OpenPeer(ctx, "ordinary", "1", json.RawMessage(params)); err == nil || c != nil {
		t.Fatal("undeclared peer started")
	}
	if c, _, err := client.AttachPeer(ctx, "ordinary", "1"); err == nil || c != nil {
		t.Fatal("undeclared peer attached")
	}
	other, drop := startStorageCore(t)
	worker, err := other.OpenPeer(ctx, "demo", "1", json.RawMessage(params))
	if err != nil {
		t.Fatal(err)
	}
	read(worker, params)
	drop()
	worker.Close()
	unlocked()
	peer := open(ctx, params)
	attached, ticket := attach(ctx)
	ipc := dial(ticket)
	if !errors.Is(s.CheckUpdate("demo"), store.ErrRunning) {
		t.Fatal("no installation pin")
	}
	io.WriteString(peer, "abc\x00")
	read(peer, "abc\x00")
	io.WriteString(attached, "early")
	io.WriteString(ipc, ticket.Secret+"payload\xff")
	read(attached, "payload\xff")
	read(ipc, "early")
	if c, err := net.DialTimeout("tcp4", ipc.RemoteAddr().String(), time.Second); err == nil {
		c.Close()
		t.Fatal("ticket reused")
	}
	update("workspace.close", root)
	closed(ipc)
	closed(attached)
	io.WriteString(peer, "alive")
	read(peer, "alive")
	peer.Close()
	unlocked()
	update("workspace.open", root)
	bad, ticket := attach(ctx)
	io.WriteString(dial(ticket), strings.Repeat("!", len(ticket.Secret)))
	closed(bad)
	unlocked()
	pending, _ := attach(ctx)
	pending.Close()
	unlocked()
	cancelCtx, cancel := context.WithCancel(ctx)
	_, ticket = attach(cancelCtx)
	unauthenticated := dial(ticket)
	cancel()
	closed(unauthenticated)
	unlocked()
	blockedCtx, cancel := context.WithCancel(ctx)
	blocked := open(blockedCtx, `{"block":true}`)
	blocked.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	if n, err := blocked.Write(make([]byte, 1<<20)); n == 0 || err == nil {
		t.Fatal("expected blocked stdin", n, err)
	}
	cancel()
	unlocked()
	peer = open(ctx, params)
	attached, ticket = attach(ctx)
	ipc = dial(ticket)
	io.WriteString(ipc, ticket.Secret+"ok")
	read(attached, "ok")
	update("enable", "") // Disable revokes both sides before acknowledging.
	closed(peer)
	closed(ipc)
	closed(attached)
	unlocked()
	reject("1")
	update("uninstall", "")
	reject("1")
}

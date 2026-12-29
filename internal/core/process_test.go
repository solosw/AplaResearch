//go:build !windows

package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
	"github.com/solosw/AplaResearch/sdk/workerlock"
)

func TestPersistentCore(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, c := startCore(t)
	fixture(t, s.Root, "demo", "jsonrpc", "resident")
	m := []byte(`{"id":"demo","name":"Demo","version":"1","persistent":true,"entry":"resident.exe"}`)
	if err := os.WriteFile(filepath.Join(s.Root, "Plugins", "demo", "plugin.json"), m, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	snap, err := c.Update(ctx, link.Request{Op: "enable", ID: "demo", Enabled: true})
	if err != nil || len(snap.Plugins) != 1 || !snap.Plugins[0].Persistent {
		t.Fatal(snap, err)
	}
	a, b := t.TempDir(), t.TempDir()
	for _, path := range []string{a, b} {
		if _, err := c.Update(ctx, link.Request{Op: "workspace.open", Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	_, second := startCore(t)
	probe := func(client *link.Client, path, method string, seq int) int {
		t.Helper()
		var result struct {
			PID, Sequence int
			Workspace     string
		}
		err := client.Call(link.WithWorkspace(ctx, path), "demo", method, nil, &result)
		if err != nil || result.Workspace != path || result.Sequence != seq || result.PID <= 0 {
			t.Fatalf("%q %s: %+v %v", path, method, result, err)
		}
		return result.PID
	}
	if err := c.CallVersion(link.WithWorkspace(ctx, a), "demo", "old", "probe", nil, nil); err == nil {
		t.Fatal("accepted a call from a stale page")
	}
	first := probe(c, a, "probe", 2)
	if first != probe(c, a, "probe", 3) || first == probe(c, b, "probe", 2) || first == probe(c, a, "probe.poll", 2) || first == probe(second, a, "probe", 2) {
		t.Fatal("incorrect process reuse")
	}
	items, err := c.Processes(ctx, "demo")
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	if err = c.StopProcess(ctx, "demo", items[0].ID); err == nil {
		t.Fatal("accepted RPC process as a worker")
	}
	if err = c.Call(link.WithWorkspace(ctx, a), "demo", "crash", nil, nil); err == nil {
		t.Fatal("lost crash")
	}
	if probe(c, a, "probe", 2) == first {
		t.Fatal("reused broken process")
	}
	if _, err = c.Update(ctx, link.Request{Op: "workspace.close", Path: a}); err != nil {
		t.Fatal(err)
	}
	items, err = c.Processes(ctx, "demo")
	if err != nil || len(items) != 4 {
		t.Fatal(items, err)
	}
	for _, item := range items {
		if item.ExitedAt.IsZero() != (item.Workspace == b) || item.PID == first && (item.State != "failed" || item.ExitError == "") || item.Owner != "" {
			t.Fatal(item)
		}
	}
	pin, err := second.PinPlugin(link.WithWorkspace(ctx, a), "demo", "1")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	if _, err = c.Update(ctx, link.Request{Op: "enable", ID: "demo"}); err != nil {
		t.Fatal(err)
	}
	if err = c.Call(ctx, "demo", "probe", nil, nil); err == nil {
		t.Fatal("started disabled plugin")
	}
	// Disable must retire the other RPC and its page pin before returning.
	if err := s.CheckUpdate("demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Update(ctx, link.Request{Op: "enable", ID: "demo", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	probe(second, a, "probe", 2)
}

func TestUpdateRetiresOnlyIdleLocalRPC(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, first := startCore(t)
	_, second := startCore(t)
	src := t.TempDir()
	testplugin.Write(t, filepath.Join(src, "resident.exe"))
	archive := func(version string) string {
		t.Helper()
		manifest := `{"id":"demo","name":"Demo","version":"` + version + `","persistent":true,"entry":"resident.exe"}`
		if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		return testplugin.Archive(t, src)
	}
	ctx := t.Context()
	if _, err := first.UpdateArchive(ctx, link.Request{Op: "install"}, archive("1")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	probe := func(c *link.Client, method string) int {
		t.Helper()
		var result struct{ PID int }
		if err := c.Call(ctx, "demo", method, nil, &result); err != nil || result.PID <= 0 {
			t.Fatal(err, result)
		}
		return result.PID
	}
	req := link.Request{Op: "update", ID: "demo"}
	next := archive("2")
	reject := func(c *link.Client) {
		t.Helper()
		if _, err := c.UpdateArchive(ctx, req, next); err == nil || err.Error() != store.ErrRunning.Error() {
			t.Fatalf("expected running plugin: %v", err)
		}
	}
	pid := probe(first, "probe")
	reject(second)
	if probe(first, "probe") != pid {
		t.Fatal("another connection retired our RPC")
	}
	pin, err := first.PinPlugin(ctx, "demo", "1")
	if err != nil {
		t.Fatal(err)
	}
	reject(first)
	if probe(first, "probe") != pid {
		t.Fatal("update retired a pinned page's RPC")
	}
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	// A detached worker can retain its own lock after its launching RPC exits.
	worker, err := workerlock.HoldWorker(filepath.Join(s.Root, "Data", "demo"), "demo")
	if err != nil {
		t.Fatal(err)
	}
	reject(first)
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	pid = probe(first, "probe")
	poll := probe(first, "probe.poll")
	snap, err := first.UpdateArchive(ctx, req, next)
	if err != nil || len(snap.Plugins) != 1 || snap.Plugins[0].Version != "2" || !snap.Plugins[0].Enabled {
		t.Fatalf("idle upgrade: %+v %v", snap, err)
	}
	if probe(first, "probe") == pid || probe(first, "probe.poll") == poll {
		t.Fatal("reused old RPC after upgrade")
	}
}

func TestTerminalSupervisor(t *testing.T) {
	dir := os.Getenv("APLA_TERMINAL_DIR")
	if dir == "" {
		t.Skip("requires a packaged terminal")
	}
	setTestHome(t, t.TempDir())
	s, first := startCore(t)
	if err := s.Install(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("terminal", true); err != nil {
		t.Fatal(err)
	}
	path := t.TempDir()
	ctx := link.WithWorkspace(t.Context(), path)
	if _, err := first.Update(ctx, link.Request{Op: "workspace.open", Path: path}); err != nil {
		t.Fatal(err)
	}
	_, other := startCore(t)
	data := filepath.Join(s.Root, "Data", "terminal")
	defer pluginworker.StopAll(context.Background(), data)
	start := func() string {
		t.Helper()
		var reply struct{ Session string }
		if err := first.Call(ctx, "terminal", "terminal.start", map[string]int{"cols": 80, "rows": 24}, &reply); err != nil || reply.Session == "" {
			t.Fatal(err)
		}
		return reply.Session
	}
	worker := func(c *link.Client) link.ProcessInfo {
		t.Helper()
		items, err := c.Processes(ctx, "terminal")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Kind == "terminal" && item.ExitedAt.IsZero() {
				return item
			}
		}
		t.Fatalf("missing shell process: %+v", items)
		return link.ProcessInfo{}
	}
	session := start()
	info := worker(first)
	if !info.CanStop || info.ChildPID <= 0 || info.ChildRSSBytes == 0 || info.Owner != "" || worker(other).CanStop {
		t.Fatal(info)
	}
	if err := other.StopProcess(ctx, "terminal", info.ID); err == nil {
		t.Fatal("another connection stopped the shell")
	}
	args := map[string]string{"session": session}
	var alive bool
	if err := other.Call(ctx, "terminal", "terminal.ping", args, &alive); err != nil || !alive {
		t.Fatal(err)
	}
	if now := worker(other); now.PID != info.PID || !now.CanStop || worker(first).CanStop {
		t.Fatal(now)
	}
	if err := first.StopProcess(ctx, "terminal", info.ID); err == nil {
		t.Fatal("stale owner stopped shell")
	}
	if err := other.StopProcess(ctx, "terminal", info.ID); err != nil {
		t.Fatal(err)
	}
	if err := other.Call(ctx, "terminal", "terminal.ping", args, &alive); err != nil || alive {
		t.Fatal("worker survived stop", err)
	}
	start()
	if _, err := first.Update(ctx, link.Request{Op: "workspace.close", Path: path}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Update(ctx, link.Request{Op: "workspace.open", Path: path}); err != nil {
		t.Fatal(err)
	}
	start()
	if _, err := first.Update(ctx, link.Request{Op: "enable", ID: "terminal"}); err != nil {
		t.Fatal(err)
	}
	items, err := first.Processes(ctx, "terminal")
	if err != nil {
		t.Fatal(err)
	}
	ended := 0
	for _, item := range items {
		if item.ExitedAt.IsZero() {
			t.Fatal(item)
		}
		if item.Kind == "terminal" {
			if item.ChildExit == "" {
				t.Fatal("missing shell exit", item)
			}
			ended++
		}
	}
	if ended != 3 {
		t.Fatal("missing exit history", items)
	}
}

package core_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
	"github.com/hashicorp/yamux"
)

func setTestHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func fixture(t *testing.T, root, id, protocol, name string) {
	t.Helper()
	dir := filepath.Join(root, "Plugins", id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(map[string]string{"id": id, "name": id, "version": "1", "protocol": protocol, "entry": name + ".exe"})
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), m, 0600); err != nil {
		t.Fatal(err)
	}
	testplugin.Write(t, filepath.Join(dir, name+".exe"))
}

func TestBrowseAndSidebarSnapshot(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	desktop := filepath.Join(home, "Desktop")
	dirs := []string{filepath.Join(desktop, "A"), filepath.Join(desktop, "项目 B")}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(desktop, "file")
	if err := os.WriteFile(file, []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture(t, s.Root, "demo", "jsonrpc", "marker")
	manifest := `{"id":"demo","name":"Test","entry":"marker.exe","settingsPage":true,"usage":"使用\n说明","usageEn":"How to use","sidebar":{"folders":true,"buttons":[{"id":"go","title":"Go"}]}}`
	if err := os.WriteFile(filepath.Join(s.Root, "Plugins", "demo", "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	// The GUI's home must never affect remote browsing.
	setTestHome(t, t.TempDir())
	server, gui := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	c, err := link.New(gui)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir, err := c.Browse(ctx, "")
	if err != nil || dir.Path != desktop || dir.Parent != home || !slices.Equal(dir.Folders, dirs) {
		t.Fatalf("desktop: %+v %v", dir, err)
	}
	dir, err = c.Browse(ctx, "~/Desktop/A")
	if err != nil || dir.Path != dirs[0] || dir.Parent != desktop || len(dir.Folders) != 0 {
		t.Fatalf("empty folder: %+v %v", dir, err)
	}
	for _, bad := range []string{file, "relative", file + "/missing"} {
		if _, err := c.Browse(ctx, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	snap, err := c.Update(ctx, link.Request{Op: "list"})
	if err != nil || snap.Workspace != desktop || len(snap.Sidebars) != 0 || len(snap.Plugins) != 1 {
		t.Fatalf("unexpected initial snapshot: %+v %v", snap, err)
	}
	checkMetadata := func(enabled bool) {
		t.Helper()
		if len(snap.Plugins) != 1 || snap.Plugins[0].Enabled != enabled || !snap.Plugins[0].SettingsPage || snap.Plugins[0].Usage != "使用\n说明" || snap.Plugins[0].UsageEn != "How to use" {
			t.Fatalf("missing metadata (enabled=%v): %+v", enabled, snap.Plugins)
		}
	}
	checkMetadata(false)
	for _, enabled := range []bool{true, false} {
		snap, err = c.Update(ctx, link.Request{Op: "enable", ID: "demo", Enabled: enabled})
		if err != nil {
			t.Fatal(err)
		}
		checkMetadata(enabled)
		if enabled {
			if len(snap.Sidebars) != 1 || snap.Sidebars[0].Plugin != "demo" || !snap.Sidebars[0].Folders || len(snap.Sidebars[0].Buttons) != 1 {
				t.Fatalf("missing contribution: %+v", snap.Sidebars)
			}
		} else if len(snap.Sidebars) != 0 {
			t.Fatal("disabled sidebar still present")
		}
	}
	fixture(t, s.Root, "helper", "jsonrpc", "helper")
	manifest = manifest[:len(manifest)-1] + `,"dependencies":["helper"]}`
	if err := os.WriteFile(filepath.Join(s.Root, "Plugins", "demo", "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := link.ActivationPlan(snap.Plugins, "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []link.Request{
		{Op: "enable", ID: "demo", Enabled: true},
		{Op: "enable.confirmed", ID: "demo", Enabled: true},
		{Op: "enable.confirmed", ID: "demo", Enabled: true, Activation: old},
	} {
		if _, err := c.Update(ctx, req); err == nil || s.Enabled("demo") || s.Enabled("helper") {
			t.Fatal("enabled an unconfirmed dependency")
		}
	}
	snap, err = c.Update(ctx, link.Request{Op: "list"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := link.ActivationPlan(snap.Plugins, "demo")
	if err != nil {
		t.Fatal(err)
	}
	snap, err = c.Update(ctx, link.Request{Op: "enable.confirmed", ID: "demo", Enabled: true, Activation: plan})
	if err != nil || !snap.PluginDependencies || len(snap.Plugins) != 2 || !slices.Equal(snap.Plugins[0].Dependencies, []string{"helper"}) || !snap.Plugins[0].Enabled || !snap.Plugins[1].Enabled {
		t.Fatalf("missing plugin dependencies: %+v %v", snap, err)
	}
	if _, err := c.Update(ctx, link.Request{Op: "enable", ID: "helper"}); err == nil {
		t.Fatal("disabled a required plugin")
	}
	if _, err := os.Stat(filepath.Join(s.Root, "Data", "demo", "ran")); !os.IsNotExist(err) {
		t.Fatal("listing or enabling ran plugin")
	}
}

func TestExternalLifecycle(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	t.Setenv("APLA_TEST_SECRET", "do not forward")
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "工作区 A")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	server, desktop := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	client, err := link.New(desktop)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	update := func(req link.Request) *link.Snapshot {
		t.Helper()
		snap, err := client.Update(ctx, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Op, err)
		}
		if snap.Warning != "" {
			t.Fatal(snap.Warning)
		}
		return snap
	}
	reject := func(req link.Request) {
		t.Helper()
		if _, err := client.Update(ctx, req); err == nil {
			t.Fatalf("unexpected success: %+v", req)
		}
	}
	if snap := update(link.Request{Op: "list"}); len(snap.Plugins) != 0 {
		t.Fatalf("unexpected plugins: %+v", snap)
	}
	reject(link.Request{Op: "install", ID: "system"})
	snap := update(link.Request{Op: "workspace.open", Path: project})
	if snap.Workspace != project || len(snap.Recent) != 1 || snap.Recent[0] != project {
		t.Fatalf("workspace: %+v", snap)
	}
	src := t.TempDir()
	prepare := func(version, protocol, name string) {
		t.Helper()
		manifest, _ := json.Marshal(map[string]string{"name": "Test", "id": "demo", "entry": name + ".exe", "version": version, "protocol": protocol})
		if err := os.WriteFile(filepath.Join(src, "plugin.json"), manifest, 0600); err != nil {
			t.Fatal(err)
		}
		testplugin.Write(t, filepath.Join(src, name+".exe"))
	}
	prepare("1.0.0", "jsonrpc", "test")
	snap, err = client.UpdateArchive(ctx, link.Request{Op: "install"}, testplugin.Archive(t, src))
	if err != nil || snap.Warning != "" {
		t.Fatalf("install: %+v %v", snap, err)
	}
	if len(snap.Plugins) != 1 || snap.Plugins[0].Version != "1.0.0" || snap.Plugins[0].Enabled {
		t.Fatalf("install: %+v", snap)
	}
	var got int
	if err := client.Call(ctx, "demo", "test", nil, &got); err == nil {
		t.Fatal("disabled plugin ran")
	}
	update(link.Request{Op: "enable", ID: "demo", Enabled: true})
	if err := client.Call(ctx, "demo", "test", nil, &got); err != nil || got != 42 {
		t.Fatalf("external plugin: %d %v", got, err)
	}
	marker := filepath.Join(s.Root, "Data", "demo", "received")
	if b, err := os.ReadFile(marker); err != nil || string(b) != project {
		t.Fatalf("workspace in RPC: %s %v", b, err)
	}
	prepare("2.0.0", "stream", "workspace")
	archive := testplugin.Archive(t, src)
	upgrade := link.Request{Op: "update", ID: "demo"}
	reject(link.Request{Op: "uninstall", ID: "demo"})
	snap, err = client.UpdateArchive(ctx, upgrade, archive)
	if err != nil || snap.Warning != "" {
		t.Fatalf("update: %+v %v", snap, err)
	}
	if len(snap.Plugins) != 1 || snap.Plugins[0].Version != "2.0.0" || !snap.Plugins[0].Enabled {
		t.Fatalf("update: %+v", snap)
	}
	ch, err := client.OpenStream(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, len(project))
	if _, err := io.ReadFull(ch, data); err != nil || string(data) != project {
		t.Fatalf("workspace in stream: %q %v", data, err)
	}
	if _, err := client.UpdateArchive(ctx, upgrade, archive); err == nil || err.Error() != store.ErrRunning.Error() {
		t.Fatalf("active stream did not block update: %v", err)
	}
	update(link.Request{Op: "enable", ID: "demo"})
	ch.SetReadDeadline(time.Now().Add(2 * time.Second))
	if n, err := ch.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("disabled stream did not finish: %d, %v", n, err)
	}
	if err := s.CheckUpdate("demo"); err != nil {
		t.Fatalf("disable returned before releasing installation: %v", err)
	}
	ch.Close()
	if _, err := client.OpenStream(ctx, "demo"); err == nil {
		t.Fatal("disabled stream started")
	}
	snap = update(link.Request{Op: "workspace.close"})
	if snap.Workspace != "" || len(snap.Recent) != 1 {
		t.Fatalf("close: %+v", snap)
	}
	snap = update(link.Request{Op: "workspace.forget", Path: project})
	if len(snap.Recent) != 0 {
		t.Fatalf("forget: %+v", snap)
	}
	snap = update(link.Request{Op: "uninstall", ID: "demo"})
	if len(snap.Plugins) != 0 {
		t.Fatalf("unexpected installed plugins: %+v", snap)
	}
	for _, path := range []string{marker, project, filepath.Join(src, "workspace.exe")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestHostCallbacks(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	fixture(t, s.Root, "demo", "jsonrpc", "info")
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	server, desktop := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	session, err := yamux.Client(desktop, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(hostCalls bool) net.Conn {
		t.Helper()
		ch, err := session.Open()
		if err != nil {
			t.Fatal(err)
		}
		ch.SetDeadline(time.Now().Add(3 * time.Second))
		if err := link.Write(ch, link.Request{Version: link.Version, Op: "call", ID: "demo", Method: "info", HostCalls: hostCalls}); err != nil {
			t.Fatal(err)
		}
		return ch
	}
	read := func(ch net.Conn) link.Reply {
		t.Helper()
		var reply link.Reply
		if err := link.Read(ch, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	legacy := call(false)
	if reply := read(legacy); reply.Callback != nil || reply.Error == "" {
		t.Fatalf("expected host call rejection without negotiation: %+v", reply)
	}
	legacy.Close()

	// Send FIN without answering a callback. The server must reap the child
	// and finish this stream before the normal RPC timeout, keeping yamux open.
	canceled := call(true)
	if reply := read(canceled); reply.Callback == nil {
		t.Fatalf("missing callback: %+v", reply)
	}
	canceled.Close()
	if _, err := io.ReadAll(canceled); err != nil {
		t.Fatal(err)
	}

	ch := call(true)
	defer ch.Close()
	for i, params := range []string{`{"id":"other"}`, `{}`} {
		reply := read(ch)
		cb := reply.Callback
		if cb == nil || cb.Version != link.Version || cb.Op != "host.call" || cb.ID != "demo" || cb.Method != "apla.workspace.current" || string(cb.Params) != params {
			t.Fatalf("callback %d: %+v, error %q", i, cb, reply.Error)
		}
		answer := link.Reply{Result: json.RawMessage(`{"path":"project"}`)}
		if i == 1 {
			answer = link.Reply{Error: "denied"}
		}
		if err := link.Write(ch, answer); err != nil {
			t.Fatal(err)
		}
	}
	final := read(ch)
	var got []struct {
		ID     int
		Result struct{ Path string }
		Error  struct{ Message string }
	}
	if err := json.Unmarshal(final.Result, &got); err != nil || len(got) != 2 || got[0].ID != 11 || got[0].Result.Path != "project" || got[1].ID != 12 || got[1].Error.Message != "denied" {
		t.Fatalf("callback results: %s, error %q", final.Result, final.Error)
	}
}

func TestConcurrentWorkspaces(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(home, "项目 A"), filepath.Join(home, "B")
	for _, dir := range []string{a, b} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	fixture(t, s.Root, "echo", "stream", "echo")
	fixture(t, s.Root, "info", "jsonrpc", "where")
	for _, id := range []string{"echo", "info"} {
		if err := s.SetEnabled(id, true); err != nil {
			t.Fatal(err)
		}
	}
	server, desktop := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	client, err := link.New(desktop)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		client.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctxA, ctxB := link.WithWorkspace(ctx, a), link.WithWorkspace(ctx, b)
	update := func(op, path string) *link.Snapshot {
		t.Helper()
		snap, err := client.Update(ctx, link.Request{Op: op, Path: path})
		if err != nil || snap.Warning != "" {
			t.Fatalf("%s: %+v %v", op, snap, err)
		}
		return snap
	}
	open := func(ctx context.Context) net.Conn {
		t.Helper()
		ch, err := client.OpenStream(ctx, "echo")
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	echo := func(ch net.Conn, want, msg string) {
		t.Helper()
		if _, err := io.WriteString(ch, msg+"\n"); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(ch).ReadString('\n')
		if err != nil || line != want+":"+msg+"\n" {
			t.Fatalf("stream %q: %q %v", want, line, err)
		}
	}
	if snap := update("list", ""); snap.OpenWorkspaces == nil || len(snap.OpenWorkspaces) != 0 {
		t.Fatalf("expected empty array: %+v", snap)
	}
	update("workspace.open", a)
	streamA := open(ctxA)
	defer streamA.Close()
	echo(streamA, a, "before")

	// Keep A's RPC in flight across a change of the core's current workspace.
	started, resume := make(chan struct{}), make(chan struct{})
	client.SetHostHandler(func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
		close(started)
		select {
		case <-resume:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		path, ok := link.WorkspaceFromContext(ctx)
		if !ok {
			t.Error("missing workspace on callback")
		}
		return json.Marshal(path)
	})
	type result struct {
		Env  string
		Host struct{ Result string }
	}
	var first result
	finished := make(chan error, 1)
	go func() { finished <- client.Call(ctxA, "info", "where", nil, &first) }()
	select {
	case <-started:
	case err := <-finished:
		t.Fatalf("A finished before callback: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	snap := update("workspace.open", b)
	if snap.Workspace != b || len(snap.OpenWorkspaces) != 2 || !slices.Contains(snap.OpenWorkspaces, a) || !slices.Contains(snap.OpenWorkspaces, b) {
		t.Fatalf("switch to B: %+v", snap)
	}
	streamB := open(ctxB)
	defer streamB.Close()
	echo(streamB, b, "B")
	update("workspace.forget", a)
	echo(streamA, a, "after")
	client.SetHostHandler(func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
		path, ok := link.WorkspaceFromContext(ctx)
		if !ok {
			path = "legacy"
		}
		return json.Marshal(path)
	})
	for _, tc := range []struct {
		ctx       context.Context
		env, host string
	}{{ctxB, b, b}, {ctxA, a, a}, {link.WithWorkspace(ctx, ""), "unset", ""}, {ctx, b, "legacy"}} {
		var got result
		if err := client.Call(tc.ctx, "info", "where", nil, &got); err != nil || got.Env != tc.env || got.Host.Result != tc.host {
			t.Fatalf("RPC %q: %+v %v", tc.env, got, err)
		}
	}
	close(resume)
	if err := <-finished; err != nil || first.Env != a || first.Host.Result != a {
		t.Fatalf("resumed A: %+v %v", first, err)
	}
	for _, tc := range []struct {
		ctx  context.Context
		want string
	}{{ctxA, a}, {link.WithWorkspace(ctx, ""), "unset"}, {ctx, b}} {
		ch := open(tc.ctx)
		echo(ch, tc.want, "new")
		ch.Close()
	}
	if snap := update("workspace.close", a); snap.Workspace != b || !slices.Equal(snap.OpenWorkspaces, []string{b}) {
		t.Fatalf("close A: %+v", snap)
	}
	streamA.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := streamA.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("A did not stop on workspace.close: %v", err)
	}
	for _, path := range []string{a, home, "relative", filepath.Join(home, "missing")} {
		bad := link.WithWorkspace(ctx, path)
		if err := client.Call(bad, "info", "where", nil, nil); err == nil {
			t.Fatalf("accepted RPC in %q", path)
		}
		if ch, err := client.OpenStream(bad, "echo"); err == nil {
			ch.Close()
			t.Fatalf("accepted stream in %q", path)
		}
	}
	echo(streamB, b, "still running")
}

func TestMultiplex(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	fixture(t, s.Root, "echo", "stream", "ready")
	fixture(t, s.Root, "test", "", "ok")
	fixture(t, s.Root, "other", "unknown", "fail")
	// The desktop has a different home and cannot resolve plugins on its own.
	setTestHome(t, t.TempDir())
	server, desktop := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(server, s) }()
	client, err := link.New(desktop)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	snap, err := client.Update(ctx, link.Request{Op: "list"})
	if err != nil || snap.Root != s.Root || len(snap.Plugins) != 2 || snap.Warning == "" {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	if _, err := client.OpenStream(ctx, "echo"); err == nil {
		t.Fatal("disabled plugin started")
	}
	for _, id := range []string{"echo", "test"} {
		if _, err = client.Update(ctx, link.Request{Op: "enable", ID: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.Call(ctx, "echo", "ok", nil, nil); err == nil {
		t.Fatal("stream accepted RPC")
	}
	if _, err := client.OpenStream(ctx, "test"); err == nil {
		t.Fatal("RPC accepted stream")
	}
	ch, err := client.OpenStream(ctx, "echo")
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	ready := make([]byte, 5)
	if _, err := io.ReadFull(ch, ready); err != nil || string(ready) != "ready" {
		t.Fatalf("lost first bytes: %q %v", ready, err)
	}
	payload := bytes.Repeat([]byte{0, 0xff, 10, 13, 0x80, 42}, 400000)
	sent := make(chan error, 1)
	go func() { _, err := ch.Write(payload); sent <- err }()
	var got int
	if err := client.Call(ctx, "test", "ok", nil, &got); err != nil || got != 42 {
		t.Fatalf("parallel call: %d %v", got, err)
	}
	data := make([]byte, len(payload))
	if _, err := io.ReadFull(ch, data); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("binary mismatch: %v", err)
	}
	sub, stop := context.WithCancel(ctx)
	second, err := client.OpenStream(sub, "echo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.ReadFull(second, ready); err != nil {
		t.Fatal(err)
	}
	interrupted := make(chan error, 1)
	go func() { _, err := second.Read(make([]byte, 1)); interrupted <- err }()
	stop()
	select {
	case err := <-interrupted:
		if err == nil {
			t.Fatal("canceled stream returned data")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled read did not return")
	}
	second.Close()
	if _, err := client.Update(ctx, link.Request{Op: "list"}); err != nil {
		t.Fatal(err)
	}
	client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("core did not exit with active stream")
	}
	if _, err := client.Update(ctx, link.Request{Op: "list"}); err == nil {
		t.Fatal("disconnected session accepted request")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "AplaResearch")); !os.IsNotExist(err) {
		t.Fatal("client home changed")
	}
}

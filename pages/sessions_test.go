package pages

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"github.com/hashicorp/yamux"
)

func nextDesktopReply(t *testing.T, d *Desktop) response {
	t.Helper()
	select {
	case r := <-d.done:
		return r
	case <-time.After(4 * time.Second):
		t.Fatal("missing desktop reply")
	}
	return response{}
}

func TestWorkspaceSessionFocus(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	c := desktopCore(t)
	d.setClient(c)
	d.Refresh()
	completeOperation(t, d)
	empty := d.active
	if empty == nil || d.sessionFor(c, "") != empty || len(d.openSessions()) != 0 {
		t.Fatal("unexpected empty session")
	}
	open := func(path string) *workspaceSession {
		t.Helper()
		d.manage(link.Request{Op: "workspace.open", Path: path})
		completeOperation(t, d)
		if d.workspace != path {
			t.Fatalf("open %q: %s", path, d.warning)
		}
		return d.active
	}
	a := open(t.TempDir())
	d.params.SetText("[1]")
	d.method, d.methods, d.output = "first", []string{"first"}, "result"
	d.outputList.Position.First = 3
	d.events.text = "sidebar A"
	editor, selection := &d.params, &d.outputSelection
	b := open(t.TempDir())
	if !slices.Equal(d.openSessions(), []*workspaceSession{a, b}) || d.method != "" || d.output != "" || d.params.Text() != "{}" || &d.params == editor || &d.outputSelection == selection || d.events.text != "" {
		t.Fatal("workspace controls were shared")
	}
	d.params.SetText("[2]")
	d.events.text = "sidebar B"
	d.focusSession(a)
	if d.active != a || d.params.Text() != "[1]" || &d.params != editor || &d.outputSelection != selection || d.method != "first" || d.output != "result" || d.outputList.Position.First != 3 || d.events.text != "sidebar A" {
		t.Fatal("focus discarded UI state")
	}
	// Make another choice before acknowledging the first write.
	d.focusSession(b)
	d.complete(nextDesktopReply(t, d))
	if !d.busy || d.active != b || d.workspace != b.path || d.params.Text() != "[2]" || d.events.text != "sidebar B" {
		t.Fatal("late focus response replaced the latest selection")
	}
	completeOperation(t, d)
	s, err := c.Update(t.Context(), link.Request{Op: "list"})
	if err != nil || s.Workspace != b.path || !slices.Equal(s.OpenWorkspaces, []string{a.path, b.path}) {
		t.Fatalf("wrong persisted selection: %+v, %v", s, err)
	}
	d.closeSession(a)
	completeOperation(t, d)
	if a.ctx.Err() == nil || d.sessionFor(c, a.path) != nil || d.active != b || b.ctx.Err() != nil || d.events.text != "sidebar B" {
		t.Fatal("background close affected a sibling")
	}
	reopened := open(a.path)
	if reopened == a || d.params.Text() != "{}" || d.output != "" {
		t.Fatal("reopen reused closed workspace state")
	}
	d.complete(response{owner: a, client: c, rpcMethod: "first", output: "late"})
	if d.output != "" || a.output != "result" {
		t.Fatal("late result applied to a closed or reopened session")
	}
	d.closeSession(reopened)
	completeOperation(t, d)
	d.closeSession(b)
	completeOperation(t, d)
	if d.active != empty || len(d.openSessions()) != 0 || d.disconnected {
		t.Fatal("last close lost the connection")
	}
}

func TestDesktopLiveEndpoints(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	path := t.TempDir()
	local, one, two := desktopCore(t), desktopCore(t), desktopCore(t)
	const first, second = sshPrefix + "one", sshPrefix + "two"
	attach := func(endpoint string, c *link.Client) *workspaceSession {
		d.attach(endpoint, c, &link.Snapshot{Root: endpoint, Workspace: path, OpenWorkspaces: []string{path}, Plugins: []link.Plugin{{ID: endpoint}}})
		return d.active
	}
	a, b, c := attach("本机", local), attach(first, one), attach(second, two)
	if !slices.Equal(d.liveEndpoints(), []string{"本机", first, second}) || !slices.Equal(d.openSessions(), []*workspaceSession{a, b, c}) || !d.activateEndpoint(first) || d.active != b || d.current().ID != first || d.sessionPlugins(a)[0].ID != "本机" {
		t.Fatal("same paths on distinct endpoints were merged")
	}
	// An unrelated snapshot must not import another window's selection.
	d.complete(response{client: one, op: "list", snapshot: &link.Snapshot{Root: first, Workspace: "other", OpenWorkspaces: []string{"other"}}})
	if d.active != b || d.workspace != path || d.sessionFor(one, "other") != nil {
		t.Fatal("list stole the active workspace")
	}
	replacement := desktopCore(t)
	d.setClient(replacement)
	if b.ctx.Err() == nil || d.endpointClient(first) != replacement || d.endpointClient(second) != two || d.endpointClient("本机") != local {
		t.Fatal("reconnect affected the wrong endpoint")
	}
	select {
	case <-one.Done():
	default:
		t.Fatal("replaced connection left running")
	}
	two.Close()
	d.checkConnections()
	if d.client != replacement || c.ctx.Err() == nil || d.activateEndpoint(second) || a.ctx.Err() != nil {
		t.Fatal("background disconnect interrupted a live endpoint")
	}
	d.Close()
	for _, conn := range []*link.Client{local, replacement} {
		select {
		case <-conn.Done():
		default:
			t.Fatal("window shutdown retained a client")
		}
	}
}

func acceptSessionRequest(t *testing.T, server *yamux.Session, op, path string) net.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	stream, err := server.AcceptStreamWithContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	stream.SetDeadline(time.Now().Add(4 * time.Second))
	var req link.Request
	if err := link.Read(stream, &req); err != nil {
		t.Fatal(err)
	}
	if req.Op != op || (op == "call" && (req.Workspace == nil || *req.Workspace != path)) || (op != "call" && req.Path != path) {
		t.Fatalf("bad session request: %+v", req)
	}
	return stream
}

func TestDesktopConcurrentConsole(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, server := sidebarClient(t)
	snap := &link.Snapshot{Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"}, Plugins: []link.Plugin{{ID: "demo"}}}
	d.attach("本机", client, snap)
	a, b := d.active, d.sessionFor(client, "/b")
	d.request("first")
	first := acceptSessionRequest(t, server, "call", a.path)
	if !d.rpcBusy() || d.busy || !d.sessionRunning(a) {
		t.Fatal("RPC occupied the management slot")
	}
	d.focusSession(b)
	focus := acceptSessionRequest(t, server, "workspace.open", b.path)
	d.request("")
	second := acceptSessionRequest(t, server, "call", b.path)
	progress := d.progress
	if err := link.Write(second, link.Reply{Result: json.RawMessage(`{"Methods":["second"]}`)}); err != nil {
		t.Fatal(err)
	}
	d.complete(nextDesktopReply(t, d))
	if !d.busy || d.progress != progress || d.rpcBusy() || d.method != "second" || !d.sessionRunning(a) {
		t.Fatal("independent completion cleared another operation")
	}
	snap.Workspace = b.path
	if err := link.Write(focus, link.Reply{Snapshot: snap}); err != nil {
		t.Fatal(err)
	}
	completeOperation(t, d)
	d.busy, d.connecting, d.progress = true, true, "connecting"
	if err := link.Write(first, link.Reply{Result: json.RawMessage(`"first result"`)}); err != nil {
		t.Fatal(err)
	}
	d.complete(nextDesktopReply(t, d))
	if !d.busy || !d.connecting || d.progress != "connecting" || d.active != b || a.output != `"first result"` || !strings.Contains(d.output, "second") || d.sessionRunning(a) {
		t.Fatal("background completion changed the foreground or handshake")
	}
}

func TestDesktopPageCallLifetime(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, server := sidebarClient(t)
	d.attach("本机", client, &link.Snapshot{Workspace: "/a", OpenWorkspaces: []string{"/a"}})
	a := d.active
	result := make(chan error, 1)
	call := func(ctx context.Context) { result <- d.Call(ctx, "demo", "read", nil, nil) }
	awaitCancellation := func() {
		t.Helper()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("call was not canceled")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go call(ctx)
	acceptSessionRequest(t, server, "call", a.path)
	cancel()
	awaitCancellation()
	if d.sessionRunning(a) {
		t.Fatal("canceled caller retained")
	}
	go call(t.Context())
	acceptSessionRequest(t, server, "call", a.path)
	d.attach(sshPrefix+"other", desktopCore(t), &link.Snapshot{Workspace: a.path, OpenWorkspaces: []string{a.path}})
	other := d.active
	if !d.sessionRunning(a) || d.sessionRunning(other) {
		t.Fatal("call moved with focus")
	}
	d.closeSession(a)
	closeReq := acceptSessionRequest(t, server, "workspace.close", a.path)
	if err := link.Write(closeReq, link.Reply{Snapshot: &link.Snapshot{OpenWorkspaces: []string{}}}); err != nil {
		t.Fatal(err)
	}
	completeOperation(t, d)
	awaitCancellation()
	if d.active != other || d.sessionFor(client, a.path) != nil || d.sessionFor(client, "") == nil || other.ctx.Err() != nil {
		t.Fatal("close crossed endpoints")
	}
}

func TestDesktopReconnectAdmission(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	c, other := desktopCore(t), desktopCore(t)
	snap := &link.Snapshot{Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"}}
	d.attach("本机", c, snap)
	old, sibling := d.active, d.sessionFor(c, "/b")
	d.attach(sshPrefix+"other", other, snap)
	sibling.rpcProgress = "working"
	if d.beginReconnect("本机", false) || !d.beginReconnect("本机", true) {
		t.Fatal("reconnect missed the running sibling or ignored confirmation")
	}
	if d.sessionChanging(d.active) || !d.sessionChanging(old) || !d.sessionChanging(sibling) {
		t.Fatal("replacement guard crossed endpoints")
	}
	d.focusSession(old)
	if err := d.Call(t.Context(), "test", "read", nil, nil); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("call admitted while replacing client: %v", err)
	}
	d.complete(response{connecting: true, endpoint: "本机", err: errors.New("failed")})
	if d.sessionChanging(old) || old.ctx.Err() != nil || !d.sessionRunning(sibling) {
		t.Fatal("failed reconnect left a guard or canceled tasks")
	}
}

func TestDesktopQueuedButtonIsolation(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	a, b := desktopCore(t), desktopCore(t)
	snap := &link.Snapshot{Workspace: "/a", OpenWorkspaces: []string{"/a"}}
	d.attach("本机", a, snap)
	d.attach(sshPrefix+"other", b, snap)
	queued := d.button("plugin.enable:demo")
	queued.Click()
	b.Close()
	d.checkConnections()
	next := d.button("plugin.enable:demo")
	if d.client != a || next == queued || next.Clicked(C{}) {
		t.Fatal("queued action crossed the disconnect boundary")
	}
}

func TestDesktopQueuedCandidateClosed(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	c := desktopCore(t)
	d.done <- response{connecting: true, client: c}
	d.Close()
	select {
	case <-c.Done():
	default:
		t.Fatal("window shutdown ignored a pending connection")
	}
}

func TestDesktopFocusDuringReplacement(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	first, second := t.TempDir(), t.TempDir()
	old, replacement := desktopCore(t), desktopCore(t)
	snap := &link.Snapshot{Workspace: first, OpenWorkspaces: []string{first, second}}
	d.attach("本机", old, snap)
	d.busy, d.connecting = true, true
	r := response{connecting: true, endpoint: "本机", client: replacement, snapshot: snap, focusVersion: d.focusVersion}
	d.focusSession(d.sessionFor(old, second))
	d.complete(r)
	if d.client != replacement || d.workspace != second {
		t.Fatal("reconnect ignored the latest workspace selection")
	}
	completeOperation(t, d)
	if d.workspace != second {
		t.Fatal("reconnect did not persist the latest selection")
	}
}

func TestDesktopLateHandshake(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	local, one, two := desktopCore(t), desktopCore(t), desktopCore(t)
	snap := &link.Snapshot{Workspace: "/a", OpenWorkspaces: []string{"/a"}}
	d.attach("本机", local, snap)
	d.attach(sshPrefix+"one", one, snap)
	d.busy, d.connecting = true, true
	candidate := response{connecting: true, client: two, snapshot: snap, endpoint: sshPrefix + "two", focusVersion: d.focusVersion}
	d.activateEndpoint("本机")
	current := d.active
	d.params.SetText("[42]")
	d.picker.client = local
	d.complete(candidate)
	if d.active != current || d.client != local || d.params.Text() != "[42]" || d.picker.client != local || d.busy || d.connecting {
		t.Fatal("late handshake replaced the user's selection")
	}
	if !d.activateEndpoint(candidate.endpoint) || d.client != two {
		t.Fatal("late connection discarded")
	}
}

func TestDesktopLegacyChangeAdmission(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	c, server := sidebarClient(t)
	d.attach("本机", c, &link.Snapshot{Workspace: "/old"})
	old := d.active
	for _, fail := range []bool{true, false} {
		d.manage(link.Request{Op: "workspace.open", Path: "/new"})
		change := acceptSessionRequest(t, server, "workspace.open", "/new")
		if !d.sessionChanging(old) || d.sessionChanging(nil) {
			t.Fatal("missing legacy transition")
		}
		d.request("info")
		if d.rpcBusy() {
			t.Fatal("console call started during an unbound directory switch")
		}
		if err := d.Call(t.Context(), "test", "read", nil, nil); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("unexpected call: %v", err)
		}
		if _, err := d.OpenStream(t.Context(), "test"); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("unexpected stream: %v", err)
		}
		reply := link.Reply{Snapshot: &link.Snapshot{Workspace: "/new"}}
		if fail {
			reply = link.Reply{Error: "failed"}
		}
		if err := link.Write(change, reply); err != nil {
			t.Fatal(err)
		}
		completeOperation(t, d)
		if d.sessionChanging(old) || (d.active == old) != fail {
			t.Fatal("legacy change retained a guard or discarded the previous workspace on failure")
		}
	}
}

func TestDesktopLegacyWorkspace(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	c := desktopCore(t)
	d.attach("本机", c, &link.Snapshot{Workspace: "/old"})
	old := d.active
	if !strings.Contains(d.warning, "升级") {
		t.Fatal("missing legacy warning")
	}
	old.rpcProgress = "working"
	d.manage(link.Request{Op: "workspace.open", Path: "/new"})
	if d.busy || old.ctx.Err() != nil {
		t.Fatal("legacy switch replaced a running task")
	}
	old.rpcProgress = ""
	d.complete(response{op: "workspace.open", client: c, owner: old, snapshot: &link.Snapshot{Workspace: "/new"}})
	if old.ctx.Err() == nil || d.workspace != "/new" || len(d.openSessions()) != 1 {
		t.Fatal("legacy core advertised multiple sessions")
	}
}

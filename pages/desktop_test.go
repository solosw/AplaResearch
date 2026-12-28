package pages

import (
	"errors"
	"image"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/state"
	"aplaresearch/internal/store"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func setTestHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func desktopCore(t *testing.T) *link.Client {
	t.Helper()
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- core.Serve(a, s) }()
	client, err := link.New(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return client
}

func installTestArchive(t *testing.T, d *Desktop, archive string) {
	t.Helper()
	w := d.active
	d.runManagement(w, "install", false, func() (*link.Snapshot, error) {
		return w.client.UpdateArchive(d.ctx, link.Request{Op: "install"}, archive)
	})
	completeOperation(t, d)
	if d.packageErr != "" || d.warning != "" {
		t.Fatalf("install: %s %s", d.packageErr, d.warning)
	}
}

func completeOperation(t *testing.T, d *Desktop) {
	t.Helper()
	if !d.busy || d.progress == "" {
		t.Fatal("operation missing progress")
	}
	select {
	case r := <-d.done:
		d.complete(r)
	case <-time.After(5 * time.Second):
		t.Fatal("no desktop response")
	}
	if d.busy || d.progress != "" {
		t.Fatal("operation did not complete")
	}
}

func TestDesktop(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.setClient(desktopCore(t))
	d.Refresh()
	completeOperation(t, d)
	if d.root == "" || d.warning != "" || len(d.plugins) != 0 {
		t.Fatalf("unexpected initial state %q %q %+v", d.root, d.warning, d.plugins)
	}
	ids := []string{"apla.layout", "apla.settings", "apla.workspace", "apla.plugins", "apla.connection", "apla.notification"}
	if len(d.pages) != len(ids) || d.tool != "apla.workspace" {
		t.Fatalf("initial tool %q, pages %d", d.tool, len(d.pages))
	}
	for i, id := range ids {
		if d.pages[i].ID != id || d.pages[i].Draw == nil || d.pages[i].Description == "" {
			t.Fatalf("missing system plugin %s", id)
		}
	}
	dir := t.TempDir()
	d.manage(link.Request{Op: "workspace.open", Path: dir})
	completeOperation(t, d)
	if d.workspace == "" || !slices.Contains(d.recent, d.workspace) {
		t.Fatalf("workspace not applied: %q %v %s", d.workspace, d.recent, d.warning)
	}
	var ops op.Ops
	for _, size := range []image.Point{image.Pt(920, 530), image.Pt(1160, 700)} {
		for _, id := range []string{"apla.workspace", "apla.plugins", "apla.connection", "apla.notification", "apla.settings", "apla.plugins"} {
			d.show(id)
			wantSection := id
			if id == "apla.settings" || id == "apla.workspace" {
				wantSection = ""
			}
			if d.settings != (id != "apla.workspace") || d.section != wantSection {
				t.Fatalf("route %s: settings=%v section=%q", id, d.settings, d.section)
			}
			if d.tool != "apla.workspace" || len(d.tabs) != 0 {
				t.Fatalf("management page entered workbench: %s %v", d.tool, d.tabs)
			}
			ops.Reset()
			d.Layout(C{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)})
		}
	}
	if err := d.Call(t.Context(), "system", "info", nil, nil); err == nil {
		t.Fatal("uninstalled plugin was callable")
	}
	before := d.unread()
	d.params.SetText("bad json")
	d.request("info")
	if d.busy || d.output == "" || d.unread() != before+1 {
		t.Fatal("invalid parameters not reported")
	}
	d.show(d.tool)
	if d.settings || d.section != "" {
		t.Fatal("return button did not restore the workbench")
	}
	d.savePrefs()
	restored := newDesktop(t.Context(), func() {})
	if restored.tool != d.tool || !slices.Equal(restored.tabs, d.tabs) {
		t.Fatal("layout not restored")
	}
}

func TestDesktopInvalidTabs(t *testing.T) {
	setTestHome(t, t.TempDir())
	bad := preferences{Tool: "apla.connection", Tabs: []string{"apla.plugins", "apla.layout", "apla.settings", "apla.connection", "apla.notification", "missing", "apla.workspace", "apla.workspace"}}
	if err := bad.write(); err != nil {
		t.Fatal(err)
	}
	d := newDesktop(t.Context(), func() {})
	d.show("apla.layout")
	d.show("missing")
	if len(d.tabs) != 0 || d.tool != "apla.workspace" {
		t.Fatalf("invalid tabs %v, tool %q", d.tabs, d.tool)
	}
}

func TestDesktopStartupWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		start, missing, failed, remote, retry bool
	}{
		{name: "recent"},
		{name: "desktop", start: true},
		{name: "missing", start: true, missing: true},
		{name: "open failed", start: true, failed: true},
		{name: "remote", start: true, remote: true},
		{name: "retry after initial failure", start: true, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, recent := t.TempDir(), t.TempDir()
			setTestHome(t, home)
			desktop := filepath.Join(home, "Desktop")
			if !tc.missing {
				if err := os.Mkdir(desktop, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := (preferences{StartOnDesktop: tc.start}).write(); err != nil {
				t.Fatal(err)
			}
			d := newDesktop(t.Context(), func() {})
			defer d.Close()
			if tc.retry {
				d.complete(response{connecting: true, err: errors.New("initial handshake failed")})
			}
			client := desktopCore(t)
			snap, err := client.Update(t.Context(), link.Request{Op: "workspace.open", Path: recent})
			if err != nil {
				t.Fatal(err)
			}
			if tc.failed {
				// The core can no longer update workspace records after its first snapshot.
				if err := state.Write(filepath.Join(snap.Root, "Config"), "workspaces", "invalid"); err != nil {
					t.Fatal(err)
				}
			}
			endpoint := "本机"
			if tc.remote {
				endpoint = sshPrefix + "test"
			}
			d.complete(response{connecting: true, client: client, endpoint: endpoint, snapshot: snap})
			want := recent
			if tc.start && !tc.missing && !tc.remote && !tc.retry {
				completeOperation(t, d)
				if !tc.failed {
					want = desktop
				}
			}
			if d.busy || d.workspace != want || len(d.recent) == 0 || d.recent[0] != want || (d.warning != "") != tc.failed {
				t.Fatalf("startup state: busy=%t workspace=%q recent=%v warning=%q", d.busy, d.workspace, d.recent, d.warning)
			}
			if tc.missing {
				if _, err := os.Stat(desktop); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("startup created a desktop: %v", err)
				}
			}
			d.complete(response{connecting: true, client: desktopCore(t), endpoint: "本机", snapshot: snap})
			if d.busy || d.workspace != recent {
				t.Fatal("manual connection applied startup preference")
			}
		})
	}
}

func TestDesktopSSHStartup(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := New(t.Context(), "user@lab.invalid", func() {})
	defer d.Close()
	if !d.settings || d.section != "apla.connection" || d.busy || !d.disconnected || d.client != nil {
		t.Fatal("SSH startup should wait for authentication on the connection page")
	}
	invalid := New(t.Context(), "user:private-value@lab.invalid", func() {})
	defer invalid.Close()
	if invalid.connectionError == "" || invalid.busy || !invalid.disconnected || strings.Contains(invalid.endpoint, "private-value") {
		t.Fatal("invalid SSH target was accepted or echoed")
	}
}

func TestDesktopPackageResults(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	old := desktopCore(t)
	d.setClient(old)
	d.show("apla.plugins")
	missing := filepath.Join(t.TempDir(), "missing.zip")
	d.runManagement(d.active, "install", false, func() (*link.Snapshot, error) {
		return old.UpdateArchive(d.ctx, link.Request{Op: "install"}, missing)
	})
	completeOperation(t, d)
	if d.packageOp != "install" || d.packageErr == "" || d.packageSerial != 1 {
		t.Fatal("missing package failure")
	}
	d.Refresh()
	completeOperation(t, d)
	if d.packageOp != "install" || d.packageErr == "" || d.packageSerial != 1 {
		t.Fatal("refresh lost the last package result")
	}
	d.complete(response{op: "update", client: old, snapshot: &link.Snapshot{Warning: "unrelated scan warning"}})
	if d.packageOp != "update" || d.packageErr != "" || d.packageSerial != 2 {
		t.Fatal("update did not clear the last package failure")
	}
	d.complete(response{op: "uninstall", client: old, err: errors.New("busy")})
	if d.packageOp != "uninstall" || d.packageErr != "busy" || d.packageSerial != 3 {
		t.Fatal("missing uninstall failure")
	}
	d.done <- response{op: "install", client: old, snapshot: &link.Snapshot{Plugins: []link.Plugin{{ID: "demo"}}}}
	d.Layout(C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))})
	if !d.settings || d.section != "apla.plugins" || d.selected != "demo" {
		t.Fatal("install completion left plugin management")
	}
	d.complete(response{connecting: true, client: desktopCore(t), endpoint: "本机", snapshot: &link.Snapshot{}})
	d.complete(response{op: "install", client: old, err: errors.New("late")})
	if d.packageOp != "" || d.packageErr != "" || d.packageSerial != 0 {
		t.Fatal("package results crossed core sessions")
	}
}

func TestDesktopConnectionFailureRoute(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	failure := response{connecting: true, err: errors.New("connection refused")}
	d.complete(failure)
	if d.connectionError != failure.err.Error() {
		t.Fatal("initial handshake error missing")
	}
	if !d.settings || d.section != "apla.connection" || d.tool != "apla.workspace" {
		t.Fatal("initial failure did not present connection settings")
	}
	d.show("apla.plugins")
	d.complete(failure)
	if !d.settings || d.section != "apla.plugins" {
		t.Fatal("late connection failure replaced active settings section")
	}
}

func TestDesktopSwitchCore(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	old, next := desktopCore(t), desktopCore(t)
	defer d.Close()
	d.setClient(old)
	d.apply(&link.Snapshot{Root: "old", Workspace: "old", OpenWorkspaces: []string{"old"}, Recent: []string{"old"}, Plugins: []link.Plugin{{ID: "test"}}})
	d.search.SetText("other")
	d.show("apla.connection")
	if d.search.Text() != "" {
		t.Fatal("search hid management section")
	}
	d.tree.expanded = map[string]bool{"old": true}
	d.events.client = old
	d.picker.client = old
	d.complete(response{connecting: true, err: errors.New("connection refused")})
	if d.connectionError != "connection refused" || d.warning != "" {
		t.Fatal("failed switch should report the connection error separately")
	}
	if d.client != old || d.root != "old" || d.workspace != "old" || d.selected != "test" {
		t.Fatal("failed switch discarded working state")
	}
	if d.events.client != old || d.picker.client != old || !d.tree.expanded["old"] {
		t.Fatal("failed switch discarded current sidebar or picker state")
	}
	d.complete(response{connecting: true, client: next, endpoint: "SSH · test", snapshot: &link.Snapshot{Root: "new"}})
	if d.connectionError != "" {
		t.Fatal("successful handshake left stale error")
	}
	if d.events.client == old || d.picker.client != nil || !d.tree.expanded["old"] {
		t.Fatal("new core inherited old sidebar or picker state")
	}
	select {
	case <-old.Done():
		t.Fatal("switch closed the previous endpoint")
	default:
	}
	d.complete(response{client: old, output: "late result"})
	if d.client != next || d.endpoint != "SSH · test" || d.root != "new" || d.workspace != "" || len(d.recent) != 0 || d.selected != "" || d.output != "" {
		t.Fatal("state crossed core boundary")
	}
	if !d.settings || d.section != "apla.connection" {
		t.Fatal("new core replaced active connection settings")
	}
	d.busy, d.managing = true, next
	d.progress = "正在扫描插件…"
	next.Close()
	d.Layout(C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))})
	if d.disconnected || d.client != old || d.busy || d.progress != "" || d.root != "old" || d.workspace != "old" || d.events.client != old {
		t.Fatal("disconnect failed to restore the remaining endpoint")
	}
	old.Close()
	d.checkConnections()
	if !d.disconnected || d.client != nil || d.root != "" {
		t.Fatal("last disconnect left stale state")
	}
	if _, err := d.OpenStream(t.Context(), "echo"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("disconnected stream: %v", err)
	}
	// A delayed reply cannot unlock a new handshake or restore the previous host.
	d.busy, d.connecting = true, true
	d.progress = "正在连接…"
	d.complete(response{client: next, err: net.ErrClosed})
	if !d.busy || !d.connecting || d.progress == "" || d.root != "" {
		t.Fatal("late error interrupted reconnect")
	}
}

func TestDesktopDisconnectedCandidate(t *testing.T) {
	for _, tc := range []struct {
		name, warning string
		remembered    bool
	}{
		{name: "new password"},
		{name: "write failed", warning: "password not saved"},
		{name: "existing account", remembered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := sshProfile{Target: "alice@lab", Auth: "password", Fingerprint: "saved", Remember: tc.remembered}
			d, passwords, _ := passwordDesktop(t, p)
			old, candidate := desktopCore(t), desktopCore(t)
			d.setClient(old)
			d.apply(&link.Snapshot{Root: "old root", Workspace: "old", OpenWorkspaces: []string{"old"}, Plugins: []link.Plugin{{ID: "demo"}}})
			d.openSSH(0)
			d.intent = workspaceIntent{endpoint: sshPrefix + p.address()}
			d.ssh.mode, d.ssh.remember.Value = "dial", true
			d.busy, d.connecting, d.progress = true, true, "正在连接…"
			snap, err := candidate.Update(t.Context(), link.Request{Op: "list"})
			if err != nil {
				t.Fatal(err)
			}
			// Model a disconnect after the initial list but before the keychain prompt returns.
			d.passwords.saving = p
			d.passwords.saving.Remember = true
			candidate.Close()
			if tc.warning == "" {
				passwords.items[p.passwordAccount()] = fixturePassword
			}
			d.complete(response{connecting: true, endpoint: d.intent.endpoint, client: candidate, snapshot: snap, passwordWarning: tc.warning})
			if d.client != old || d.disconnected || d.endpoint != "本机" || d.workspace != "old" || d.root != "old root" || d.selected != "demo" {
				t.Fatal("closed candidate replaced the active core or its workspace")
			}
			if _, err := old.Update(t.Context(), link.Request{Op: "list"}); err != nil {
				t.Fatalf("old core no longer usable: %v", err)
			}
			if d.busy || d.connecting || d.progress != "" || d.warning != "" || d.intent.endpoint != "" || d.connectionError != errCandidateDisconnected.Error() {
				t.Fatal("candidate loss did not follow the connection failure route")
			}
			if n := d.notices.history; len(n) != 1 || !n[0].failed || n[0].message != d.connectionError {
				t.Fatal("expected one connection error instead of a successful switch")
			}
			if d.passwords.saving != (sshProfile{}) || d.prefs.Servers[0].Remember != tc.remembered {
				t.Fatal("failed switch retained a pending password or changed the saved preference")
			}
			if !tc.remembered && tc.warning == "" {
				finishPasswordDeletion(t, d, p)
			} else if len(d.passwords.deleting) != 0 {
				t.Fatal("scheduled deletion of a referenced or unwritten password")
			}
			if _, saved := passwords.items[p.passwordAccount()]; saved != tc.remembered {
				t.Fatal("unexpected password retention after disconnect")
			}
		})
	}
}

func TestDesktopPasswordWarning(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	const warning = "无法保存密码"
	d.complete(response{connecting: true, client: desktopCore(t), endpoint: sshPrefix + "test", snapshot: &link.Snapshot{Workspace: "project"}, passwordWarning: warning})
	if d.connectionError != "" || d.disconnected || d.workspace != "project" {
		t.Fatal("password storage warning prevented a successful connection")
	}
	if n := d.notices.history; len(n) != 1 || n[0].message != warning || !n[0].failed {
		t.Fatal("missing password storage warning")
	}
}

func TestDisconnectDuringHandshake(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	old, next := desktopCore(t), desktopCore(t)
	d.setClient(old)
	d.busy, d.connecting = true, true
	d.progress = "正在连接…"
	old.Close()
	d.Layout(C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))})
	if d.client != nil || !d.disconnected || !d.busy || !d.connecting || d.progress == "" {
		t.Fatal("old connection loss cleared ongoing handshake")
	}
	d.complete(response{connecting: true, client: next, endpoint: "SSH · new", snapshot: &link.Snapshot{Root: "new"}})
	if d.busy || d.connecting || d.disconnected || d.client != next || d.root != "new" {
		t.Fatal("handshake did not replace failed connection")
	}
}

func TestPluginDraftIsolation(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	p := link.Plugin{ID: "test", Version: "1", Enabled: true}
	snap := link.Snapshot{Root: "host", Workspace: "project", Recent: []string{"other"}, Plugins: []link.Plugin{p}}
	d.apply(&snap)
	const draft = `{"private":"argument"}`
	d.params.SetText(draft)
	snap.Recent = nil
	d.apply(&snap)
	if d.params.Text() != draft {
		t.Fatal("unrelated history change cleared draft")
	}
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(300, 100))}
		d.field(&d.params, "{}")(g)
		router.Frame(&ops)
	}
	frame()
	router.Source().Execute(key.FocusCmd{Tag: &d.params})
	frame()
	undo := func() { router.Queue(key.Event{Name: "Z", State: key.Press, Modifiers: key.ModShortcut}); frame() }
	d.params.Insert(" ")
	undo()
	if d.params.Text() != draft {
		t.Fatal("undo fixture is not active")
	}
	p.Version = "2"
	snap.Plugins = []link.Plugin{p}
	d.apply(&snap)
	if d.params.Text() != "{}" {
		t.Fatal("plugin change retained draft")
	}
	frame()
	undo()
	if d.params.Text() == draft {
		t.Fatal("undo recovered arguments from previous plugin")
	}
	d.params.SetText(draft)
	snap.Workspace = "different"
	d.apply(&snap)
	if d.params.Text() != "{}" {
		t.Fatal("workspace change retained draft")
	}
	d.params.SetText(draft)
	d.complete(response{connecting: true, client: desktopCore(t), snapshot: &snap, endpoint: "SSH · other"})
	if d.params.Text() != "{}" {
		t.Fatal("core switch retained draft for same plugin")
	}
}

package pages

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"github.com/hashicorp/yamux"
)

func sidebarClient(t *testing.T) (*link.Client, *yamux.Session) {
	t.Helper()
	server, ui := net.Pipe()
	session, err := yamux.Server(server, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	client, err := link.New(ui)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, session
}

func TestSidebarBackgroundSessions(t *testing.T) {
	setTestHome(t, t.TempDir())
	client, server := sidebarClient(t)
	go func() {
		for {
			stream, err := server.Accept()
			if err != nil {
				return
			}
			var req link.Request
			var params struct{ Folder string }
			var reply link.Reply
			switch {
			case link.Read(stream, &req) != nil || json.Unmarshal(req.Params, &params) != nil || req.Workspace == nil || *req.Workspace != params.Folder:
				reply.Error = "missing or mismatched workspace"
			case req.Method == "sidebar.items":
				reply.Result, _ = json.Marshal(map[string][]link.SidebarButton{"items": {{ID: "one", Title: params.Folder}, {ID: "two", Title: "第二项"}}})
			case req.Method == "sidebar.activate":
				callback := &link.Request{Version: link.Version, Op: "host.call", ID: req.ID, Method: "apla.workspace.current", Params: json.RawMessage("{}")}
				link.Write(stream, link.Reply{Callback: callback})
				var result struct{ Path string }
				if link.Read(stream, &reply) != nil || json.Unmarshal(reply.Result, &result) != nil {
					reply.Error = "missing callback result"
				} else {
					reply.Result, _ = json.Marshal(map[string]string{"text": result.Path})
				}
			default:
				reply.Error = "unexpected method"
			}
			link.Write(stream, reply)
			stream.Close()
		}
	}()
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	await := func(done func() bool) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for !done() {
			select {
			case <-wake:
				d.ProcessHostCalls()
				d.processSidebar()
			case <-deadline:
				t.Fatal("background sidebar did not finish")
			}
		}
	}
	path, second := t.TempDir(), t.TempDir()
	snap := &link.Snapshot{Workspace: path, OpenWorkspaces: []string{path, second},
		Plugins:  []link.Plugin{{ID: "sessions", Enabled: true, Protocol: "jsonrpc"}, {ID: "extra", Enabled: true, Protocol: "jsonrpc"}},
		Sidebars: []link.Sidebar{{Plugin: "sessions", Folders: true}, {Plugin: "extra", Buttons: []link.SidebarButton{{ID: "add", Title: "Add"}}}},
	}
	d.attach(sshPrefix+"host", client, snap)
	a, c := d.active, d.sessionFor(client, second)
	if c == nil || c == a {
		t.Fatal("missing second workspace")
	}
	d.sessionItems(a)
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: path})
	b := d.active
	d.sessionItems(c)
	await(func() bool { return len(a.events.folders[path]) == 1 && len(c.events.folders[second]) == 1 })
	items := d.sessionItems(a)
	if len(items) != 2 || items[0].Title != path || len(d.sessionItems(c)) != 2 || d.sessionItems(c)[0].Title != second || len(d.sessionItems(b)) != 0 {
		t.Fatal("folder results crossed sessions")
	}
	d.activateSessionItem(c, items[0])
	d.activateSessionItem(a, a.events.buttons[0])
	if d.active != b || d.sidebarRunning(a) || d.sidebarRunning(c) {
		t.Fatal("a mismatched or empty folder stole focus")
	}
	d.activateSessionItem(a, items[0])
	if d.active != a || !d.sidebarRunning(a) {
		t.Fatal("background item did not focus and activate its workspace")
	}
	queue, activation := d.events.replies, d.events.activation
	d.returnToWorkspace()
	if title, text := d.sidebarResult(); title != "" || text != "" || !d.sidebarRunning(a) || d.sessionItems(a)[0].Active {
		t.Fatal("returning to the folder should hide the panel and preserve the request")
	}
	d.focusSession(b)
	d.activateSessionItem(a, items[1])
	if d.active != a || d.events.activation != activation || activation.Err() != nil || d.events.active.ID != "one" {
		t.Fatal("selecting another child replaced the pending request")
	}
	if n := d.notices.history; len(n) == 0 || !strings.Contains(n[len(n)-1].message, "正在运行") || !strings.Contains(n[len(n)-1].message, items[1].Title) {
		t.Fatal("missing busy notice for the rejected child")
	}
	d.refreshSidebar()
	d.activateSessionItem(a, items[0])
	d.returnToWorkspace()
	d.focusSession(b)
	d.syncSessionSidebar(a, snap)
	snap.Plugins[1].Enabled = false
	d.syncSessionSidebar(a, snap)
	if !d.sidebarRunning(a) || activation != a.events.activation || queue != a.events.replies || len(a.events.buttons) != 0 {
		t.Fatal("focus change or unrelated plugin disabled a live activation")
	}
	await(func() bool { return !d.sidebarRunning(a) })
	if d.active != b || d.events.text != "" || a.events.text != path || len(queue) != 0 {
		t.Fatalf("background callback or queue routed incorrectly: %q, %q", d.events.text, a.events.text)
	}
	d.focusSession(a)
	if title, text := d.sidebarResult(); title != "" || text != "" {
		t.Fatal("background completion reopened the hidden panel")
	}
	d.activateSessionItem(a, items[0])
	if title, text := d.sidebarResult(); title != path || text != path || !d.folderItems(path)[0].Active || d.events.activation != activation {
		t.Fatal("lost selection or result on return")
	}
	// A late reply for a disabled and re-enabled source must not recreate a row.
	stale := d.events.sources["sessions"].ctx
	snap.Plugins[0].Enabled = false
	d.syncSidebar(snap)
	if d.events.active.Plugin != "" || d.events.text != "" || len(d.folderItems(path)) != 0 {
		t.Fatal("disabled plugin retained its sidebar state")
	}
	snap.Plugins[0].Enabled = true
	d.syncSidebar(snap)
	queue <- sidebarReply{source: stale, plugin: "sessions", folder: path, items: []sidebarListItem{{ID: "old", Title: "old"}}}
	d.processSidebar()
	if len(d.events.folders[path]) != 0 {
		t.Fatal("a disabled provider's late reply returned after enabling it again")
	}
	d.sessionItems(a)
	await(func() bool { return len(d.events.folders[path]) == 1 })
	d.activateSessionItem(a, d.sessionItems(a)[0])
	d.focusSession(b)
	pending := a.events.activation
	d.removeSession(a)
	if pending.Err() == nil || a.events.client != nil || a.events.replies != nil {
		t.Fatal("closing a background session left its sidebar running")
	}
}

func TestSidebarLegacyChange(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, server := sidebarClient(t)
	d.attach("本机", client, &link.Snapshot{Workspace: "/old",
		Plugins:  []link.Plugin{{ID: "sessions", Enabled: true, Protocol: "jsonrpc"}},
		Sidebars: []link.Sidebar{{Plugin: "sessions", Folders: true, Buttons: []link.SidebarButton{{ID: "new", Title: "新建"}}}},
	})
	w := d.active
	button := d.sidebarButtons()[0]
	d.manage(link.Request{Op: "workspace.open", Path: "/new"})
	change := acceptSessionRequest(t, server, "workspace.open", "/new")
	d.sessionItems(w)
	d.activateSidebar(button)
	if len(d.events.folders) != 0 || d.events.activation != nil || d.sidebarRunning(w) {
		t.Fatal("sidebar dispatched requests during a legacy workspace switch")
	}
	if n := d.notices.history; len(n) == 0 || !strings.Contains(n[len(n)-1].message, "切换工作区") {
		t.Fatal("missing workspace switch notice")
	}
	if err := link.Write(change, link.Reply{Error: "failed"}); err != nil {
		t.Fatal(err)
	}
	completeOperation(t, d)
	d.sessionItems(w)
	acceptSessionRequest(t, server, "call", w.path)
	d.manage(link.Request{Op: "workspace.open", Path: "/new"})
	if !d.sessionRunning(w) || d.busy || d.sessionChanging(w) {
		t.Fatal("legacy workspace switch overtook a pending folder request")
	}
	d.activateSidebar(button)
	if d.events.activation == nil || !d.sidebarRunning(w) {
		t.Fatal("sidebar remained blocked after a failed legacy workspace switch")
	}
}

// Exercise the same RPC requests as an external plugin without starting a desktop.
func TestSidebarPresentation(t *testing.T) {
	const actions = `[{"id":"review","title":"核对","confirm":"确定？","confirmEn":"Sure?"}]`
	for _, data := range []sidebarListItem{
		{TitleEn: "bad\nlabel"}, {UpdatedAt: -1}, {Icon: "bad icon"}, {Menu: "custom"},
		{Placement: "unknown"}, {Placement: "workspaceMenu", Actions: json.RawMessage(actions)},
		{DoubleClick: "review"}, {DoubleClick: "missing", Actions: json.RawMessage(actions)},
	} {
		data.ID, data.Title = "test", "Test"
		item, err := data.item("demo", "/project")
		if err == nil || item.Title != data.Title || item.menu != nil || item.doubleClick != nil || item.workspaceMenu {
			t.Fatalf("invalid presentation exposed actions: %+v", item)
		}
	}
}

func TestSidebarEvents(t *testing.T) {
	setTestHome(t, t.TempDir())
	client, session := sidebarClient(t)
	var queries atomic.Int32
	go func() {
		for {
			s, err := session.Accept()
			if err != nil {
				return
			}
			var req link.Request
			if err := link.Read(s, &req); err != nil {
				s.Close()
				continue
			}
			var params map[string]string
			json.Unmarshal(req.Params, &params)
			out := link.Reply{}
			switch {
			case req.Op != "call":
				out.Error = "unexpected operation"
			case req.ID == "broken":
				out.Error = "plugin failed"
			case req.Method == "sidebar.items":
				queries.Add(1)
				out.Result = json.RawMessage(`{"items":[{"id":"one","title":"第一条"},{"id":"one","title":"重复"},{"id":"","title":"无 ID"}]}`)
			case req.Method == "sidebar.activate":
				out.Result, _ = json.Marshal(map[string]string{"title": params["kind"] + "/" + params["id"], "text": params["folder"]})
			default:
				out.Error = "unexpected method"
			}
			link.Write(s, out)
			s.Close()
		}
	}()
	wake := make(chan struct{}, 1)
	d := &Desktop{ctx: t.Context(), client: client, workspace: "/a/project", invalidate: func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}}
	defer d.clearSidebar()
	await := func(check func() bool) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			d.processSidebar()
			if check() {
				return
			}
			select {
			case <-wake:
			case <-deadline:
				t.Fatal("missing sidebar response")
			}
		}
	}
	snap := &link.Snapshot{
		Plugins: []link.Plugin{{ID: "sessions", Enabled: true, Protocol: "jsonrpc"}, {ID: "broken", Enabled: true, Protocol: "jsonrpc"}, {ID: "off", Protocol: "jsonrpc"}},
		Sidebars: []link.Sidebar{
			{Plugin: "off", Buttons: []link.SidebarButton{{ID: "off", Title: "隐藏"}}, Folders: true},
			{Plugin: "broken", Folders: true},
			{Plugin: "sessions", Buttons: []link.SidebarButton{{ID: "new", Title: "新建", TitleEn: "Create", Icon: "add"}}, Folders: true},
		},
	}
	d.syncSidebar(snap)
	if buttons := d.sidebarButtons(); len(buttons) != 1 || buttons[0].Plugin != "sessions" || buttons[0].TitleEn != "Create" || buttons[0].Icon != "add" || queries.Load() != 0 {
		t.Fatalf("unexpected buttons or eager loading: %+v", buttons)
	}
	const folder = "/b/project"
	for range 10 {
		if items := d.folderItems(folder); len(items) != 1 || !items[0].Disabled {
			t.Fatalf("missing loading row: %+v", items)
		}
	}
	await(func() bool { return len(d.events.folders[folder]) == 2 })
	items := d.folderItems(folder)
	if len(items) != 1 || items[0].Folder != folder || items[0].ID != "one" || d.unread() != 1 || queries.Load() != 1 {
		t.Fatalf("unexpected folder items %+v", items)
	}
	pending := make(chan folderResult, 1)
	pickerCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.picker = pickerState{client: client, workspace: d.workspace, pending: pending, cancel: cancel}
	d.prefs.HideCenter = true
	d.activateSidebar(items[0])
	if d.prefs.HideCenter {
		t.Fatal("plugin activation left the center pane hidden")
	}
	if pickerCtx.Err() == nil || d.picker.client != nil {
		t.Fatal("plugin activation left directory picker open")
	}
	pending <- folderResult{dir: link.Directory{Path: "/old"}}
	d.processPicker()
	if d.picker.dir.Path != "" {
		t.Fatal("late directory result restored the picker")
	}
	await(func() bool { title, text := d.sidebarResult(); return title == "item/one" && text == folder })
	if !d.folderItems(folder)[0].Active {
		t.Fatal("clicked item not marked active")
	}
	stale := d.events.activation
	d.activateSidebar(d.sidebarButtons()[0])
	await(func() bool { title, text := d.sidebarResult(); return title == "button/new" && text == d.workspace })
	d.events.replies <- sidebarReply{activation: stale, title: "stale"}
	d.processSidebar()
	if title, _ := d.sidebarResult(); title != "button/new" || !d.sidebarButtons()[0].Active || d.folderItems(folder)[0].Active {
		t.Fatal("old action replaced current selection")
	}
	old := d.events.replies
	d.refreshSidebar()
	old <- sidebarReply{folder: folder, plugin: "sessions"}
	d.processSidebar()
	if len(d.events.folders) != 0 {
		t.Fatal("old generation leaked into new cache")
	}
	d.folderItems(folder)
	await(func() bool { return len(d.events.folders[folder]) == 2 })
	if queries.Load() != 2 {
		t.Fatal("refresh did not reload folder")
	}
	snap.Plugins[0].Enabled = false
	d.syncSidebar(snap)
	if len(d.sidebarButtons()) != 0 {
		t.Fatal("disabled button remained")
	}
	d.clearSidebar()
	if len(d.folderItems(folder)) != 0 {
		t.Fatal("folder items remained after disconnect")
	}
}

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Switch cores before processing any of the outer plugin request’s callbacks.
func TestHostPluginCalls(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0")
	home := t.TempDir()
	setTestHome(t, home)
	client := desktopCore(t)
	dir := filepath.Join(home, "AplaResearch", "Plugins", "demo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const manifest = `{"id":"demo","name":"Demo","version":"1","description":"private description","entry":"inspect.exe"}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	testplugin.Write(t, filepath.Join(dir, "inspect.exe"))
	if _, err := client.Update(t.Context(), link.Request{Op: "enable", ID: "demo", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	snap, err := client.Update(t.Context(), link.Request{Op: "workspace.open", Path: project})
	if err != nil {
		t.Fatal(err)
	}
	snap.Recent = []string{"/private/history"}
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.complete(response{connecting: true, client: client, endpoint: sshPrefix + "private@host", snapshot: snap})
	d.prefs = preferences{Mute: true, HideRight: true, LeftWidth: 210, RightWidth: 314, PairRatio: 0.45,
		Servers: []sshProfile{{Target: "private@host", KeyPath: "/private/key", Fingerprint: "private fingerprint"}}}
	d.clearSSHSecrets()
	d.ssh.secret.SetText("private password")
	origin := d.active
	d.request("inspect")
	if !d.rpcBusy() {
		t.Fatal("plugin request did not start")
	}
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: t.TempDir(), Plugins: []link.Plugin{{ID: "local-only"}}})
	other := d.active
	deadline := time.After(8 * time.Second)
	for origin.rpcProgress != "" {
		select {
		case <-wake:
			d.Layout(C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))})
		case <-deadline:
			t.Fatal("host callback stalled the outer plugin call")
		}
	}
	if other == origin || d.active != other || d.output != "" {
		t.Fatal("background callback changed the focused workspace or its output")
	}
	d.focusSession(origin)
	var replies []struct {
		ID     string
		Result map[string]any
	}
	if err := json.Unmarshal([]byte(d.output), &replies); err != nil || len(replies) != 6 {
		t.Fatalf("unexpected callback output: %s", d.output)
	}
	methods := map[string]string{
		"apla.workspace": "current", "apla.layout": "get", "apla.settings": "get",
		"apla.plugins": "list", "apla.connection": "status", "apla.notification": "show",
	}
	var plugins []any
	for _, p := range d.pages {
		public := []any{p.ID + "." + methods[p.ID]}
		switch p.ID {
		case "apla.connection":
			public = append(public, "apla.connection.sshInfo")
		case "apla.plugins":
			public = append(public, "apla.plugins.registerTab")
		case "apla.workspace":
			public = append(public, "apla.workspace.registerAction", "apla.workspace.registerItem", "apla.workspace.unregister", "apla.workspace.clear", "apla.workspace.refreshItems")
		case "apla.layout":
			public = append(public, "apla.layout.registerSidebarButton", "apla.layout.registerToolbarButton", "apla.layout.registerTab", "apla.layout.registerPage", "apla.layout.updatePage", "apla.layout.registerRightPanel", "apla.layout.registerBottomPanel", "apla.layout.registerStatusItem", "apla.layout.unregister")
		case "apla.settings":
			public = append(public, "apla.settings.registerSection", "apla.settings.getValue")
		}
		plugins = append(plugins, map[string]any{"id": p.ID, "name": p.Title, "version": "", "enabled": true, "methods": public})
	}
	plugins = append(plugins, map[string]any{"id": "apla.storage", "name": "插件存储", "version": "", "enabled": true, "methods": []any{"apla.storage.get", "apla.storage.set", "apla.storage.delete", "apla.storage.keys"}})
	plugins = append(plugins, map[string]any{"id": "demo", "name": "Demo", "version": "1", "enabled": true})
	// Exact keys prevent exposing server details, recent folders, descriptions or executable paths.
	want := map[string]map[string]any{
		"workspace.current": {"path": project},
		"layout.get":        {"leftVisible": true, "centerVisible": true, "rightVisible": false, "leftWidth": 210.0, "rightWidth": 314.0, "pairRatio": 0.45},
		"settings.get":      {"mute": true, "startOnDesktop": false},
		"plugins.list":      {"plugins": plugins},
		"connection.status": {"connected": true, "remote": true},
		"notification.show": {"ok": true},
	}
	for _, r := range replies {
		if expected, ok := want[r.ID]; !ok || !reflect.DeepEqual(r.Result, expected) {
			t.Fatalf("unexpected %s result: %+v", r.ID, r.Result)
		}
		delete(want, r.ID)
	}
	if n := d.notices.history; len(n) != 2 || !strings.Contains(n[0].message, "demo") || !strings.Contains(n[0].message, "hello") || n[0].failed {
		t.Fatal("missing plugin attribution or unexpected notification")
	}
}

func TestManifestTabAndRegistration(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	client := desktopCore(t)
	for _, id := range []string{"caller", "tool"} {
		dir := filepath.Join(home, "AplaResearch", "Plugins", id)
		testplugin.Write(t, filepath.Join(dir, "tabs.exe"))
		manifest := `{"id":"` + id + `","name":"Demo","version":"1.0.0","entry":"tabs.exe","sidebar":{"buttons":[{"id":"` + id + `","title":"` + id + `","region":"tab"},{"id":"more","title":"More"}]}}`
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Update(t.Context(), link.Request{Op: "enable", ID: id, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := client.Update(t.Context(), link.Request{Op: "workspace.open", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.attach("本机", client, snap)
	w := d.active
	key := uiKey(w, "tool", "tool")
	fixed := func() {
		t.Helper()
		tools, shells := d.centerTabs(d.openTabs())
		if len(tools) != 2 || len(shells) != 0 || findUI(tools, key) == nil {
			t.Fatalf("missing or duplicate tabs: %v %v", tools, shells)
		}
	}
	if buttons := d.sidebarButtons(); len(buttons) != 2 || buttons[0].ID != "more" || buttons[1].ID != "more" || len(w.ui) != 0 {
		t.Fatal("manifest tabs should be lazy and separate from sidebar buttons", buttons)
	}
	frame := func() {
		d.Layout(C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1040, 620))})
	}
	await := func(done func() bool) {
		t.Helper()
		deadline := time.After(8 * time.Second)
		for !done() {
			select {
			case <-wake:
				frame()
			case <-deadline:
				t.Fatalf("stalled: %s, %s", w.output, d.events.text)
			}
		}
	}
	frame()
	if d.buttons["layout:ui:"+key] == nil || d.buttons["layout:ui-close:"+key] != nil {
		t.Fatal("expected fixed tab")
	}
	d.buttons["layout:ui:"+key].Click()
	frame()
	await(func() bool { return !d.events.activating() })
	opened := d.uiEntry(key)
	if opened == nil || opened.page == nil || d.tool != key || len(d.openTabs()) != 1 {
		t.Fatalf("activation failed: %s %s", d.tool, d.events.text)
	}
	fixed()
	d.activateUI(findUI(d.events.tabs, key))
	if d.events.activating() || d.uiEntry(key) != opened {
		t.Fatal("restarted on second click")
	}
	d.unregisterUI(w, "tool", "tool")
	fixed()
	if err := d.registerUI(w, "tool", UIBottom, UIItem{ID: "tool", Title: "Tool", Text: "wrong region"}, nil); err == nil {
		t.Fatal("fixed tab ID was reused in another region")
	}
	w.selected = "caller"
	invoke := func(action string) string {
		t.Helper()
		w.params.SetText(`{"plugin":"tool","id":"tool","params":{"action":"` + action + `","value":9007199254740993}}`)
		d.request("requestTab")
		await(func() bool { return !d.rpcBusy() })
		return w.output
	}
	var reply struct {
		Result struct {
			Workspace string
			Request   struct {
				Caller string
				Params struct{ Value int64 }
			}
			Page struct{ Result struct{ OK bool } }
		}
	}
	if output := invoke("open"); json.Unmarshal([]byte(output), &reply) != nil || reply.Result.Workspace != w.path || reply.Result.Request.Caller != "caller" || reply.Result.Request.Params.Value != 9007199254740993 || !reply.Result.Page.Result.OK || d.tool != key {
		t.Fatal(output)
	}
	fixed()
	if output := invoke("fail"); !strings.Contains(output, "target refused") {
		t.Fatal(output)
	}
	if output := invoke("again"); !strings.Contains(output, "递归") {
		t.Fatal(output)
	}
	snap, err = client.Update(t.Context(), link.Request{Op: "enable", ID: "tool", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	d.apply(snap)
	if tools, _ := d.centerTabs(d.openTabs()); len(tools) != 1 || d.uiEntry(key) != nil || tools[0].owner != "caller" {
		t.Fatal("disabled tab still active")
	}
}

func TestTabRegistrationScope(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	path := t.TempDir()
	snap := link.Snapshot{Workspace: path, OpenWorkspaces: []string{path}, Plugins: []link.Plugin{
		{ID: "caller", Protocol: "jsonrpc", Enabled: true, Version: "1"},
		{ID: "target", Protocol: "jsonrpc", Enabled: true, Version: "1"},
		{ID: "other", Protocol: "jsonrpc", Enabled: true},
		{ID: "writer", Name: "Writer", Protocol: "jsonrpc", Enabled: true, Editor: true, Version: "1"},
	}, Sidebars: []link.Sidebar{
		{Plugin: "target", Buttons: []link.SidebarButton{{ID: "target", Title: "Target", Region: "tab"}}},
		{Plugin: "other", Buttons: []link.SidebarButton{{ID: "other", Title: "Other"}, {ID: "nonmatching", Title: "Not public", Region: "tab"}}},
	}}
	d.attach("本机", client, &snap)
	w := d.active
	call := hostCall{ctx: w.bind(t.Context()), client: client, pluginID: "caller", method: "apla.plugins.registerTab", tab: &tabRequest{Plugin: "target", ID: "target", Params: json.RawMessage("{}")}}
	if _, err := d.dispatchHost(call); err != nil {
		t.Fatal(err)
	}
	deny := func(c hostCall) {
		t.Helper()
		if _, err := d.dispatchHost(c); err == nil {
			t.Fatalf("authorized %+v", c)
		}
	}
	editor := call
	editor.tab = &tabRequest{Plugin: "writer", ID: "writer", Params: json.RawMessage("{}")}
	if _, err := d.dispatchHost(editor); err != nil {
		t.Fatal(err)
	}
	bad := editor
	bad.pluginID = "writer"
	deny(bad)
	bad = editor
	bad.ctx = context.WithValue(editor.ctx, tabCallerKey{}, "target")
	deny(bad)
	bad = call
	bad.pluginID = "target"
	deny(bad)
	bad = call
	bad.tab = &tabRequest{Plugin: "other", ID: "other"}
	deny(bad)
	if err := d.registerUI(w, "other", UITab, UIItem{ID: "other", Title: "Other"}, &pageRegistration{ID: "other", Title: "Other", Kind: "editor", Region: UITab}); err != nil {
		t.Fatal(err)
	}
	deny(bad)
	bad = call
	bad.ctx = link.WithWorkspace(call.ctx, "other")
	deny(bad)
	bad = call
	bad.ctx = t.Context()
	deny(bad)
	bad = call
	bad.client = desktopCore(t)
	deny(bad)
	for _, params := range []string{
		`{"plugin":"target","id":"target","params":{},"caller":"fake"}`,
		`{"plugin":"target","id":"target","params":{},"method":"exec"}`,
		`{"plugin":"other","id":"nonmatching","params":{}}`,
		`{"plugin":"target","id":"target","params":null}`,
	} {
		ctx, cancel := context.WithTimeout(call.ctx, time.Second)
		_, err := d.callHost(ctx, client, "caller", call.method, json.RawMessage(params))
		cancel()
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("bad request reached event queue", params)
		}
	}
	for i := range 2 {
		snap.Plugins = append([]link.Plugin(nil), snap.Plugins...)
		snap.Plugins[i].Version = "2"
		d.apply(&snap)
		deny(call)
		call.ctx = w.bind(t.Context())
	}
	d.removeSession(w)
	d.addSession(d.connectionFor(client), path)
	deny(call)
}

func TestHostSessionIdentity(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	path := t.TempDir()
	client := desktopCore(t)
	plugins := []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}}
	d.attach(sshPrefix+"host", client, &link.Snapshot{Workspace: path, Plugins: plugins})
	origin := d.active
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: path, Plugins: []link.Plugin{plugins[0]}})
	call := hostCall{ctx: origin.bind(t.Context()), client: client, pluginID: "demo", method: "apla.connection.status"}
	if result, err := d.dispatchHost(call); err != nil || string(result) != `{"connected":true,"remote":true}` {
		t.Fatalf("wrong origin for same-path workspaces: %s, %v", result, err)
	}
	foreign := call
	foreign.client = d.client
	if _, err := d.dispatchHost(foreign); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("accepted foreign client: %v", err)
	}
	foreign = call
	foreign.ctx = link.WithWorkspace(call.ctx, "")
	if _, err := d.dispatchHost(foreign); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("accepted foreign path: %v", err)
	}
	plugins[0].Enabled = false
	if _, err := d.dispatchHost(call); err == nil {
		t.Fatal("foreground plugin enabled a disabled background caller")
	}
	plugins[0].Enabled = true
	d.removeSession(origin)
	d.addSession(d.connectionFor(client), path)
	if _, err := d.dispatchHost(call); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("accepted stale callback after reopening workspace: %v", err)
	}
}

func TestHostRestrictions(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.setClient(desktopCore(t))
	d.plugins = []link.Plugin{{ID: "demo", Protocol: "jsonrpc", Enabled: true}, {ID: "stream", Protocol: "stream", Enabled: true}, {ID: "off", Protocol: "jsonrpc"}}
	call := hostCall{ctx: t.Context(), client: d.client, pluginID: "demo", method: "apla.notification.show", message: "blocked"}
	for _, id := range []string{"unknown", "stream", "off"} {
		call.pluginID = id
		if _, err := d.dispatchHost(call); err == nil || len(publicMethods(id)) != 0 {
			t.Fatalf("accepted caller %s", id)
		}
	}
	call.pluginID = "demo"
	for _, method := range []string{"apla.workspace.open", "apla.plugins.install", "apla.settings.set", "apla.connection.connect", "exec"} {
		call.method = method
		if _, err := d.dispatchHost(call); err == nil {
			t.Fatalf("accepted %s", method)
		}
	}
	call.method, call.client = "apla.workspace.current", desktopCore(t)
	if _, err := d.dispatchHost(call); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("foreign client: %v", err)
	}
	for _, params := range []string{`{"path":"/tmp"}`, `[1]`, `false`, `null`, `{}{}`} {
		if _, err := hostParams("apla.workspace.current", json.RawMessage(params)); err == nil {
			t.Fatalf("accepted nonempty or malformed parameters %q", params)
		}
	}
	for _, params := range []string{"", " { } ", "[ ]"} {
		if _, err := hostParams("apla.workspace.current", json.RawMessage(params)); err != nil {
			t.Fatalf("empty parameters %q: %v", params, err)
		}
	}
	limit := strings.Repeat("长", 500)
	if text, err := hostParams("apla.notification.show", json.RawMessage(`{"message":"`+limit+`"}`)); err != nil || text != limit {
		t.Fatalf("valid notification at character limit: %v", err)
	}
	for _, params := range []string{
		`{}`, `[]`, `{"message":" "}`, `{"message":42}`, `{"Message":"a"}`, `{"message":"a","source":"fake"}`,
		`{"message":"a","message":"b"}`, `{"message":"a"}{}`, `{"message":"` + limit + `长"}`,
	} {
		if _, err := hostParams("apla.notification.show", json.RawMessage(params)); err == nil {
			t.Fatalf("accepted notification parameters %q", params)
		}
	}
	if len(d.notices.history) != 0 {
		t.Fatal("unauthorized notification")
	}
}

func TestHostCancellation(t *testing.T) {
	setTestHome(t, t.TempDir())
	for _, action := range []string{"cancel", "shutdown", "disconnect", "switch", "disable"} {
		t.Run(action, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			wake := make(chan struct{}, 1)
			d := newDesktop(ctx, func() {
				select {
				case wake <- struct{}{}:
				default:
				}
			})
			defer d.Close()
			client := desktopCore(t)
			d.setClient(client)
			d.plugins = []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}}
			request, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := d.callHost(request, client, "demo", "apla.notification.show", json.RawMessage(`{"message":"late"}`))
				done <- err
			}()
			select {
			case <-wake:
			case <-time.After(3 * time.Second):
				t.Fatal("callback did not invalidate the window")
			}
			want := context.Canceled
			switch action {
			case "cancel":
				cancel()
			case "shutdown":
				stop()
			case "disconnect":
				client.Close()
				want = net.ErrClosed
			case "switch":
				d.setClient(desktopCore(t))
				want = net.ErrClosed
			case "disable":
				d.plugins[0].Enabled = false
				d.ProcessHostCalls()
				want = nil
			}
			select {
			case err := <-done:
				if err == nil || want != nil && !errors.Is(err, want) {
					t.Fatalf("got %v, want %v", err, want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("callback still waiting for a frame")
			}
			d.ProcessHostCalls()
			if len(d.notices.history) != 0 {
				t.Fatal("late notification published")
			}
		})
	}
}

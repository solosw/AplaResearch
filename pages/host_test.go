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

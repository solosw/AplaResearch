package pages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/ssh"
)

// Open the same directory locally and over SSH via the center terminal selector.
// No browser runs timers during the idle interval.
func TestTerminalAcrossSSH(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	dir := os.Getenv("APLA_TERMINAL_DIR")
	if dir == "" {
		t.Skip("set APLA_TERMINAL_DIR to run with a packaged terminal")
	}
	path := t.TempDir()
	install := func() *store.Store {
		t.Helper()
		s, err := store.Open()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
		if err := s.SetEnabled("terminal", true); err != nil {
			t.Fatal(err)
		}
		if err := s.Workspace("workspace.open", path); err != nil {
			t.Fatal(err)
		}
		return s
	}
	connectionHome(t)
	remote := install()
	channels := make(chan ssh.Channel, 2)
	profile := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, _ string) {
		defer ch.Close()
		channels <- ch
		_ = core.Serve(ch, remote)
	})
	d, click := passwordDesktop(t, profile)
	install()
	local := desktopCore(t)
	snap, err := local.Update(t.Context(), link.Request{Op: "list"})
	if err != nil {
		t.Fatal(err)
	}
	d.attach("本机", local, snap)
	defer d.Close()
	type terminal struct {
		page    *pluginPage
		session string
	}
	post := func(p *pluginPage, route, method string, params any) json.RawMessage {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"method": "terminal." + method, "params": params, "close": "terminal.close"})
		req, err := http.NewRequestWithContext(t.Context(), "POST", p.server.URL()+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+req.URL.Host)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var reply struct {
			Result json.RawMessage
			Error  string
		}
		if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil || reply.Error != "" || reply.Result == nil {
			t.Fatal(method, err, reply.Error)
		}
		return reply.Result
	}
	start := func() terminal {
		t.Helper()
		tools, shells := d.centerTabs(d.openTabs())
		group := d.active.groups["terminal"]
		if group == nil || len(d.sidebarButtons()) != 0 || len(tools) != 1 || tools[0] != group.tab {
			t.Fatal("expected a single center selector and no sidebar button", tools)
		}
		before := len(shells)
		if before == 0 {
			d.activateUI(tools[0])
		} else {
			d.newGroupPage(group)
		}
		deadline := time.Now().Add(10 * time.Second)
		for group.opening != nil && time.Now().Before(deadline) {
			d.ProcessHostCalls()
			d.processSidebar()
			time.Sleep(time.Millisecond)
		}
		e := d.uiEntry(d.tool)
		tools, shells = d.centerTabs(d.openTabs())
		if group.opening != nil || len(tools) != 1 || len(shells) != before+1 || d.groupFor(e) != group || !d.pageVisible(e) || d.bottomPanel != "" {
			t.Fatalf("expected a new center tab: %v %s %s", d.tabs, d.tool, d.events.text)
		}
		p := e.page
		p.start(d)
		if p.err != nil {
			t.Fatal(p.err)
		}
		var result struct{ Session string }
		if err := json.Unmarshal(post(p, "call", "start", map[string]int{"cols": 80, "rows": 24}), &result); err != nil || result.Session == "" {
			t.Fatal("missing session", err)
		}
		post(p, "lease", "ping", map[string]string{"session": result.Session})
		return terminal{p, result.Session}
	}
	a := start()
	sibling := start()
	if string(post(a.page, "call", "badge", map[string]int{"increment": 3})) != "true" {
		t.Fatal("page did not accept a badge")
	}
	a.page.badge.Lock()
	unread := a.page.badge.unread
	a.page.badge.Unlock()
	if unread != 3 || a.page.badge == sibling.page.badge {
		t.Fatal("badges must be scoped to individual pages")
	}
	selected := d.tool
	if a.page == sibling.page || a.session == sibling.session || len(d.openTabs()) != 2 {
		t.Fatal("terminal clicks shared a page or shell")
	}
	other := t.TempDir()
	d.manage(link.Request{Op: "workspace.open", Path: other})
	completeOperation(t, d)
	if d.workspace != other || len(d.openTabs()) != 0 {
		t.Fatal("terminal tabs leaked into another local folder")
	}
	third := start()
	if third.page.session.path != other || len(d.openTabs()) != 1 {
		t.Fatal("terminal did not belong to the new workspace")
	}
	d.focusSession(a.page.session)
	if d.busy {
		completeOperation(t, d)
	}
	if d.tool != selected || len(d.openTabs()) != 2 || string(post(third.page, "call", "ping", map[string]string{"session": third.session})) != "true" {
		t.Fatal("switching local folders lost the selected tab or another folder's shell")
	}
	d.closeSession(third.page.session)
	completeOperation(t, d)
	if third.page.server != nil || d.tool != selected || len(d.openTabs()) != 2 {
		t.Fatal("closing a folder did not clean up just its own terminal")
	}
	connect := func() {
		t.Helper()
		d.show("apla.connection")
		click("0.connect")
		if d.ssh.mode == "auth" {
			d.ssh.secret.Insert(fixturePassword)
			click("confirm")
		}
		completeOperation(t, d)
		if d.client == local || d.connectionError != "" || d.workspace != path {
			t.Fatal("SSH connection failed", d.connectionError)
		}
	}
	connect()
	if len(d.openTabs()) != 0 {
		t.Fatal("local tabs leaked into SSH workspace")
	}
	b := start()
	entry := d.uiEntry(d.tool)
	d.closeUI(entry)
	if !entry.background || len(d.openTabs()) != 0 {
		t.Fatal("closing a live terminal did not move it to the background")
	}
	d.focusSession(a.page.session)
	if len(d.openTabs()) != 2 || d.tool != selected || d.uiEntry(selected).page != sibling.page {
		t.Fatal("local terminal selection was not restored")
	}
	if os.Getenv("APLA_TERMINAL_BACKGROUND") == "1" {
		time.Sleep(130 * time.Second)
	}
	for _, term := range []terminal{b, a} {
		post(term.page, "call", "resize", map[string]any{"session": term.session, "cols": 91, "rows": 30})
	}
	old, bridge := b.page.session, b.page.server
	if runtime.GOOS != "windows" {
		// Only the shell can produce the contiguous marker. If the desktop
		// replays this command after reconnect, the counter will be two.
		post(b.page, "call", "input", map[string]any{"session": b.session, "data": []byte("n=$((n+1)); echo before-\"$n\"\r")})
	}
	(<-channels).Close() // Drop the SSH channel from the server side.
	select {
	case <-old.client.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("SSH channel still connected")
	}
	d.checkConnections()
	if old.ctx.Err() == nil || b.page.server != bridge || !bridge.KeepingAlive() || d.client != local || b.page.binding.Load() != nil {
		t.Fatal("lost bridge or still bound to the disconnected core")
	}
	connect()
	if d.active == old || b.page.session != d.active || d.uiEntry(entry.key) != entry || !entry.background || !entry.closed || b.page.server != bridge {
		t.Fatal("SSH reconnect replaced the original background page")
	}
	if runtime.GOOS != "windows" {
		// Submit before any manual ping. Recovery must prepare the worker.
		post(b.page, "call", "input", map[string]any{"session": b.session, "data": []byte("echo after-\"$n\"\r")})
		var output bytes.Buffer
		deadline := time.Now().Add(6 * time.Second)
		for !strings.Contains(output.String(), "after-1") {
			var r struct{ Data []byte }
			if err := json.Unmarshal(post(b.page, "call", "poll", map[string]any{"session": b.session, "after": output.Len()}), &r); err != nil || time.Now().After(deadline) {
				t.Fatal("lost remote shell state or replayed input", err)
			}
			output.Write(r.Data)
		}
		if strings.Count(output.String(), "before-1") != 1 {
			t.Fatal("lost or duplicated output during SSH reconnect")
		}
	}
	if string(post(b.page, "call", "ping", map[string]string{"session": b.session})) != "true" {
		t.Fatal("original remote shell lost")
	}
	d.openUI(entry)
	if d.tool != entry.key || len(d.openTabs()) != 1 || entry.background || !d.pageVisible(entry) || entry.page.server != bridge {
		t.Fatal("did not reopen the original SSH terminal tab")
	}
	d.closeSession(b.page.session)
	completeOperation(t, d)
	if b.page.server != nil || string(post(a.page, "call", "ping", map[string]string{"session": a.session})) != "true" {
		t.Fatal("remote close interrupted local shell")
	}
}

func TestSSHPageRecovery(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	for _, scenario := range []string{"resume", "fingerprint", "root", "workspace", "disabled", "version", "old core", "expired", "window closed", "no lease"} {
		t.Run(scenario, func(t *testing.T) {
			connectionHome(t)
			d := newDesktop(t.Context(), func() {})
			defer d.Close()
			const endpoint = sshPrefix + "alice@lab"
			fingerprint := "verified"
			snapshot := link.Snapshot{PageLeases: true, Root: "/root", Workspace: "/a", OpenWorkspaces: []string{"/a"},
				Plugins: []link.Plugin{{ID: "acp", Version: "1", Enabled: true, Protocol: "jsonrpc"}}}
			// Record every request on both sides of a reconnect. A recovered page
			// may only re-pin and ping until a user requests another operation.
			calls := make(chan link.Request, 8)
			connect := func() {
				client, server := sidebarClient(t)
				go func() {
					for {
						stream, err := server.Accept()
						if err != nil {
							return
						}
						var r link.Request
						if link.Read(stream, &r) != nil {
							return
						}
						calls <- r
						if link.Write(stream, link.Reply{Result: json.RawMessage("true")}) != nil {
							return
						}
						if r.Op != "pin" {
							stream.Close()
						}
					}
				}()
				d.adopt(response{connecting: true, endpoint: endpoint, fingerprint: fingerprint, client: client, snapshot: &snapshot})
			}
			expect := func(op, method string) {
				t.Helper()
				select {
				case r := <-calls:
					if r.Op != op || r.Method != method || r.ID != "acp" || r.Workspace == nil || *r.Workspace != "/a" ||
						op == "pin" && r.Path != "1" || op == "call" && string(r.Params) != `{"instance":"original"}` {
						t.Fatalf("unexpected operation %+v", r)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("missing request", op, method)
				}
			}
			connect()
			reg := &pageRegistration{ID: "chat", Title: "Chat", Region: UITab, Background: true, Source: "export default {}", Entry: "page.js", Methods: []string{"chat.ping", "chat.reset", "chat.send"}, Open: true}
			if _, err := d.handleUI(d.active, "acp", registerPage, &uiRequest{UIItem: UIItem{ID: reg.ID, Title: reg.Title}, page: reg}); err != nil {
				t.Fatal(err)
			}
			entry := d.uiEntry(uiKey(d.active, "acp", reg.ID))
			p := entry.page
			p.start(d)
			if p.err != nil {
				t.Fatal(p.err)
			}
			if scenario != "no lease" {
				req, err := http.NewRequestWithContext(t.Context(), "POST", p.server.URL()+"lease", strings.NewReader(`{"method":"chat.ping","params":{"instance":"original"},"close":"chat.reset"}`))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Origin", "http://"+req.URL.Host)
				req.Header.Set("Content-Type", "application/json")
				r, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				r.Body.Close()
				if r.StatusCode != http.StatusOK {
					t.Fatal(r.Status)
				}
				expect("pin", "")
			}
			d.client.Close()
			d.checkConnections()
			switch scenario {
			case "fingerprint":
				fingerprint = "changed"
			case "root":
				snapshot.Root = "/other"
			case "workspace":
				snapshot.OpenWorkspaces = []string{"/b"}
				snapshot.Workspace = "/b"
			case "disabled":
				snapshot.Plugins[0].Enabled = false
			case "version":
				snapshot.Plugins[0].Version = "2"
			case "old core":
				snapshot.PageLeases = false
			case "expired":
				d.offline[endpoint].until = time.Now().Add(-time.Second)
				d.checkConnections()
			case "window closed":
				d.Close()
			}
			if scenario != "window closed" {
				connect()
			}
			if scenario == "resume" {
				expect("pin", "")
				expect("call", "chat.ping")
				if d.uiEntry(entry.key) != entry || d.tool != entry.key || p.session != d.active {
					t.Fatal("original ACP tab not selected")
				}
				d.disconnect(d.client)
				expect("call", "chat.reset")
				select {
				case <-d.client.Done():
				case <-time.After(3 * time.Second):
					t.Fatal("disconnect timed out")
				}
				d.checkConnections()
			}
			if p.server != nil || len(d.offline) != 0 || len(calls) != 0 {
				t.Fatal("stale page retained or unexpected RPC")
			}
		})
	}
}

func TestSSHPluginSync(t *testing.T) {
	// A theme exercises the real archive receiver on any desktop OS.
	connectionHome(t)
	remote, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	install := func(s *store.Store, id, version string, enabled bool, deps ...string) {
		t.Helper()
		dir := t.TempDir()
		manifest := map[string]any{"id": id, "name": "Demo", "version": version, "protocol": "theme", "colors": map[string]string{"accent": "#17599c"}}
		if len(deps) != 0 {
			manifest["dependencies"] = deps
		}
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
		if err := s.SetEnabled(id, enabled); err != nil {
			t.Fatal(err)
		}
	}
	install(remote, "only.remote", "1", true)
	install(remote, "newer", "1.10", true)
	install(remote, "same", "v2.0.0", false)
	install(remote, "upgrade", "1.9", false)
	install(remote, "busy", "1", true)
	_, release, err := remote.Acquire("busy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if release != nil {
			release()
		}
	})
	var uploads atomic.Int32
	var supportsDependencies atomic.Bool
	p := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, _ string) {
		defer ch.Close()
		session, err := yamux.Server(ch, nil)
		if err != nil {
			return
		}
		defer session.Close()
		for {
			rpc, err := session.Accept()
			if err != nil {
				return
			}
			var req link.Request
			if link.Read(rpc, &req) != nil {
				return
			}
			switch req.Op {
			case "list":
			case link.ArchiveOp:
				if req.Method != "sync" || req.ValidateArchive() != nil || req.ArchiveSize > 4096 {
					return
				}
				uploads.Add(1)
				if link.Write(rpc, link.Reply{ArchiveReady: true}) != nil {
					return
				}
				data := make([]byte, req.ArchiveSize)
				if _, err := io.ReadFull(rpc, data); err != nil {
					return
				}
				if err := remote.PutArchive(t.Context(), req, bytes.NewReader(data), nil); err != nil {
					link.Write(rpc, link.Reply{Error: err.Error()})
					rpc.Close()
					continue
				}
			default:
				return
			}
			ps, err := remote.Plugins()
			if err != nil {
				return
			}
			snap := &link.Snapshot{Platform: "linux-amd64", Root: remote.Root, OpenWorkspaces: []string{}, PluginDependencies: supportsDependencies.Load()}
			for _, p := range ps {
				snap.Plugins = append(snap.Plugins, link.Plugin{ID: p.ID, Name: p.Name, Version: p.Version, Protocol: p.Protocol, Enabled: p.Enabled, Dependencies: p.Dependencies})
			}
			if link.Write(rpc, link.Reply{Snapshot: snap}) != nil {
				return
			}
			rpc.Close()
		}
	})
	d, click := passwordDesktop(t, p)
	local, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	install(local, "newer", "1.9", false)
	install(local, "same", "2", true)
	install(local, "upgrade", "1.10", true)
	install(local, "busy", "2", false)
	install(local, "fresh", "1", true)
	install(local, "off", "1", false)
	connect := func() {
		t.Helper()
		click("0.connect")
		if d.ssh.mode == "auth" {
			d.ssh.secret.Insert(fixturePassword)
			click("confirm")
		}
		completeOperation(t, d)
		if d.client == nil || d.connectionError != "" || d.disconnected {
			t.Fatalf("connection: %s", d.connectionError)
		}
	}
	connect()
	if uploads.Load() != 0 || len(d.plugins) != 5 {
		t.Fatal("sync must be opt-in")
	}
	click("0.edit")
	d.ssh.syncPlugins.Value = true
	click("confirm")
	saved := newDesktop(t.Context(), func() {})
	t.Cleanup(saved.Close)
	if len(saved.prefs.Servers) != 1 || !saved.prefs.Servers[0].SyncPlugins {
		t.Fatal("sync preference not persisted")
	}
	connect()
	if uploads.Load() != 4 || !strings.Contains(d.warning, "busy") || len(d.plugins) != 7 {
		t.Fatalf("uploads=%d, plugins=%+v, warning=%s", uploads.Load(), d.plugins, d.warning)
	}
	checkPasswordPrivacy(t, d)
	want := map[string]string{"only.remote": "1 true", "newer": "1.10 true", "same": "v2.0.0 false", "upgrade": "1.10 false", "busy": "1 true", "fresh": "1 true", "off": "1 false"}
	for _, plugin := range d.plugins {
		if fmt.Sprint(plugin.Version, " ", plugin.Enabled) != want[plugin.ID] {
			t.Fatalf("unexpected remote state %+v", plugin)
		}
	}
	release()
	release = nil
	connect()
	if uploads.Load() != 5 || d.warning != "" || !remote.Enabled("busy") {
		t.Fatalf("retry: %d %s", uploads.Load(), d.warning)
	}
	connect()
	if uploads.Load() != 5 || len(d.plugins) != 7 || d.warning != "" {
		t.Fatal("unchanged packages uploaded again")
	}

	// An older core may accept every ZIP while ignoring dependency metadata.
	install(local, "z.base", "1", true)
	install(local, "middle", "1", true, "z.base")
	install(local, "a.root", "1", true, "middle")
	install(local, "b.shared", "1", true, "z.base")
	connect()
	if uploads.Load() != 6 || !remote.Enabled("z.base") || !strings.Contains(d.warning, "升级远端内核") {
		t.Fatalf("legacy core: %d %s", uploads.Load(), d.warning)
	}

	// A failed upgrade must block all dependents even when an older copy exists.
	supportsDependencies.Store(true)
	_, unlock, err := remote.Acquire("z.base")
	if err != nil {
		t.Fatal(err)
	}
	release = unlock
	install(local, "z.base", "2", true)
	install(local, "solo", "1", true)
	connect()
	if uploads.Load() != 8 || !remote.Enabled("solo") || !strings.Contains(d.warning, "a.root") || !strings.Contains(d.warning, "b.shared") {
		t.Fatalf("failed dependency: %d %s", uploads.Load(), d.warning)
	}
	release()
	release = nil
	connect()
	if uploads.Load() != 12 || !remote.Enabled("a.root") || !remote.Enabled("b.shared") || d.warning != "" {
		t.Fatalf("dependency retry: %d %s", uploads.Load(), d.warning)
	}

	// Keep the remote preference. Only a disabled dependent can use this package.
	install(local, "needs.same", "1", true, "same")
	install(local, "off.same", "1", false, "same")
	connect()
	if uploads.Load() != 13 || remote.Enabled("same") || !strings.Contains(d.warning, "needs.same") || strings.Contains(d.warning, "off.same") {
		t.Fatalf("disabled dependency: %d %s", uploads.Load(), d.warning)
	}
}

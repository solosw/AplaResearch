package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
	"golang.org/x/crypto/ssh"
)

func TestSSHInfoScopeAndReconnect(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	snap := &link.Snapshot{Workspace: t.TempDir(), Plugins: []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}}}
	connect := func(target string) {
		d.adopt(response{connecting: true, endpoint: sshPrefix + target, fingerprint: "private", client: desktopCore(t), snapshot: snap, focusVersion: d.focusVersion})
	}
	caller := func() hostCall {
		return hostCall{ctx: d.active.bind(t.Context()), client: d.client, pluginID: "demo", method: "apla.connection.sshInfo"}
	}
	list := func(call hostCall, remote bool, count int) map[string]string {
		t.Helper()
		raw, err := d.dispatchHost(call)
		var result struct {
			Remote      bool
			Connections []map[string]any
		}
		if err != nil || json.Unmarshal(raw, &result) != nil || result.Remote != remote || len(result.Connections) != count {
			t.Fatalf("unexpected SSH visibility %s, %v", raw, err)
		}
		ids := make(map[string]string)
		for _, info := range result.Connections {
			if len(info) != 6 || info["connected"] != true || info["port"] != float64(22) || info["name"] != info["user"].(string)+"@"+info["host"].(string) || info["id"] == "" {
				t.Fatalf("unexpected metadata %v", info)
			}
			ids[info["host"].(string)] = info["id"].(string)
		}
		return ids
	}
	connect("alice@one")
	remote := caller()
	connect("bob@two")
	d.attach("本机", desktopCore(t), snap)
	local := caller()
	id := list(remote, true, 1)["one"]
	if id == "" || list(local, false, 2)["one"] != id {
		t.Fatal("wrong connection identity")
	}
	denied := local
	denied.method = "apla.connection.channel"
	denied.channel, _ = json.Marshal(map[string]string{"id": id})
	if _, err := d.dispatchHost(denied); err == nil {
		t.Fatal("public metadata allowed channel access")
	}
	connect("alice@one")
	if _, err := d.dispatchHost(remote); err == nil {
		t.Fatal("stale workspace kept access after reconnect")
	}
	if next := list(local, false, 2)["one"]; next == "" || next == id {
		t.Fatal("connection ID did not rotate")
	}
}

func TestSSHChannelIntegration(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	dir := os.Getenv("APLA_PORTS_DIR")
	if dir == "" {
		t.Skip("set APLA_PORTS_DIR to run with a packaged ports plugin")
	}
	for _, side := range []string{"local", "remote"} {
		t.Run(side, func(t *testing.T) {
			testSSHChannelWorkspace(t, dir, side == "remote")
		})
	}
}

func testSSHChannelWorkspace(t *testing.T, dir string, remotePage bool) {
	install := func(path string) *store.Store {
		t.Helper()
		s, err := store.Open()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
		// A separate plugin submits a draft through the public host API.
		caller := filepath.Join(s.Root, "Plugins", "caller")
		testplugin.Write(t, filepath.Join(caller, "tabs.exe"))
		if err := os.WriteFile(filepath.Join(caller, "plugin.json"), []byte(`{"id":"caller","name":"Caller","version":"1.0.0","entry":"tabs.exe"}`), 0600); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"caller", "ports"} {
			if err := s.SetEnabled(id, true); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Workspace("workspace.open", path); err != nil {
			t.Fatal(err)
		}
		// An abrupt SSH loss leaves a resumable panel until its lease expires.
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := pluginworker.StopAll(ctx, filepath.Join(s.Root, "Data", "ports")); err != nil {
				t.Error(err)
			}
		})
		return s
	}
	localPath, remotePath := t.TempDir(), t.TempDir()
	connectionHome(t)
	remote := install(remotePath)
	// The fixture only serves the core's session. It grants neither direct-tcpip
	// channels nor tcpip-forward requests, even for the loopback test service.
	channels := make(chan ssh.Channel, 1)
	profile := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, _ string) {
		defer ch.Close()
		channels <- ch
		_ = core.Serve(ch, remote)
	})
	profile.Name = "Lab"
	d, click := passwordDesktop(t, profile)
	if install(localPath).Root == remote.Root {
		t.Fatal("local and remote plugin stores must be isolated")
	}
	local := desktopCore(t)
	snap, err := local.Update(t.Context(), link.Request{Op: "list"})
	if err != nil {
		t.Fatal(err)
	}
	d.attach("本机", local, snap)
	defer d.Close()
	localSession := d.active
	connect := func() {
		t.Helper()
		d.show("apla.connection")
		click("0.connect")
		if d.ssh.mode == "auth" {
			d.ssh.secret.Insert(fixturePassword)
			click("confirm")
		}
		completeOperation(t, d)
		if d.connectionError != "" || d.client == local || d.workspace != remotePath {
			t.Fatal("SSH workspace did not open", d.connectionError, d.workspace)
		}
	}
	connect()
	remoteClient := d.client
	if !remotePage {
		d.focusSession(localSession)
		if d.busy {
			completeOperation(t, d)
		}
		if d.client != local || d.workspace != localPath {
			t.Fatal("local workspace did not open")
		}
	}
	w := d.active
	service, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	addr := service.Addr().(*net.TCPAddr)
	wait := func(done func() bool) {
		t.Helper()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		deadline := time.After(12 * time.Second)
		for !done() {
			select {
			case result := <-d.done:
				d.complete(result)
			case <-tick.C:
				d.ProcessHostCalls()
				d.processSidebar()
			case <-deadline:
				t.Fatalf("desktop stalled: %s %s", w.output, d.events.text)
			}
		}
	}
	tools, _ := d.centerTabs(d.openTabs())
	if len(tools) != 1 || tools[0].owner != "ports" || len(d.sidebarButtons()) != 0 {
		t.Fatal("expected only the fixed ports tab")
	}
	d.activateUI(tools[0])
	wait(func() bool { return !d.events.activating() })
	e := d.uiEntry(d.tool)
	if e == nil || e.owner != "ports" || e.page == nil || e.region != UITab || !d.pageVisible(e) {
		t.Fatal("ports tab did not open", d.events.text)
	}
	p := e.page
	p.start(d)
	if p.err != nil {
		t.Fatal(p.err)
	}
	bridge := p.server
	request := func(method string, params any) (json.RawMessage, error) {
		t.Helper()
		route := "call"
		if method == "ping" {
			route = "lease"
		}
		body, err := json.Marshal(map[string]any{"method": "ports." + method, "params": params, "close": "ports.close"})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, bridge.URL()+route, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://"+req.URL.Host)
		var reply struct {
			Result json.RawMessage
			Error  string
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			var resp *http.Response
			resp, err = http.DefaultClient.Do(req)
			if err == nil {
				defer resp.Body.Close()
				err = json.NewDecoder(resp.Body).Decode(&reply)
			}
		}()
		wait(func() bool {
			select {
			case <-done:
				return true
			default:
				return false
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if reply.Error != "" {
			return nil, errors.New(reply.Error)
		}
		for _, s := range []string{fixturePassword, `"fingerprint"`, `"secret"`, `"channel"`} {
			if bytes.Contains(reply.Result, []byte(s)) {
				t.Fatalf("private fields leaked in ports.%s", method)
			}
		}
		return reply.Result, nil
	}
	post := func(method string, params any) json.RawMessage {
		t.Helper()
		raw, err := request(method, params)
		if err != nil || len(raw) == 0 {
			t.Fatalf("ports.%s: %v", method, err)
		}
		return raw
	}
	open := func() map[string]string {
		t.Helper()
		var panel struct{ Session string }
		if err := json.Unmarshal(post("open", struct{}{}), &panel); err != nil || panel.Session == "" {
			t.Fatal("missing panel session", err)
		}
		session := map[string]string{"session": panel.Session}
		post("ping", session)
		return session
	}
	session := open()
	var info struct {
		Remote      bool
		Connections []struct {
			ID, Name, User, Host string
			Port                 int
			Connected            bool
		}
	}
	if err := json.Unmarshal(post("sshInfo", struct{}{}), &info); err != nil || info.Remote != remotePage || len(info.Connections) != 1 {
		t.Fatal("unexpected connection list", err, info)
	}
	sshConn := info.Connections[0]
	if sshConn.ID == "" || !sshConn.Connected || sshConn.Name != profile.Name || sshConn.User+"@"+sshConn.Host != profile.Target || sshConn.Port != profile.Port {
		t.Fatal("unexpected SSH metadata", sshConn)
	}
	w.selected = "caller"
	w.params.SetText(`{"plugin":"ports","id":"ports","params":{"reverse":false,"localPort":0,"remotePort":8080}}`)
	d.request("requestTab")
	wait(func() bool { return !d.rpcBusy() })
	var ack struct{ Result struct{ Pending bool } }
	if json.Unmarshal([]byte(w.output), &ack) != nil || !ack.Result.Pending || d.uiEntry(d.tool) != e || p.server != bridge {
		t.Fatal("draft replaced the open panel or wasn't acknowledged", w.output)
	}
	var draft struct {
		Caller string
		Params struct {
			RemotePort int
			LocalPort  int
			Reverse    bool
		}
	}
	if err := json.Unmarshal(post("take", struct{}{}), &draft); err != nil || draft.Caller != "caller" || draft.Params.RemotePort != 8080 || draft.Params.Reverse || draft.Params.LocalPort != 0 || string(post("take", struct{}{})) != "null" {
		t.Fatal("expected exactly one draft", err, draft)
	}
	type mapping struct {
		ID, ConnectionID, Status, Error string
		LocalPort, RemotePort           int
		Reverse                         bool
	}
	items := func(raw json.RawMessage) []mapping {
		t.Helper()
		var state struct{ Items []mapping }
		if err := json.Unmarshal(raw, &state); err != nil || state.Items == nil {
			t.Fatal("missing panel state", err)
		}
		return state.Items
	}
	if len(items(post("list", session))) != 0 {
		t.Fatal("draft started without confirmation")
	}
	// The confirmation belongs to the desktop. No test opens an OS dialog.
	original := confirmSSH
	t.Cleanup(func() { confirmSSH = original })
	prompts := make(chan string, 8)
	denyFirst := true
	confirmSSH = func(_ context.Context, message string) error {
		prompts <- message
		if denyFirst {
			denyFirst = false
			return errors.New("denied by test")
		}
		return nil
	}
	start := func(reverse bool, checkDenial bool) mapping {
		t.Helper()
		service := sshchannel.Endpoint{Operation: "dial", Host: "127.0.0.1", Port: addr.Port}
		listener := sshchannel.Endpoint{Operation: "listen", Host: "127.0.0.1", Preferred: addr.Port}
		capability := sshRequest{ID: sshConn.ID, Server: profile.Target, ServerPort: profile.Port, Local: listener, Remote: service}
		if reverse {
			capability.Local, capability.Remote = service, listener
		}
		args := map[string]any{
			"session": session["session"], "reverse": reverse,
			"target": profile.Target, "sshPort": profile.Port, "connectionId": sshConn.ID,
			"localPort": capability.Local.Port, "remotePort": capability.Remote.Port,
		}
		if checkDenial {
			if _, err := request("start", args); err == nil {
				t.Fatal("granted without the page authorization descriptor")
			}
			wrong := capability
			wrong.ServerPort++
			args["ssh"] = wrong
			if _, err := request("start", args); err == nil || len(prompts) != 0 {
				t.Fatal("unmatched server reached the authorization prompt")
			}
			args["ssh"] = capability
			d.settings = true
			if _, err := request("start", args); err == nil || len(prompts) != 0 {
				t.Fatal("hidden page reached the authorization prompt")
			}
			d.settings = false
			if _, err := request("start", args); err == nil || len(prompts) != 1 || len(items(post("list", session))) != 0 {
				t.Fatal("desktop denial was ignored")
			}
			grant := &sshGrant{page: p, binding: p.binding.Load(), mount: w.ctx, method: "ports.start", request: capability, approved: true}
			call := hostCall{ctx: context.WithValue(w.bind(t.Context()), sshGrantKey{}, grant), client: w.client, pluginID: "ports", method: "apla.connection.channel"}
			wrong = capability
			wrong.Remote.Port = addr.Port%65535 + 1
			wrong.Local.Preferred = wrong.Remote.Port
			call.channel, _ = json.Marshal(wrong)
			if _, err := d.dispatchHost(call); err == nil || !grant.used {
				t.Fatal("accepted a substituted SSH destination")
			}
			call.channel, _ = json.Marshal(capability)
			if _, err := d.dispatchHost(call); err == nil {
				t.Fatal("reused an already consumed grant")
			}
		}
		args["ssh"] = capability
		active := items(post("start", args))
		deadline := time.Now().Add(7 * time.Second)
		for len(active) == 1 && active[0].Status == "starting" && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			active = items(post("list", session))
		}
		if len(active) != 1 || active[0].Status != "running" || active[0].ID == "" || active[0].ConnectionID != sshConn.ID || active[0].Reverse != reverse {
			t.Fatal("mapping failed", active)
		}
		return active[0]
	}
	addressOf := func(m mapping) string {
		t.Helper()
		port := m.LocalPort
		if m.Reverse {
			port = m.RemotePort
		}
		if port == 0 || port == addr.Port {
			t.Fatal("invalid allocated port", port)
		}
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	}
	waitClosed := func(address string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			// Rebind instead of dialing a draining listener and queuing a stale
			// connection for the next direction's service.AcceptTCP.
			probe, err := net.Listen("tcp4", address)
			if err == nil {
				probe.Close()
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("listener still active", address, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, reverse := range []bool{false, true} {
		active := start(reverse, !reverse)
		address := addressOf(active)
		c, err := net.DialTimeout("tcp4", address, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		deadline := time.Now().Add(4 * time.Second)
		service.SetDeadline(deadline)
		c.SetDeadline(deadline)
		peer, err := service.AcceptTCP()
		if err != nil {
			t.Fatal("service not reached", reverse, err)
		}
		defer peer.Close()
		peer.SetDeadline(deadline)
		exchange := func(from, to net.Conn, text string) {
			t.Helper()
			if _, err := io.WriteString(from, text); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, len(text))
			if _, err := io.ReadFull(to, buf); err != nil || string(buf) != text {
				t.Fatal("incorrect payload", reverse, err)
			}
		}
		exchange(c, peer, "request\x00")
		exchange(peer, c, "reply\xff")
		peer.Close()
		c.Close()
		if len(items(post("stop", map[string]string{"session": session["session"], "id": active.ID}))) != 0 {
			t.Fatal("mapping not removed")
		}
		waitClosed(address)
	}
	// Closing a live panel must revoke its peer without dropping the login.
	address := addressOf(start(remotePage, false))
	if string(post("close", session)) != "true" {
		t.Fatal("failed to close panel")
	}
	waitClosed(address)
	if _, err := remoteClient.Update(t.Context(), link.Request{Op: "list"}); err != nil {
		t.Fatal("closing the panel interrupted the SSH session", err)
	}
	// Lose the actual SSH transport with the listener on the opposite side.
	session = open()
	address = addressOf(start(!remotePage, false))
	if len(prompts) != 5 {
		t.Fatal("expected one prompt per request, including the denied request", len(prompts))
	}
	for range 5 {
		message := <-prompts
		for _, text := range []string{"ports", w.path, profile.Target + ":" + strconv.Itoa(profile.Port), "127.0.0.1:" + strconv.Itoa(addr.Port), "优先"} {
			if !strings.Contains(message, text) || strings.Contains(message, fixturePassword) {
				t.Fatalf("missing authorization detail %s or private data leaked", text)
			}
		}
	}
	(<-channels).Close()
	select {
	case <-remoteClient.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("SSH connection survived a server-side disconnect")
	}
	d.checkConnections()
	waitClosed(address)
	if remotePage {
		if p.binding.Load() != nil || w.ctx.Err() == nil {
			t.Fatal("remote page retained a binding to the disconnected core")
		}
		connect()
		if p.server != bridge || p.session != d.active || d.uiEntry(e.key) != e {
			t.Fatal("reconnect replaced the retained panel")
		}
		d.openUI(e)
		if err := json.Unmarshal(post("sshInfo", struct{}{}), &info); err != nil || len(info.Connections) != 1 || info.Connections[0].ID == sshConn.ID {
			t.Fatal("reconnected panel did not receive a fresh connection ID", err)
		}
		sshConn = info.Connections[0]
		stale := items(post("list", session))
		if len(stale) != 1 || stale[0].Status != "failed" {
			t.Fatal("lost mapping did not fail", stale)
		}
		post("stop", map[string]string{"session": session["session"], "id": stale[0].ID})
		address = addressOf(start(false, false))
		if len(prompts) != 1 {
			t.Fatal("reconnect did not prompt for fresh authorization")
		}
		post("close", session)
		waitClosed(address)
	} else {
		if err := json.Unmarshal(post("sshInfo", struct{}{}), &info); err != nil || info.Remote || len(info.Connections) != 0 {
			t.Fatal("disconnected SSH session still selectable", err)
		}
		if string(post("close", session)) != "true" {
			t.Fatal("local panel did not survive SSH disconnect")
		}
	}
}

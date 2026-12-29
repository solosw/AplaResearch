package pages

import (
	"crypto/ed25519"
	"errors"
	"image"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/transport"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/ssh"
)

func connectionUI(t *testing.T, d *Desktop, router *input.Router) func(string) {
	t.Helper()
	page := d.page("apla.connection")
	if page.Side != nil || page.Title != "SSH 服务器" {
		t.Fatal("wrong connection page")
	}
	var ops op.Ops
	draw := func(size image.Point) {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		if dim := page.Draw(g, d); dim.Size != size {
			t.Fatalf("connection page size: got %v, want %v", dim.Size, size)
		}
		router.Frame(&ops)
	}
	return func(id string) {
		t.Helper()
		draw(image.Pt(264, 315))
		draw(image.Pt(700, 690))
		if id != "" {
			button := "connection." + id
			if id == "confirm" {
				button += "." + d.ssh.mode
			}
			if id == "key" || id == "password" {
				button = "layout:" + button
			}
			b := d.buttons[button]
			if b == nil {
				t.Fatalf("missing button %q", id)
			}
			b.Click()
			draw(image.Pt(700, 690))
		}
	}
}

func connectionHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	setTestHome(t, home)
	return home
}

func TestConnectionSwitchAndDisconnect(t *testing.T) {
	connectionHome(t)
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.prefs.Servers = []sshProfile{{Target: "alice@lab", Fingerprint: "saved"}, {Target: "bob@offline"}}
	const lab = sshPrefix + "alice@lab"
	const other = sshPrefix + "alice@other:2200"
	local, remote, unsaved := desktopCore(t), desktopCore(t), desktopCore(t)
	d.attach(lab, remote, &link.Snapshot{Workspace: "/last", OpenWorkspaces: []string{"/busy", "/last"}})
	d.sessionFor(remote, "/busy").rpcProgress = "running"
	d.attach(other, unsaved, &link.Snapshot{Workspace: "/other"})
	d.attach("本机", local, &link.Snapshot{Workspace: "/local"})
	d.show("apla.connection")
	var router input.Router
	click := connectionUI(t, d, &router)
	click("")
	var labels strings.Builder
	for _, n := range router.AppendSemantics(nil) {
		labels.WriteString(n.Desc.Label)
	}
	for _, status := range []string{"当前连接", "已连接（后台）", "未保存", "未连接"} {
		if !strings.Contains(labels.String(), status) {
			t.Errorf("missing status %q", status)
		}
	}
	click("0.use")
	if d.busy || d.settings || d.ssh.mode != "" || d.client != remote || d.workspace != "/last" {
		t.Fatal("switching did not restore the last workspace without authentication")
	}
	d.show("apla.connection")
	click("0.connect")
	if d.ssh.mode != "reconnect" || d.ssh.interrupt != remote || d.busy {
		t.Fatal("reconnect did not check the host's other workspace")
	}
	click("cancel")
	click("0.connect")
	click("confirm")
	if d.ssh.mode != "auth" || d.endpointClient(lab) != remote || d.busy {
		t.Fatal("reconnect should retain the old client until authentication succeeds")
	}
	click("cancel")
	click("-2:" + other + ".use")
	if d.client != unsaved || d.workspace != "/other" || d.busy {
		t.Fatal("unsaved SSH connection was not reused")
	}
	d.show("apla.connection")
	click("0.disconnect")
	if d.ssh.mode != "disconnect" || d.ssh.interrupt != remote {
		t.Fatal("disconnect did not check the target host's background task")
	}
	click("cancel")
	if d.endpointClient(lab) != remote {
		t.Fatal("cancel closed the connection")
	}
	click("0.disconnect")
	click("confirm")
	select {
	case <-remote.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("target client was not closed")
	}
	d.checkConnections()
	if d.client != unsaved || d.endpointClient(other) != unsaved || d.endpointClient("本机") != local || d.endpointClient(lab) != nil {
		t.Fatal("disconnect affected the wrong connection")
	}
}

func TestConnectionRecheckBeforeReconnect(t *testing.T) {
	connectionHome(t)
	p := connectionServer(t, func(int) string { return "fixture refused handshake" })
	d := newDesktop(t.Context(), func() {})
	d.sshCoreDir = fixtureCoreDir(t)
	defer d.Close()
	d.prefs.Servers = []sshProfile{p}
	d.attach("本机", desktopCore(t), &link.Snapshot{})
	local := d.active
	remote := desktopCore(t)
	d.attach(sshPrefix+p.address(), remote, &link.Snapshot{Workspace: "/one", OpenWorkspaces: []string{"/one", "/two"}})
	d.show("apla.connection")
	var router input.Router
	click := connectionUI(t, d, &router)
	click("0.connect")
	if d.ssh.mode != "auth" {
		t.Fatal("expected an authentication form for an idle host")
	}
	d.show("apla.workspace")
	other := d.sessionFor(remote, "/two")
	other.rpcProgress = "running"
	d.show("apla.connection")
	click("")
	var labels strings.Builder
	for _, n := range router.AppendSemantics(nil) {
		labels.WriteString(n.Desc.Label)
	}
	if !strings.Contains(labels.String(), "确认重新连接") || !strings.Contains(labels.String(), "任务将中断") {
		t.Fatal("reopened form did not warn about interrupting running tasks")
	}
	d.ssh.secret.Insert(fixturePassword)
	d.submitSSH()
	if d.busy || d.ssh.mode != "auth" || d.connectionError == "" || d.sessionChanging(other) {
		t.Fatal("unconfirmed reconnect was not rejected before dialing")
	}
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	if !d.sessionChanging(d.active) || !d.sessionChanging(other) || d.sessionChanging(local) {
		t.Fatal("reconnect did not block new tasks only on its own host")
	}
	completeOperation(t, d)
	if d.sessionChanging(other) || d.client != remote || !d.sessionRunning(other) || !strings.Contains(d.connectionError, "fixture refused handshake") {
		t.Fatal("failed reconnect did not release and preserve the previous host")
	}
}

func TestConnectionProfiles(t *testing.T) {
	home := connectionHome(t)
	d := newDesktop(t.Context(), func() {})
	d.show("apla.connection")
	var router input.Router
	click := connectionUI(t, d, &router)
	click("ssh")
	s := &d.ssh
	s.name.SetText("实验室")
	click("")
	router.Source().Execute(key.FocusCmd{Tag: &s.host})
	click("")
	router.Queue(key.EditEvent{Text: "alice@lab"})
	click("")
	if s.host.Text() != "alice@lab" || !router.Source().Focused(&s.host) {
		t.Fatal("host field lost focus while editing")
	}
	s.port.SetText("65536")
	click("confirm")
	if s.problem == "" || len(d.prefs.Servers) != 0 {
		t.Fatal("invalid port accepted")
	}
	s.port.SetText("")
	click("key")
	s.path.SetText("-----BEGIN OPENSSH PRIVATE KEY-----")
	click("confirm")
	if s.problem == "" || len(d.prefs.Servers) != 0 {
		t.Fatal("key contents accepted")
	}
	s.path.SetText("~/keys/lab")
	click("confirm")
	saved := newDesktop(t.Context(), func() {})
	want := sshProfile{Name: "实验室", Target: "alice@lab", Port: 22, Auth: "key", KeyPath: "~/keys/lab"}
	if len(saved.prefs.Servers) != 1 || saved.prefs.Servers[0] != want || d.busy {
		t.Fatalf("wrong saved profile: %+v", saved.prefs.Servers)
	}
	d.prefs.Servers[0].Fingerprint = "SHA256:example"
	if !d.savePrefs() {
		t.Fatal("cannot save fixture fingerprint")
	}
	d.openSSH(0)
	click("")
	if s.secret.Mask == 0 || s.secret.InputHint != key.HintPassword {
		t.Fatal("passphrase field not masked")
	}
	s.secret.Insert("private-passphrase")
	old := s.secret
	d.show("apla.settings")
	if s.secret == old || s.secret.Text() != "" || old.Text() != "" {
		t.Fatal("leaving page kept sensitive editor")
	}
	d.show("apla.connection")
	s.secret.Insert("private-passphrase")
	old = s.secret
	click("cancel")
	if old.Text() != "" || s.secret != nil {
		t.Fatal("cancel retained passphrase")
	}
	click("0.edit")
	s.name.SetText("工作站")
	click("password")
	click("confirm")
	p := d.prefs.Servers[0]
	if p.Fingerprint == "" || p.KeyPath != "" || p.Auth != "password" {
		t.Fatalf("wrong profile after auth edit: %+v", p)
	}
	click("0.edit")
	s.port.SetText("2022")
	click("confirm")
	if d.prefs.Servers[0].Fingerprint != "" || d.prefs.Servers[0].address() != "alice@lab:2022" {
		t.Fatal("port change kept old trust")
	}
	data, err := storedPrefs(filepath.Join(home, "AplaResearch", "Config"))
	if err != nil || strings.Contains(data, "private-passphrase") || strings.Contains(data, "PRIVATE KEY") {
		t.Fatal("could not verify saved metadata", err)
	}
	click("0.remove")
	click("cancel")
	if len(d.prefs.Servers) != 1 {
		t.Fatal("cancel removed entry")
	}
	click("0.remove")
	click("confirm")
	if len(newDesktop(t.Context(), func() {}).prefs.Servers) != 0 || d.busy {
		t.Fatal("remove failed or connected implicitly")
	}
}

func TestConnectionSaveFailure(t *testing.T) {
	home := connectionHome(t)
	d := newDesktop(t.Context(), func() {})
	d.show("apla.connection")
	original := []sshProfile{{Target: "alice@lab", Port: 22, Auth: "password"}, {Target: "bob@lab", Port: 22, Auth: "password"}}
	d.prefs.Servers = slices.Clone(original)
	if !d.savePrefs() {
		t.Fatal("cannot save initial profiles")
	}
	path := filepath.Join(home, "AplaResearch", "Config", "state.vscdb")
	if err := os.Rename(path, path+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	click := connectionUI(t, d, new(input.Router))
	fail := func(mode string) {
		t.Helper()
		click("confirm")
		click("")
		if d.busy || d.connecting || d.ssh.mode != mode || d.ssh.problem == "" || !slices.Equal(d.prefs.Servers, original) {
			t.Fatalf("failed %s did not roll back in place: mode=%q, problem=%q, servers=%+v", mode, d.ssh.mode, d.ssh.problem, d.prefs.Servers)
		}
	}
	click("ssh")
	d.ssh.host.SetText("alice@new")
	fail("edit")
	if d.ssh.host.Text() != "alice@new" {
		t.Fatal("lost new profile")
	}
	click("cancel")
	click("0.edit")
	fail("edit") // An unchanged form still needs an inline write error.
	d.ssh.name.SetText("工作站")
	fail("edit")
	if d.ssh.name.Text() != "工作站" {
		t.Fatal("lost profile edits")
	}
	click("cancel")
	click("0.remove")
	fail("remove")
	click("cancel")
	d.ssh = sshState{mode: "verify", index: 1, fingerprint: "SHA256:fixture"}
	fail("verify")
	if d.ssh.fingerprint != "SHA256:fixture" {
		t.Fatal("lost pending fingerprint")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".backup", path); err != nil {
		t.Fatal(err)
	}
	click("confirm")
	restored := newDesktop(t.Context(), func() {})
	if d.busy || d.ssh.mode != "auth" || d.ssh.index != 1 || d.connectionError != "" || restored.prefs.Servers[1].Fingerprint != "SHA256:fixture" {
		t.Fatal("retry failed to save trust before authentication", d.connectionError)
	}
}

func TestConnectionProfileConflict(t *testing.T) {
	for _, mode := range []string{"edit", "unchanged", "remove", "verify"} {
		t.Run(mode, func(t *testing.T) {
			connectionHome(t)
			d := newDesktop(t.Context(), func() {})
			d.show("apla.connection")
			d.prefs.Servers = []sshProfile{{Target: "alice@lab", Port: 22, Auth: "password"}}
			if !d.savePrefs() {
				t.Fatal("cannot save initial profile")
			}
			click := connectionUI(t, d, new(input.Router))
			switch mode {
			case "unchanged":
				click("0.edit")
			case "edit":
				click("0.edit")
				d.ssh.name.SetText("工作站")
			case "remove":
				click("0.remove")
			case "verify":
				d.ssh = sshState{mode: mode, index: 0, fingerprint: "SHA256:fixture"}
			}
			other := newDesktop(t.Context(), func() {})
			other.prefs.Servers = []sshProfile{{Target: "bob@other", Port: 22, Auth: "password", Fingerprint: "SHA256:other"}}
			if !other.savePrefs() {
				t.Fatal("cannot simulate another desktop saving")
			}
			click("confirm")
			click("")
			restored := newDesktop(t.Context(), func() {})
			if d.busy || d.connecting || d.ssh.mode != "" || d.connectionError == "" || !slices.Equal(d.prefs.Servers, other.prefs.Servers) || !slices.Equal(restored.prefs.Servers, other.prefs.Servers) {
				t.Fatalf("stale %s acted on replacement profile: mode=%q, error=%q, servers=%+v", mode, d.ssh.mode, d.connectionError, d.prefs.Servers)
			}
		})
	}
}

const fixturePassword = "fixture-password"
const replacementPassword = "fixture-updated"
const fixtureLinuxCore = "fixture-linux-amd64"

func fixtureCoreDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "apla-core-linux-amd64"), []byte(fixtureLinuxCore), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The loopback server speaks the core wire protocol over an in-process SSH channel.
func connectionServer(t *testing.T, outcome func(int) string) sshProfile {
	t.Helper()
	return connectionServerWithCore(t, outcome, serveFixtureCore)
}

func connectionServerWithCore(t *testing.T, outcome func(int) string, serve func(ssh.Channel, string)) sshProfile {
	t.Helper()
	return connectionServerAuth(t, outcome, serve, nil)
}

func connectionServerAuth(t *testing.T, outcome func(int) string, serve func(ssh.Channel, string), public ssh.PublicKey) sshProfile {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	_, host, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(host)
	if err != nil {
		t.Fatal(err)
	}
	server := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if meta.User() == "alice" && (string(password) == fixturePassword || string(password) == replacementPassword) {
			return nil, nil
		}
		return nil, errors.New("unexpected credentials")
	}}
	if public != nil {
		server.PasswordCallback = nil
		server.PublicKeyCallback = func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if meta.User() == "alice" && slices.Equal(public.Marshal(), key.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("unexpected public key")
		}
	}
	server.AddHostKey(signer)
	go func() {
		for n := 0; ; n++ {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConnectionFixture(raw, server, outcome(n), serve)
		}
	}()
	return sshProfile{Target: "alice@127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, Auth: "password", Fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
}

func TestConnectionHandshake(t *testing.T) {
	home := connectionHome(t)
	t.Setenv("PATH", home)
	d := newDesktop(t.Context(), func() {})
	d.sshCoreDir = fixtureCoreDir(t)
	defer d.Close()
	p := connectionServer(t, func(n int) string {
		if n > 1 {
			return "fixture refused handshake"
		}
		return "upload"
	})
	fp := p.Fingerprint
	p.Fingerprint = ""
	const secret = fixturePassword
	d.prefs.Servers = []sshProfile{p}
	if !d.savePrefs() {
		t.Fatal("cannot save loopback profile")
	}
	d.connect(p.address())
	if !d.connecting || d.ssh.mode != "dial" {
		t.Fatal("explicit target did not request its fingerprint")
	}
	click := connectionUI(t, d, new(input.Router))
	completeOperation(t, d)
	if d.ssh.mode != "verify" || d.ssh.fingerprint != fp || d.prefs.Servers[0].Fingerprint != "" || d.connectionError != "" || d.unread() != 0 {
		t.Fatal("missing first-contact confirmation or spurious failure", d.connectionError)
	}
	click("confirm")
	if d.busy || d.ssh.mode != "auth" || d.prefs.Servers[0].Fingerprint != fp {
		t.Fatal("fingerprint not confirmed")
	}
	d.ssh.secret.Insert(secret)
	click("confirm")
	if d.ssh.secret.Text() != "" || !d.connecting {
		t.Fatal("sensitive input kept while connecting")
	}
	firstProgress := d.sshProgress
	completeOperation(t, d)
	if firstProgress == nil || d.sshProgress != nil {
		t.Fatal("completed connection retained pending progress")
	}
	if d.client == nil || d.endpoint != sshPrefix+p.address() || d.root != "/fixture/AplaResearch" || d.disconnected {
		t.Fatal("unexpected handshake")
	}
	old := d.client
	checkRemote := func() {
		t.Helper()
		snap := d.connectionFor(old).snapshot
		if snap.Platform != "linux-amd64" || len(d.plugins) != 2 || !d.current().Equal(link.Plugin{
			ID: "tools", Name: "远端工具", Description: "远端描述", Protocol: "jsonrpc", Executable: "bin/tools", Version: "2.1.0", Enabled: true,
		}) || d.plugins[1].ID != "paused" || d.plugins[1].Enabled {
			t.Fatalf("wrong remote plugin snapshot: %+v", snap)
		}
		if d.events.client != old || !slices.Equal(d.events.buttons, []sidebarItem{{Plugin: "tools", ID: "run", Title: "远端运行"}}) {
			t.Fatalf("wrong remote sidebar: %+v", d.events.buttons)
		}
	}
	checkRemote()
	click("0.connect")
	if d.sshProgress == nil || d.sshProgress == firstProgress {
		t.Fatal("reconnect did not isolate pending progress")
	}
	completeOperation(t, d)
	if d.sshProgress != nil || d.ssh.mode != "retry" || len(d.sshLogins) != 1 {
		t.Fatal("core initialization failure should keep the verified login for manual retry")
	}
	if !strings.Contains(d.connectionError, "fixture refused handshake") || d.ssh.secret.Text() != "" || d.client != old || d.disconnected || d.root != "/fixture/AplaResearch" {
		t.Fatal("failed switch lost session or kept password")
	}
	checkRemote()
	if _, err := old.Update(t.Context(), link.Request{Op: "list"}); err != nil {
		t.Fatal(err)
	}
	d.ssh.mode = "dial"
	d.complete(response{connecting: true, err: &transport.HostKeyError{Fingerprint: "SHA256:new", Changed: true}})
	click("")
	if d.ssh.mode != "blocked" || d.prefs.Servers[0].Fingerprint != fp || len(d.sshLogins) != 0 {
		t.Fatal("changed host key accepted")
	}
	saved := newDesktop(t.Context(), func() {})
	data, err := storedPrefs(filepath.Join(home, "AplaResearch", "Config"))
	if err != nil || strings.Contains(data, secret) || saved.prefs.Servers[0].Fingerprint != fp {
		t.Fatal("unexpected stored credentials or trust", err)
	}
}

func TestConnectionSyncProgress(t *testing.T) {
	started, proceed := make(chan struct{}), make(chan struct{})
	p := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, failure string) {
		close(started)
		select {
		case <-proceed:
			serveFixtureCore(ch, failure)
		case <-t.Context().Done():
			ch.Close()
		}
	})
	d, click := passwordDesktop(t, p)
	local := desktopCore(t)
	plugin := link.Plugin{ID: "tools", Name: "本机工具", Version: "1.0.0", Protocol: "jsonrpc"}
	d.attach("本机", local, &link.Snapshot{Plugins: []link.Plugin{plugin}, OpenWorkspaces: []string{}})
	d.starting = false
	click("0.connect")
	d.ssh.secret.Insert(fixturePassword)
	click("confirm")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out opening the fixture core")
	}
	deadline := time.After(5 * time.Second)
	for d.progress != "正在同步远端插件信息…" {
		select {
		case d.progress = <-d.sshProgress:
		case <-deadline:
			t.Fatal("no SSH sync progress")
		}
	}
	var router input.Router
	var ops op.Ops
	d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1200, 800))})
	router.Frame(&ops)
	var labels strings.Builder
	for _, n := range router.AppendSemantics(nil) {
		labels.WriteString(n.Desc.Label)
	}
	if d.progress != "正在同步远端插件信息…" || !strings.Contains(labels.String(), d.progress) || !strings.Contains(labels.String(), "自动部署") || strings.Contains(labels.String(), "PATH") {
		t.Fatalf("missing SSH progress or deployment guidance: %s", labels.String())
	}
	if d.client != local || !d.current().Equal(plugin) || len(d.events.buttons) != 0 {
		t.Fatal("candidate replaced local plugin data before handoff")
	}
	close(proceed)
	completeOperation(t, d)
	if d.sshProgress != nil || d.current().Version != "2.1.0" || !d.current().Enabled || len(d.events.buttons) != 1 {
		t.Fatal("did not complete plugin synchronization")
	}
	if len(d.notices.history) == 0 || !strings.Contains(d.notices.history[len(d.notices.history)-1].message, "已同步 2 个远端插件") {
		t.Fatal("missing remote plugin synchronization notice")
	}
	if !d.activateEndpoint("本机") || !d.current().Equal(plugin) || len(d.events.buttons) != 0 {
		t.Fatal("remote synchronization changed local plugins")
	}
	if !d.activateEndpoint(sshPrefix+p.address()) || d.current().Version != "2.1.0" || len(d.events.buttons) != 1 {
		t.Fatal("switching hosts lost remote plugin data")
	}
}

func serveConnectionFixture(raw net.Conn, server *ssh.ServerConfig, failure string, serve func(ssh.Channel, string)) {
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	conn, chans, reqs, err := ssh.NewServerConn(raw, server)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	stages := []string{"probe", "check"}
	check := "ready\n"
	if failure == "upload" {
		check = "upload\n"
		stages = append(stages, "upload")
		failure = ""
	}
	for _, stage := range append(stages, "start") {
		ch := <-chans
		if ch == nil || ch.ChannelType() != "session" {
			return
		}
		stream, commands, err := ch.Accept()
		if err != nil {
			return
		}
		req := <-commands
		var cmd struct{ Command string }
		if req == nil || req.Type != "exec" || ssh.Unmarshal(req.Payload, &cmd) != nil || !strings.Contains(cmd.Command, "# apla-"+stage) {
			return
		}
		req.Reply(true, nil)
		switch stage {
		case "probe":
			io.WriteString(stream, "Linux x86_64\n")
		case "check":
			io.WriteString(stream, check)
		case "upload":
			data, err := io.ReadAll(stream)
			if err != nil || string(data) != fixtureLinuxCore {
				return
			}
		case "start":
			// The deadline guards setup only. Live plugin sessions outlast the handshake.
			if err := raw.SetDeadline(time.Time{}); err != nil {
				return
			}
			serve(stream, failure)
			return
		}
		stream.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		stream.Close()
	}
}

func serveFixtureCore(stream ssh.Channel, failure string) {
	defer stream.Close()
	if failure == "exit-127" {
		stream.Stderr().Write([]byte("apla-core: command not found"))
		stream.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{127}))
		return
	}
	session, err := yamux.Server(stream, nil)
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
		if err := link.Read(rpc, &req); err != nil || req.Op != "list" || req.Version != link.Version {
			return
		}
		reply := link.Reply{Snapshot: &link.Snapshot{
			Platform: "linux-amd64", Root: "/fixture/AplaResearch", OpenWorkspaces: []string{},
			Plugins: []link.Plugin{
				{ID: "tools", Name: "远端工具", Description: "远端描述", Protocol: "jsonrpc", Executable: "bin/tools", Version: "2.1.0", Enabled: true},
				{ID: "paused", Name: "已停用", Version: "1.0.0", Protocol: "jsonrpc"},
			},
			Sidebars: []link.Sidebar{{Plugin: "tools", Buttons: []link.SidebarButton{{ID: "run", Title: "远端运行"}}}},
		}}
		if failure == "warning" {
			reply.Snapshot.Warning = fixturePassword
		} else if failure != "" {
			reply = link.Reply{Error: failure}
		}
		if err := link.Write(rpc, reply); err != nil {
			return
		}
		rpc.Close()
	}
}

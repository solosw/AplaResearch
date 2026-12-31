package pages

import (
	"image"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestWorkspaceHostFilter(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	const remote = sshPrefix + "alice@lab:2200"
	const offline = sshPrefix + "bob@lab"
	long := strings.Repeat("实验室", 40)
	d.prefs.Servers = []sshProfile{{Name: long, Target: "alice@lab", Port: 2200}, {Name: long, Target: "bob@lab", Fingerprint: "saved"}}
	d.attach(remote, desktopCore(t), &link.Snapshot{Workspace: "/same", OpenWorkspaces: []string{"/same"}, Recent: []string{"/same", "/remote"}})
	background := d.active
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: "/same", OpenWorkspaces: []string{"/same"}, Recent: []string{"/same", "/local"}})
	local := d.active
	var router input.Router
	var ops op.Ops
	size := image.Pt(180, 420)
	frame := func() {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		if dim := d.sidebar(g); dim.Size != size {
			t.Fatalf("sidebar has size %v, want %v", dim.Size, size)
		}
		router.Frame(&ops)
	}
	control := func(label string) image.Rectangle {
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Description == label {
				return n.Desc.Bounds
			}
		}
		return image.Rectangle{}
	}
	click := func(label string) {
		t.Helper()
		r := control(label)
		if r.Empty() || !r.In(image.Rectangle{Max: size}) {
			t.Fatalf("missing or clipped %q at %v", label, r)
		}
		p := r.Min.Add(r.Max).Div(2)
		at := f32.Pt(float32(p.X), float32(p.Y))
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: at, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		frame()
		frame()
	}
	const localFolder = "本机 · /same"
	const sshFolder = remote + " · /same"
	const menu = "按 SSH 服务器筛选工作区"
	const connect = "未连接 · 点击连接并打开文件夹"
	first := "1 · " + long + " · alice@lab:2200"
	second := "2 · 未连接 · " + long + " · bob@lab"
	frame()
	if control(localFolder).Empty() || control(sshFolder).Empty() {
		t.Fatal("all hosts should be visible initially")
	}
	click("本地")
	if control(localFolder).Empty() || !control(sshFolder).Empty() || control("重新打开 /local").Empty() {
		t.Fatal("local filter leaked a remote workspace or hid local history")
	}
	click(menu)
	if control(second).Empty() {
		t.Fatal("missing offline host with duplicate name")
	}
	click(first)
	if d.tree.filter.endpoint != remote || !control(localFolder).Empty() || control(sshFolder).Empty() || !control("重新打开 /local").Empty() || control("重新打开 /remote").Empty() || !control("重新打开 /same").Empty() {
		t.Fatal("wrong host, duplicate history, or empty filtered view")
	}
	click("新建工作区")
	if !d.picker.create || d.picker.client != background.client || d.client != background.client {
		t.Fatal("new workspace did not follow the selected SSH host")
	}
	d.clearPicker()
	d.activateEndpoint("本机")
	frame()
	frame()
	click(menu + " · " + first)
	click(second)
	if d.tree.filter.endpoint != offline || control(connect).Empty() || !control(sshFolder).Empty() || !control(localFolder).Empty() || d.busy || d.settings || d.active != local || background.ctx.Err() != nil || !d.tree.expanded[folderKey("本机", "/same")] {
		t.Fatal("filter connected, changed session state, or exposed another host")
	}
	d.prefs.Servers[1].Name = "SSH"
	frame()
	if control(menu + " · 2 · 未连接 · SSH · bob@lab").Empty() {
		t.Fatal("renamed SSH profile lost selection")
	}
	d.prefs.Servers = d.prefs.Servers[:1]
	frame()
	if d.tree.filter.endpoint != "" || control(localFolder).Empty() || control(sshFolder).Empty() {
		t.Fatal("removed profile left a stale selection")
	}
	click(menu)
	click(first)
	d.prefs.Servers = nil
	frame()
	if d.tree.filter.endpoint != remote || control(menu+" · 1 · alice@lab:2200").Empty() {
		t.Fatal("unsaved connection lost its filter")
	}
	d.detach(d.connectionFor(background.client))
	frame()
	if d.tree.filter.endpoint != "" || control(localFolder).Empty() || !control(menu).Empty() {
		t.Fatal("disconnected unsaved host survived in the filter")
	}
	d.prefs.Servers = []sshProfile{{Target: "bob@lab", Fingerprint: "saved"}}
	frame()
	click(menu)
	click("1 · 未连接 · bob@lab")
	click(connect)
	if d.intent.endpoint != offline || d.ssh.mode != "auth" || d.client != local.client || d.busy {
		t.Fatal("offline action did not route to SSH authentication")
	}
	d.cancelWorkspaceIntent()
	d.show("apla.workspace")
	d.prefs.Language = "en"
	frame()
	frame()
	click("New workspace")
	if d.intent.endpoint != offline || !d.intent.create || d.ssh.mode != "auth" || d.picker.client != nil {
		t.Fatal("new workspace did not wait for SSH authentication")
	}
	d.starting = false
	d.ssh.mode = "dial"
	authenticated := desktopCore(t)
	d.complete(response{connecting: true, client: authenticated, endpoint: offline, snapshot: &link.Snapshot{}, focusVersion: d.focusVersion})
	if !d.picker.create || d.picker.client != authenticated || d.settings || d.intent.endpoint != "" {
		t.Fatal("SSH authentication did not restore workspace creation on the selected host")
	}
}

func TestWorkspaceFilteredHistory(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	dir := t.TempDir()
	const host = sshPrefix + "alice@lab"
	d.attach(host, desktopCore(t), nil)
	remote := d.client
	openClose := func() {
		d.manage(link.Request{Op: "workspace.open", Path: dir})
		completeOperation(t, d)
		d.manage(link.Request{Op: "workspace.close", Path: dir})
		completeOperation(t, d)
	}
	openClose()
	setTestHome(t, t.TempDir())
	d.attach("本机", desktopCore(t), nil)
	local := d.client
	openClose()
	d.filterWorkspaces(host)
	key := folderKey(host, dir)
	workspaceTreeFrame(t, d, "")
	workspaceTreeFrame(t, d, "recent-actions:"+key)
	workspaceTreeFrame(t, d, "forget:"+key)
	completeOperation(t, d)
	if d.client != local || len(d.recent) != 1 || len(d.connectionFor(remote).snapshot.Recent) != 0 {
		t.Fatal("removing remote history changed the active host or local history")
	}
	d.filterWorkspaces("本机")
	d.activateEndpoint(host)
	workspaceTreeFrame(t, d, "")
	workspaceTreeFrame(t, d, "recent:"+folderKey("本机", dir))
	completeOperation(t, d)
	if d.client != local || d.workspace != dir || d.sessionFor(remote, dir) != nil {
		t.Fatal("recent entry opened on the wrong host")
	}
	d.filterWorkspaces(host)
	d.picker.client = local
	d.finishPicker("")
	if d.tree.filter.endpoint != host {
		t.Fatal("cancel changed the filter")
	}
	d.picker.client = local
	d.finishPicker(t.TempDir())
	completeOperation(t, d)
	if d.tree.filter.endpoint != "本机" {
		t.Fatal("choosing a folder on another host left it hidden")
	}
}

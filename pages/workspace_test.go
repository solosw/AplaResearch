package pages

import (
	"image"
	"runtime"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func workspaceTreeFrame(t *testing.T, d *Desktop, click string) map[string]bool {
	t.Helper()
	if click != "" {
		b := d.buttons["layout:"+click]
		if b == nil {
			t.Fatalf("missing control %q", click)
		}
		b.Click()
	}
	var router input.Router
	var ops op.Ops
	g := C{Ops: &ops, Source: router.Source(), Constraints: layout.Exact(image.Pt(180, 400)), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	d.folderTree(g)
	router.Frame(&ops)
	visible := make(map[string]bool)
	for _, node := range router.AppendSemantics(nil) {
		visible[node.Desc.Description] = true
	}
	return visible
}

func TestPlatformFolders(t *testing.T) {
	const remote = sshPrefix + "example"
	const dir = `/work/a\b `
	if folderName(remote, dir) != `a\b ` || folderParent(remote, dir) != "/work" || directoryInput(remote, dir) != dir {
		t.Fatal("changed a Linux path on an SSH workspace")
	}
	if runtime.GOOS == "windows" {
		if folderName("本机", `D:\项目\示例`) != "示例" || folderName("本机", `D:\`) != `D:\` || directoryInput("本机", `~\项目`) != "~/项目" {
			t.Fatal("Windows drive or home path not preserved")
		}
	} else if folderName("本机", dir) != `a\b ` {
		t.Fatal("changed local Unix directory name")
	}
}

func TestCurrentWorkspaceWinsOverLateSelection(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	d.attach("本机", client, &link.Snapshot{Workspace: "/first", OpenWorkspaces: []string{"/first"}})
	current := d.active
	workspaceTreeFrame(t, d, "")
	d.busy, d.connecting = true, true
	late := response{connecting: true, client: desktopCore(t), endpoint: sshPrefix + "slow", focusVersion: d.focusVersion,
		snapshot: &link.Snapshot{Workspace: "/remote", OpenWorkspaces: []string{"/remote"}}}
	workspaceTreeFrame(t, d, "folder:"+folderKey(current.endpoint, current.path))
	d.complete(late)
	if d.active != current || d.focusVersion == late.focusVersion || d.sessionFor(late.client, "/remote") == nil {
		t.Fatal("late connection overrode explicit focus on the current folder")
	}
	opening := response{op: "workspace.open", owner: current, client: client, focusVersion: d.focusVersion,
		snapshot: &link.Snapshot{Workspace: "/next", OpenWorkspaces: []string{"/first", "/next"}}}
	workspaceTreeFrame(t, d, "folder:"+folderKey(current.endpoint, current.path))
	d.complete(opening)
	if d.active != current || d.sessionFor(client, "/next") == nil {
		t.Fatal("late folder open overrode explicit focus on the current folder")
	}
}

func TestUnboundSessionEntry(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	host := sshPrefix + "server"
	d.attach(host, client, &link.Snapshot{OpenWorkspaces: []string{}})
	unbound := d.active
	unbound.rpcProgress = "正在调用"
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: "/local", OpenWorkspaces: []string{"/local"}})
	button := "unbound:" + host
	workspaceTreeFrame(t, d, "")
	if d.buttons["layout:"+button] != nil {
		t.Fatal("another endpoint's folder exposed the unbound session")
	}
	d.focusSession(unbound)
	d.apply(&link.Snapshot{Workspace: "/remote", OpenWorkspaces: []string{"/remote"}})
	folder := d.active
	unbound.rpcProgress = ""
	workspaceTreeFrame(t, d, "")
	if d.buttons["layout:"+button] != nil {
		t.Fatal("blank session added a redundant entry")
	}
	unbound.rpcProgress = "正在调用"
	title := "插件任务（无目录） · " + host
	if !workspaceTreeFrame(t, d, "")[title+" · 运行中"] || d.buttons["layout:close:"+folderKey(host, "")] != nil {
		t.Fatal("missing running status or spurious close action")
	}
	workspaceTreeFrame(t, d, button)
	if d.active != unbound || d.workspace != "" || d.busy || d.section != "apla.plugins" || !d.rpcBusy() {
		t.Fatal("running console not restored or empty path persisted")
	}
	d.show("apla.workspace")
	d.focusSession(folder)
	unbound.rpcProgress, unbound.output = "", "result"
	if !workspaceTreeFrame(t, d, "")[title] {
		t.Fatal("completed result no longer accessible")
	}
	workspaceTreeFrame(t, d, button)
	if d.active != unbound || d.output != "result" || d.busy {
		t.Fatal("lost console result")
	}
	d.show("apla.workspace")
	d.focusSession(folder)
	unbound.output = ""
	unbound.events.hidden = sidebarItem{Plugin: "example", ID: "run"}
	unbound.events.title, unbound.events.text = "结果", "done"
	if !workspaceTreeFrame(t, d, "")[title] {
		t.Fatal("hidden sidebar result no longer accessible")
	}
	workspaceTreeFrame(t, d, button)
	if _, text := d.sidebarResult(); d.active != unbound || text != "done" || d.settings || d.busy {
		t.Fatal("did not restore unbound sidebar result")
	}
}

func TestWorkspacePage(t *testing.T) {
	setTestHome(t, t.TempDir())
	p := Workspace()
	if p.ID != "apla.workspace" || p.Title != "工作区" || p.Draw == nil || p.Side == nil {
		t.Fatal("incomplete workspace plugin")
	}
	d := &Desktop{Theme: material.NewTheme(), endpoint: "本机", root: "/tmp/AplaResearch", buttons: make(map[string]*widget.Clickable), invalidate: func() {}}
	var ops op.Ops
	for _, tc := range []struct {
		dir, name    string
		disconnected bool
	}{
		{"", "未打开工作区", false}, {"/tmp/项目 A", "项目 A", false}, {"/", "/", true},
	} {
		d.workspace, d.disconnected = tc.dir, tc.disconnected
		if tc.dir != "" {
			d.endpoint = "SSH · server"
			d.recent = []string{tc.dir, "/remote/" + strings.Repeat("nested/", 40) + "data"}
		}
		if name := d.workspaceName(); name != tc.name {
			t.Fatalf("workspace name %q", name)
		}
		for _, pane := range []struct {
			draw  func(C, *Desktop) D
			width int
		}{{p.Draw, 376}, {p.Side, 266}} {
			ops.Reset()
			size := image.Pt(pane.width, 440)
			g := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
			if dims := pane.draw(g, d); dims.Size != size {
				t.Fatalf("workspace pane size %v want %v", dims.Size, size)
			}
		}
	}
}

package pages

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func TestDesktopDividerDrag(t *testing.T) {
	for _, scale := range []int{1, 2} {
		t.Run(strconv.Itoa(scale)+"x", func(t *testing.T) {
			home := t.TempDir()
			setTestHome(t, home)
			d := newDesktop(t.Context(), func() {})
			defer d.Close()
			d.workspace = home
			d.disconnected = false
			// Keep all real widgets in the hit tree. Observe the content widths
			// passed through toolPane before invoking the workspace itself.
			var content [2]int
			observe := func(index int, draw func(C, *Desktop) D) func(C, *Desktop) D {
				return func(g C, d *Desktop) D {
					content[index] = g.Constraints.Max.X
					return draw(g, d)
				}
			}
			for i := range d.pages {
				if p := &d.pages[i]; p.ID == "apla.workspace" {
					p.Draw = observe(0, p.Draw)
				}
			}
			if err := d.RegisterUI("demo", UIRight, UIItem{ID: "inspector", Title: "Inspector", Draw: observe(1, func(g C, _ *Desktop) D {
				return D{Size: g.Constraints.Max}
			})}); err != nil {
				t.Fatal(err)
			}
			var router input.Router
			var ops op.Ops
			frame := func() {
				ops.Reset()
				content = [2]int{}
				d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(),
					Metric:      unit.Metric{PxPerDp: float32(scale), PxPerSp: float32(scale)},
					Constraints: layout.Exact(image.Pt(1216*scale, 700*scale))})
				router.Frame(&ops)
			}
			queue := func(kind pointer.Kind, x, y int, buttons pointer.Buttons) {
				router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: buttons,
					Position: f32.Pt(float32(x*scale), float32(y*scale))})
			}
			send := func(kind pointer.Kind, x, y int, buttons pointer.Buttons) {
				queue(kind, x, y, buttons)
				frame()
			}
			check := func(center, right int) {
				t.Helper()
				if want := [2]int{center * scale, right * scale}; content != want {
					t.Fatalf("center/right content widths %v, want %v", content, want)
				}
			}
			saved := func() string {
				t.Helper()
				data, err := storedPrefs(filepath.Join(home, "AplaResearch", "Config"))
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				return data
			}
			drag := func(x, dx, center, right, dc, dr int) {
				t.Helper()
				before := saved()
				unchanged := func() {
					t.Helper()
					if saved() != before {
						t.Fatal("preview or cancellation wrote desktop preferences")
					}
				}
				for _, end := range []pointer.Kind{pointer.Cancel, pointer.Release} {
					send(pointer.Move, x, 320, 0)
					if router.Cursor() != pointer.CursorColResize {
						t.Fatalf("missed divider at x=%d", x)
					}
					send(pointer.Press, x, 320, pointer.ButtonPrimary)
					check(center, right)
					send(pointer.Move, x+dx/2, 321, pointer.ButtonPrimary)
					check(center+dc/2, right+dr/2)
					unchanged()
					send(pointer.Move, x+dx, 322, pointer.ButtonPrimary)
					check(center+dc, right+dr)
					unchanged()
					send(end, x+dx, 322, 0)
					if end == pointer.Cancel {
						check(center, right)
						unchanged()
					} else {
						check(center+dc, right+dr)
					}
				}
			}
			frame()
			// 1200dp inside the margin: 246 + 8 + 590 + 8 + 348.
			// Center and right use 18dp and 12dp horizontal insets respectively.
			check(554, 324)
			drag(258, 44, 554, 324, -44, 0)
			drag(856, -32, 510, 324, -32, 32)
			var disk Desktop
			disk.loadPrefs()
			if disk.prefs.LeftWidth != 290 || disk.prefs.RightWidth != 380 {
				t.Fatalf("unexpected saved widths: %+v", disk.prefs)
			}
			// Click the actual center toggle. The remaining 1192dp split 290:380.
			send(pointer.Press, 808, 15, pointer.ButtonPrimary)
			send(pointer.Release, 808, 15, 0)
			frame()
			check(0, 640)
			drag(528, 40, 0, 640, 0, -40)
			disk.loadPrefs()
			if !disk.prefs.HideCenter || disk.prefs.PairRatio != float32(556.0/1192) {
				t.Fatalf("unexpected saved two-pane layout: %+v", disk.prefs)
			}
			// A fast drag can arrive entirely between two frames. The release
			// position, not the last move, determines the final divider location.
			queue(pointer.Press, 568, 320, pointer.ButtonPrimary)
			queue(pointer.Move, 550, 321, pointer.ButtonPrimary)
			queue(pointer.Release, 532, 322, 0)
			frame()
			check(0, 636)
			disk.loadPrefs()
			if disk.prefs.PairRatio != float32(520.0/1192) {
				t.Fatalf("fast drag lost the release position: %v", disk.prefs.PairRatio)
			}
		})
	}
}

func TestWorkspaceSessionControls(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	dir := t.TempDir()
	open := func(endpoint string) *workspaceSession {
		t.Helper()
		setTestHome(t, t.TempDir())
		d.attach(endpoint, desktopCore(t), nil)
		d.manage(link.Request{Op: "workspace.open", Path: dir})
		completeOperation(t, d)
		if d.workspace == "" {
			t.Fatal(d.warning)
		}
		return d.active
	}
	local := open("本机")
	remote := open(sshPrefix + "user@server")
	localKey, remoteKey := folderKey(local.endpoint, local.path), folderKey(remote.endpoint, remote.path)
	local.rpcProgress = "正在调用…"
	pending, cancel := context.WithCancel(t.Context())
	defer cancel()
	d.events.activation, d.events.stopActivation = pending, cancel
	for _, w := range []*workspaceSession{local, remote} {
		e := d.eventsFor(w)
		e.client, e.providers = w.client, []string{"example"}
		e.folders = map[string]map[string][]sidebarItem{w.path: {"example": {{Plugin: "example", ID: "one", Folder: w.path, Title: "会话"}}}}
	}

	var ops op.Ops
	var router input.Router
	size := image.Pt(920, 530)
	frame := func() {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Constraints: layout.Exact(size), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		if got := d.page("apla.layout").Draw(g, d).Size; got != size {
			t.Fatalf("layout %v, want %v", got, size)
		}
		router.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		b := d.buttons[id]
		if b == nil {
			t.Fatalf("button missing: %q", id)
		}
		b.Click()
		frame()
		frame()
	}
	control := func(description string, selected bool) f32.Point {
		t.Helper()
		for _, node := range router.AppendSemantics(nil) {
			if node.Desc.Description != description {
				continue
			}
			bounds := node.Desc.Bounds
			if node.Desc.Selected != selected || bounds.Empty() || !bounds.In(image.Rectangle{Max: size}) {
				t.Fatalf("unexpected control state at minimum size: %+v", node.Desc)
			}
			center := bounds.Min.Add(bounds.Max).Div(2)
			return f32.Pt(float32(center.X), float32(center.Y))
		}
		t.Fatalf("control not visible: %q", description)
		return f32.Point{}
	}
	pointerClick := func(pos f32.Point) {
		t.Helper()
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: pos, Buttons: pointer.ButtonPrimary},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
		frame()
		frame()
	}
	frame()
	click("layout:fold:" + localKey)
	if !d.tree.expanded[localKey] || !d.tree.expanded[remoteKey] || d.active != remote {
		t.Fatal("folding a background directory affected the same path on another host")
	}
	for _, key := range []string{localKey, remoteKey} {
		if d.buttons["layout:child:\"example\":\"one\":"+key] == nil || d.buttons["layout:recent:"+key] != nil || d.buttons["layout:forget:"+key] != nil {
			t.Fatalf("missing child or duplicate history for %q", key)
		}
	}
	localTitle := local.endpoint + " · " + local.path + " · 运行中"
	remoteTitle := remote.endpoint + " · " + remote.path + " · 运行中"
	control(remoteTitle, true)
	pointerClick(control(localTitle, false))
	if d.active != local || pending.Err() != nil || !d.sessionRunning(remote) {
		t.Fatal("switching to a running folder interrupted the source activation")
	}
	click("layout:folder-actions:" + localKey)
	click("layout:close:" + localKey)
	if d.busy || d.tree.closing != local {
		t.Fatal("active folder close bypassed confirmation")
	}
	click("workspace:cancel-close")
	if d.tree.closing != nil || local.ctx.Err() != nil || d.busy {
		t.Fatal("cancel closed the running workspace")
	}
	pointerClick(control(remoteTitle, false))
	if d.active != remote || pending.Err() != nil {
		t.Fatal("the running remote workspace could not be restored")
	}
	settings := control("设置", false)
	pointerClick(control("更多操作 "+localTitle, false))
	pointerClick(control("关闭工作区", false))
	if d.tree.closing != local || d.busy || d.active != remote {
		t.Fatal("background close targeted the wrong session or skipped confirmation")
	}
	pointerClick(settings)
	if d.settings || d.tree.closing != local {
		t.Fatal("confirmation did not block the background controls")
	}
	click("workspace:confirm-close:" + localKey)
	completeOperation(t, d)
	frame()
	if d.active != remote || pending.Err() != nil || local.ctx.Err() == nil || d.tree.closing != nil || len(d.openSessions()) != 1 {
		t.Fatal("confirmation did not close just the selected folder")
	}
	if d.buttons["layout:recent:"+localKey] != nil || d.tree.expanded[localKey] {
		t.Fatal("local history leaked into the remote endpoint")
	}
	if !d.activateEndpoint(local.endpoint) {
		t.Fatal("local endpoint unavailable")
	}
	frame()
	click("layout:recent:" + localKey)
	completeOperation(t, d)
	frame()
	if d.active == local || d.client != local.client || d.workspace != local.path || pending.Err() != nil {
		t.Fatal("history did not reopen a fresh local session")
	}
	click("layout:folder-actions:" + localKey)
	click("layout:close:" + localKey)
	completeOperation(t, d)
	frame()
	click("layout:recent-actions:" + localKey)
	click("layout:forget:" + localKey)
	completeOperation(t, d)
	if len(d.recent) != 0 || len(d.openSessions()) != 1 || d.openSessions()[0] != remote || pending.Err() != nil {
		t.Fatal("forget affected another endpoint or kept the history entry")
	}
	frame()
	click("layout:folder-actions:" + remoteKey)
	click("layout:close:" + remoteKey)
	if d.tree.closing != remote {
		t.Fatal("missing confirmation before reconnect")
	}
	replacement := open(remote.endpoint)
	frame()
	if d.tree.closing != nil || replacement == remote || replacement.ctx.Err() != nil || d.busy {
		t.Fatal("confirmation leaked into the replacement session")
	}
}

func TestWorkbenchPanes(t *testing.T) {
	setTestHome(t, t.TempDir())
	theme := material.NewTheme()
	theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	d := &Desktop{Theme: theme, buttons: map[string]*widget.Clickable{}, invalidate: func() {}, endpoint: "本机", workspace: "/a/project", recent: []string{"/b/project", "/a/project", "/b/project"}}
	var main, right image.Point
	pane := func(dst *image.Point) func(C, *Desktop) D {
		return func(g C, d *Desktop) D {
			if g.Constraints.Min != g.Constraints.Max {
				t.Fatalf("pane has loose constraints: %v", g.Constraints)
			}
			*dst = g.Constraints.Min
			return D{Size: *dst}
		}
	}
	shell := LayoutPlugin()
	d.pages = []Page{shell, Settings(), {ID: "apla.workspace", Title: "工作区", Draw: pane(&main)},
		{ID: "apla.plugins", Title: "插件管理", Draw: pane(&main)},
		{ID: "apla.connection", Title: "连接管理", Draw: pane(&main)},
		{ID: "apla.notification", Title: "通知中心", Draw: pane(&right), Side: pane(&right)}}
	var ops op.Ops
	frame := func(size image.Point) {
		ops.Reset()
		main, right = image.Point{}, image.Point{}
		g := C{Ops: &ops, Constraints: layout.Exact(size), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		if got := shell.Draw(g, d).Size; got != size {
			t.Fatalf("workbench %v, expected %v", got, size)
		}
	}
	frame(image.Pt(1280, 614))
	// 1264dp inside the margins, 252dp sidebar, one divider, 18dp insets.
	if main.X != 1264-252-8-36 || right.X != 0 || d.buttons["layout:right"] != nil {
		t.Fatalf("empty right pane consumed space: main %v right %v", main, right)
	}
	d.prefs.HideLeft, d.prefs.HideCenter = true, true
	frame(image.Pt(1280, 614))
	if d.prefs.HideCenter || main.X != 1264-36 {
		t.Fatalf("missing right plugin left no visible pane: main %v", main)
	}
	d.buttons["layout:center"].Click()
	frame(image.Pt(1280, 614))
	if d.prefs.HideCenter {
		t.Fatal("absent right panel counted as a visible pane")
	}
	d.prefs.HideLeft = false
	if err := d.RegisterUI("demo", UIRight, UIItem{ID: "inspector", Title: "Inspector", Draw: pane(&right)}); err != nil {
		t.Fatal(err)
	}
	for _, size := range []image.Point{{X: 920, Y: 530}, {X: 1280, Y: 614}} {
		frame(size)
		if main.X < size.X*45/100 || main.X > size.X*48/100 || right.X < size.X*25/100 || right.X > size.X*27/100 || main.Y <= 0 || right.Y <= 0 {
			t.Fatalf("invalid panel geometry: main %v right %v", main, right)
		}
	}
	size := image.Pt(1280, 614)
	click := func(id string) {
		b := d.buttons["layout:"+id]
		if b == nil {
			t.Fatalf("button not rendered: %s", id)
		}
		b.Click()
		frame(size)
		frame(size)
	}
	// Exercise each single-pane and two-pane arrangement in both directions.
	for _, name := range []string{"center", "right", "left"} {
		for _, other := range []string{"left", "center", "right"} {
			if name != other {
				click(other)
			}
		}
		click(name) // The last visible pane must stay open.
		if d.prefs.HideLeft != (name != "left") || d.prefs.HideCenter != (name != "center") || d.prefs.HideRight != (name != "right") {
			t.Fatalf("incorrect visibility with only %s open: %+v", name, d.prefs)
		}
		if (main.X != 0) != (name == "center") || (right.X != 0) != (name == "right") || name != "left" && main.X+right.X < size.X-60 {
			t.Fatalf("invalid %s pane fill: main %v right %v", name, main, right)
		}
		restored := newDesktop(t.Context(), func() {})
		if restored.prefs.HideLeft != d.prefs.HideLeft || restored.prefs.HideCenter != d.prefs.HideCenter || restored.prefs.HideRight != d.prefs.HideRight {
			t.Fatalf("lost %s visibility on restart", name)
		}
		restored.Close()
		click("apla.settings")
		if !d.settings {
			t.Fatalf("settings inaccessible with only %s open", name)
		}
		d.show("apla.workspace")
		for _, other := range []string{"left", "center", "right"} {
			if name != other {
				click(other)
			}
		}
		if main.X == 0 || right.X == 0 || d.prefs.HideLeft || d.prefs.HideCenter || d.prefs.HideRight {
			t.Fatalf("failed to restore all panes after %s", name)
		}
	}
	click("right")
	if !d.prefs.HideRight || right.X != 0 || main.X < 900 {
		t.Fatalf("sidebar did not collapse: %v %v", main, right)
	}
	click("right")
	current := folderKey(d.endpoint, d.workspace)
	recent := folderKey(d.endpoint, "/b/project")
	if right.X == 0 || d.tree.folders.Position.Count != 3 || !d.tree.expanded[current] {
		t.Fatal("workspace or restored right pane missing")
	}
	for id := range d.buttons {
		if strings.HasPrefix(id, "layout:tab:") || id == "layout:endpoint" || id == "layout:apla.plugins" || id == "layout:apla.connection" || id == "layout:apla.notification" {
			t.Fatalf("unexpected management control %s", id)
		}
	}
	if d.buttons["layout:open"] == nil || d.buttons["layout:recent-actions:"+recent] == nil || d.buttons["layout:forget:"+recent] != nil || d.buttons["layout:folder-actions:"+current] == nil ||
		d.buttons["layout:recent:"+recent] == nil || d.buttons["layout:fold:"+recent] != nil || d.buttons["layout:close:"+recent] != nil {
		t.Fatal("invalid folder controls")
	}
	click("fold:" + current)
	if d.tree.expanded[current] || d.tree.expanded[recent] || d.workspace != "/a/project" {
		t.Fatal("history acted as an open folder")
	}
	d.workspace = "/new" // active, but no longer in history
	frame(size)
	current = folderKey(d.endpoint, d.workspace)
	if d.tree.folders.Position.Count != 4 || !d.tree.expanded[current] {
		t.Fatal("missing newly active folder")
	}
	d.events.buttons = []sidebarItem{{Plugin: "example", ID: "start", Title: "开始"}}
	d.events.providers = []string{"example"}
	d.events.folders = map[string]map[string][]sidebarItem{}
	for _, dir := range []string{"/new", "/b/project"} {
		d.events.folders[dir] = map[string][]sidebarItem{"example": {{ID: "one", Plugin: "example", Title: "会话", Folder: dir}, {Disabled: true, Title: "正在加载…", Folder: dir}}}
	}
	frame(size)
	if d.tree.entries.Position.Count != 1 || d.tree.folders.Position.Count != 6 {
		t.Fatalf("buttons %d and tree %d", d.tree.entries.Position.Count, d.tree.folders.Position.Count)
	}
	children := 0
	for id := range d.buttons {
		if strings.HasPrefix(id, "layout:child:") {
			children++
		}
	}
	if children != 1 {
		t.Fatalf("expected children only for the open folder, got %d", children)
	}
	click("fold:" + current)
	if d.tree.folders.Position.Count != 4 {
		t.Fatal("collapsed children remained visible")
	}
	d.events.active = d.events.folders["/new"]["example"][0]
	d.events.title, d.events.text = "会话", "旧内容"
	d.events.replies = make(chan sidebarReply, 1)
	d.events.activation, d.events.stopActivation = context.WithCancel(t.Context())
	pending := d.events.activation
	browser, cancel := context.WithCancel(t.Context())
	defer cancel()
	click("center")
	d.picker = pickerState{client: new(link.Client), cancel: cancel}
	click("folder:" + current)
	if main.X == 0 || d.prefs.HideCenter {
		t.Fatal("folder selection left the center pane hidden")
	}
	if d.tree.folders.Position.Count != 6 || d.folderItems("/new")[0].Active {
		t.Fatal("folder selection lost cached items or kept active child")
	}
	if pending.Err() != nil || browser.Err() == nil || d.picker.client != nil {
		t.Fatal("root selection should keep the plugin running and close the picker")
	}
	d.events.replies <- sidebarReply{activation: pending, title: "会话", text: "后台完成"}
	d.processSidebar()
	if title, text := d.sidebarResult(); title != "" || text != "" || d.events.text != "后台完成" {
		t.Fatal("hidden activation lost its result or replaced the workspace")
	}
	d.workspace = ""
	d.prefs.HideRight = true
	d.events.active = d.events.buttons[0]
	d.events.title, d.events.text = "插件", "结果"
	frame(size)
	click("workspace-back")
	if title, text := d.sidebarResult(); title != "" || text != "" || d.sidebarButtons()[0].Active {
		t.Fatal("cannot return without a workspace or side panel")
	}
	click("apla.settings")
	if !d.settings {
		t.Fatal("settings did not open")
	}
}

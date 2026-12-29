package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestFolderRegistry(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, server := sidebarClient(t)
	snap := &link.Snapshot{OpenWorkspaces: []string{"/one", "/two"}, Plugins: []link.Plugin{
		{ID: "demo", Enabled: true, Protocol: "jsonrpc"}, {ID: "other", Enabled: true, Protocol: "jsonrpc"},
	}}
	d.attach("本机", client, snap)
	if _, err := d.handleFolder(d.active, "demo", "apla.workspace.clear", json.RawMessage("{}")); err == nil {
		t.Fatal("registration without a directory")
	}
	snap.Workspace = "/one"
	d.apply(snap)
	w := d.active
	second := d.sessionFor(client, "/two")
	call := func(session *workspaceSession, owner, method, params string) {
		t.Helper()
		result, err := d.handleFolder(session, owner, "apla.workspace."+method, json.RawMessage(params))
		if err != nil || string(result) != `{"ok":true}` {
			t.Fatalf("%s(%s): %s %v", method, params, result, err)
		}
	}
	const action = `{"id":"start","title":"运行","method":"run"}`
	call(w, "demo", "registerAction", action)
	call(w, "demo", "registerAction", `{"id":"stop","title":"停止","method":"stop"}`)
	call(w, "other", "registerAction", action)
	call(second, "demo", "registerAction", action)
	call(w, "demo", "registerItem", `{"id":"root","title":"任务"}`)
	call(w, "demo", "registerItem", `{"id":"group","title":"历史","parent":"root","method":"history"}`)
	call(w, "demo", "registerItem", `{"id":"leaf","title":"查看结果","parent":"group","method":"view"}`)
	for _, tc := range []struct{ method, params string }{
		{"registerItem", `{"id":"item","title":"x","folder":"/two"}`},
		{"registerAction", `{"id":"other","title":"x","method":"m","path":"/two"}`},
		{"registerItem", `{"id":"item","title":"x","owner":"other"}`},
		{"registerItem", `{"id":"root","title":"x","parent":"leaf"}`},
		{"registerItem", `{"id":"item","title":"x","parent":"start"}`},
		{"registerItem", `{"id":"item","title":"x","parent":"missing"}`},
		{"registerItem", `{"id":"bad id","title":"x"}`},
		{"registerItem", `{"id":"item","title":" "}`},
		{"registerItem", `{"id":"start","title":"重复"}`},
		{"registerAction", `{"id":"other","title":"x","parent":"root","method":"run"}`},
		{"registerAction", `{"id":"other","title":"x","method":"apla.workspace.clear"}`},
		{"registerAction", `{"id":"other","title":"x","method":"plugin.initialize"}`},
		{"registerAction", `{"id":"other","title":"x"}`},
		{"unregister", `{"id":"root","owner":"demo"}`},
		{"clear", `{"id":"root"}`},
		{"clear", `null`},
	} {
		if _, err := d.handleFolder(w, "demo", "apla.workspace."+tc.method, json.RawMessage(tc.params)); err == nil {
			t.Errorf("accepted %s(%s)", tc.method, tc.params)
		}
	}
	if _, err := d.handleFolder(w, "other", "apla.workspace.registerItem", json.RawMessage(`{"id":"new","title":"x","parent":"root"}`)); err == nil {
		t.Fatal("registered below another plugin's parent")
	}
	frame := func(click string) map[string]bool {
		t.Helper()
		if click != "" {
			workspaceTreeFrame(t, d, click)
		}
		return workspaceTreeFrame(t, d, "")
	}
	key := "folder-actions:" + folderKey(w.endpoint, w.path)
	if visible := frame(""); visible["运行 · demo"] || visible["历史"] || !visible["展开或折叠 任务 · demo"] {
		t.Fatal("folder did not start with closed menu and groups")
	}
	if visible := frame(key); !visible["运行 · demo"] || !visible["停止 · demo"] || !visible["运行 · other"] || d.tree.menu.owner != w || !d.tree.menu.popup.visible {
		t.Fatal("incorrect menu contents or scope")
	}
	if frame(key)["运行 · demo"] {
		t.Fatal("menu remained open")
	}
	root := w.folders.find("demo", "root")
	group := w.folders.find("demo", "group")
	if visible := frame(root.key(w)); !visible["历史"] || visible["查看结果"] {
		t.Fatal("expanding a group should only reveal one level")
	}
	if !frame("toggle:" + group.key(w))["查看结果"] || d.events.activating() {
		t.Fatal("fold arrow activated a command or did not expand")
	}
	call(w, "demo", "registerItem", `{"id":"root","title":"新任务"}`)
	if visible := frame(""); !visible["展开或折叠 新任务 · demo"] || !visible["查看结果"] {
		t.Fatal("updating parent lost descendants or expansion")
	}
	d.buttons["layout:"+root.key(w)].Click()
	call(w, "demo", "registerItem", `{"id":"group","title":"历史","method":"history"}`)
	if visible := frame(""); visible["展开或折叠 新任务 · demo"] || !visible["查看结果"] {
		t.Fatal("empty group remained clickable or the moved subtree collapsed")
	}
	call(w, "demo", "registerItem", `{"id":"group","title":"历史","parent":"root","method":"history"}`)
	if visible := frame(""); !root.expanded || !visible["展开或折叠 新任务 · demo"] || !visible["查看结果"] {
		t.Fatal("restoring a child lost the previous expansion state")
	}
	old := w.folders.find("demo", "leaf")
	d.buttons["layout:"+old.key(w)].Click()
	call(w, "demo", "registerItem", `{"id":"leaf","title":"新结果","parent":"group","method":"open"}`)
	d.activateFolderEntry(w, old)
	if !frame("")["新结果"] || d.events.activating() {
		t.Fatal("stale activation reached updated command")
	}
	if frame(root.key(w))["新结果"] {
		t.Fatal("collapse left a descendant visible")
	}
	call(w, "demo", "unregister", `{"id":"root"}`)
	if len(w.folders.entries) != 3 || group.source != nil {
		t.Fatal("failed recursive removal")
	}
	call(w, "demo", "clear", "{}")
	if len(w.folders.entries) != 1 || len(second.folders.entries) != 1 {
		t.Fatal("clear crossed plugin or directory boundaries")
	}
	frame(key)
	old = w.folders.find("other", "start")
	frame(old.key(w))
	acceptSessionRequest(t, server, "call", w.path)
	pending := d.events.activation
	if pending == nil || d.tree.menu.popup.visible {
		t.Fatal("action without a static sidebar did not start or close the menu")
	}
	snap.Plugins[1].Enabled = false
	d.syncSessionUI(w, snap, false)
	if pending.Err() == nil || len(w.folders.entries) != 0 || d.events.active.Plugin != "" {
		t.Fatal("disabling plugin retained its controls or RPC")
	}
	snap.Plugins[1].Enabled = true
	d.syncSessionUI(w, snap, false)
	call(w, "other", "registerAction", action)
	d.events.replies <- sidebarReply{activation: pending, title: "old", text: "stale"}
	d.processSidebar()
	if d.events.text != "" {
		t.Fatal("an old installation's reply reached the new registration")
	}
	d.activateFolderEntry(w, old)
	if d.events.activating() {
		t.Fatal("activation accepted after disable and re-enable")
	}
	for i := range 64 {
		call(w, "demo", "registerItem", fmt.Sprintf(`{"id":"%d","title":"分组"}`, i))
	}
	if _, err := d.handleFolder(w, "demo", "apla.workspace.registerAction", json.RawMessage(action)); err == nil {
		t.Fatal("exceeded per-plugin limit")
	}
	call(w, "demo", "registerItem", `{"id":"63","title":"已更新"}`)
	d.removeSession(second)
	if len(second.folders.entries) != 0 {
		t.Fatal("removed workspace retained entries")
	}
}

func TestWorkspaceFileManager(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	dir := filepath.Join(t.TempDir(), "Apla 测试 & project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	local, _ := sidebarClient(t)
	remote, _ := sidebarClient(t)
	snap := &link.Snapshot{Workspace: dir, OpenWorkspaces: []string{dir}}
	d.attach("本机", local, snap)
	d.attach(sshPrefix+"test", remote, snap)
	for _, client := range []*link.Client{local, remote} {
		w := d.sessionFor(client, dir)
		key := folderKey(w.endpoint, dir)
		var reveal bool
		for _, action := range d.workspaceActions(C{}, w, key, dir) {
			if action.id == "layout:reveal:"+key && action.run != nil {
				reveal = true
			}
		}
		if reveal != (client == local) {
			t.Fatalf("incorrect reveal action on %q", w.endpoint)
		}
	}
	cmd, err := localFolderCommand(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		want = "/usr/bin/open"
	case "windows":
		want = "explorer.exe"
	}
	if len(cmd.Args) != 2 || cmd.Args[0] != want || cmd.Args[1] != dir {
		t.Fatalf("unexpected command: %q", cmd.Args)
	}
	path := filepath.Join(dir, "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := localFolderCommand(path); err == nil {
		t.Fatal("opened a file as a workspace")
	}
}

func TestWorkspacePopup(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, server := sidebarClient(t)
	d.attach("本机", client, &link.Snapshot{Workspace: "/two", OpenWorkspaces: []string{"/one", "/two"}, Plugins: []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}}, Sidebars: []link.Sidebar{{Plugin: "demo", Folders: true}}})
	w, active := d.sessionFor(client, "/one"), d.active
	d.events.folders[active.path] = map[string][]sidebarItem{"demo": {}}
	rows := []sidebarListItem{{ID: "create", Title: "新建对话", TitleEn: "Create", Placement: "workspaceMenu", Icon: "add"}, {ID: "more", Title: "查看更多对话…"}}
	name := "[置顶] 测试 · 12/13 14:15"
	const copies = `{"id":"identifier","title":"复制会话 ID","copy":"id","icon":"copy"},{"id":"name","title":"复制标题","copy":"title","icon":"copy"}`
	for i := 0; i < 20; i++ {
		rows = append(rows, sidebarListItem{ID: fmt.Sprint(i), Title: fmt.Sprint("会话 ", i), Menu: "custom", Actions: json.RawMessage("[" + copies + "]")})
	}
	rows[2] = sidebarListItem{ID: "0", Title: name, Pinned: true, UpdatedAt: time.Now().UnixMilli(), Menu: "custom", DoubleClick: "modify", Actions: json.RawMessage(`[
		{"id":"modify","title":"重命名","titleEn":"Modify","input":"[置顶] 测试 · 12/13 14:15"},
		{"id":"clear","title":"取消置顶","inlineIcon":"bookmark"},` + copies + `,
		{"id":"remove","title":"删除","confirm":"确认删除？","confirmEn":"Remove?","style":"danger"}]`)}
	w.events.folders[w.path] = map[string][]sidebarItem{}
	w.events.replies <- sidebarReply{plugin: "demo", source: w.events.sources["demo"].ctx, folder: w.path, items: rows}
	d.drainSidebar(&w.events)
	items := d.sessionItems(w)
	chat := &items[2]
	if !chat.Pinned || chat.Title != name || chat.doubleClick == nil || !chat.menu.actions[4].danger {
		t.Fatal("lost structured item metadata", chat)
	}
	d.prefs.Language = "en"
	if d.sidebarItemTitle(items[0]) != "Create" || d.itemActionTitle(chat.doubleClick) != "Modify" {
		t.Fatal("missing plugin translation")
	}
	d.prefs.Language = ""
	k := folderKey(w.endpoint, w.path)
	d.tree.expanded = map[string]bool{k: true}
	var router input.Router
	var ops op.Ops
	size := image.Pt(300, 236)
	frame := func() {
		ops.Reset()
		d.folderTree(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)})
		router.Frame(&ops)
	}
	find := func(title string) image.Rectangle {
		for _, node := range router.AppendSemantics(nil) {
			if node.Desc.Description == title {
				return node.Desc.Bounds
			}
		}
		return image.Rectangle{}
	}
	click := func(title string, button pointer.Buttons) f32.Point {
		t.Helper()
		rect := find(title)
		if rect.Empty() || !rect.In(image.Rectangle{Max: size}) {
			t.Fatalf("%s missing or clipped %v", title, rect)
		}
		center := rect.Min.Add(rect.Max).Div(2)
		pos := f32.Pt(float32(center.X), float32(center.Y))
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: button, Position: pos}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
		frame()
		frame()
		return pos
	}
	press := func(k key.Name) { router.Queue(key.Event{Name: k, State: key.Press}); frame(); frame() }
	frame()
	d.tree.folders.ScrollTo(0)
	frame()
	if !find("新建对话").Empty() || find("查看更多对话…").Empty() || len(d.sessionItems(w)) != len(items) {
		t.Fatal("new chat must only be hidden in the tree")
	}
	// Length is Gio's estimate for a virtualized list, not a scroll offset.
	viewport := func() [3]int { p := d.tree.folders.Position; return [3]int{p.First, p.Offset, p.Count} }
	before := viewport()
	if got := find(chat.Title).Dy(); got != 22 {
		t.Fatalf("chat row height: %d", got)
	}
	if got := find(chat.Title).Min.Y - find("查看更多对话…").Min.Y; got != 22 {
		t.Fatalf("chat row spacing: %d", got)
	}
	hover := func(title string) {
		r := find(title)
		pt := r.Min.Add(r.Max).Div(2)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(pt.X), float32(pt.Y))})
		frame()
		frame()
	}
	hover("本机 · /one")
	if !find("在此新建对话").Empty() || !find("新建对话").Empty() {
		t.Fatal("new chat belongs in the workspace menu only")
	}
	hover(chat.Title)
	if !find("在此新建对话").Empty() || find("取消置顶").Empty() || viewport() != before {
		t.Fatal("chat hover controls or row geometry changed unexpectedly")
	}
	for action, want := range map[string]string{"复制标题": name, "复制会话 ID": chat.ID} {
		click(chat.Title, pointer.ButtonSecondary)
		click(action, pointer.ButtonPrimary)
		if _, text, ok := router.WriteClipboard(); !ok || string(text) != want || d.active != active {
			t.Fatalf("%s got %q, want %q", action, text, want)
		}
	}
	click("查看更多对话…", pointer.ButtonSecondary)
	if !find("复制会话 ID").Empty() {
		t.Fatal("history command exposed a session ID")
	}
	press(key.NameEscape)
	button := d.buttons["layout:child:\"demo\":\"0\":"+k]
	button.Click()
	button.Click()
	frame()
	frame()
	if chat.menu.prompt == nil || chat.menu.prompt.editor.SelectedText() != name {
		t.Fatal("double click did not select the original title")
	}
	press(key.NameEscape)
	pos := click("本机 · /one", pointer.ButtonSecondary)
	if d.tree.menu.owner != w || !d.tree.menu.popup.visible || d.active != active || viewport() != before || find("新建对话").Empty() || d.tree.menu.popup.pos != pos.Round() {
		t.Fatalf("incorrect right-click location, owner or list position: %v %v %v", pos, d.tree.menu.popup.pos, d.tree.folders.Position)
	}
	click("复制路径", pointer.ButtonPrimary)
	if _, text, ok := router.WriteClipboard(); !ok || string(text) != w.path || d.active != active {
		t.Fatalf("wrong clipboard %q", text)
	}
	d.tree.folders.ScrollTo(10)
	frame()
	pos = click("会话 10", pointer.ButtonSecondary)
	if d.active != active || d.tree.menu.owner != w || find("复制标题").Empty() || d.tree.menu.popup.pos != pos.Round() {
		t.Fatalf("incorrect scrolled anchor %v want %v", d.tree.menu.popup.pos, pos)
	}
	if bounds := find("复制会话 ID"); bounds.Min.Y <= int(pos.Y) || bounds.Max.Y > int(pos.Y)+40 || !bounds.In(image.Rectangle{Max: size}) {
		t.Fatalf("scrolled menu painted at %v, pointer %v", bounds, pos)
	}
	press(key.NameEscape)
	if d.tree.menu.popup.visible || d.active != active {
		t.Fatal("escape activated background row")
	}
	click("更多操作 会话 10", pointer.ButtonPrimary)
	d.tree.folders.ScrollTo(0)
	frame()
	if d.tree.menu.trigger != nil {
		t.Fatal("popup outlived its scrolled row")
	}
	for i := range 12 {
		params := fmt.Sprintf(`{"id":"run%d","title":"执行%d","method":"run"}`, i, i)
		if _, err := d.handleFolder(w, "demo", "apla.workspace.registerAction", json.RawMessage(params)); err != nil {
			t.Fatal(err)
		}
	}
	click("更多操作 本机 · /one", pointer.ButtonPrimary)
	press(key.NameUpArrow)
	if find("关闭工作区").Empty() || viewport() != before {
		t.Fatal("navigating long menu changed the underlying list or left selection offscreen")
	}
	press(key.NameDownArrow)
	press(key.NameReturn)
	if d.active != w || d.events.active.ID != "create" || d.events.active.Folder != w.path || d.tree.menu.trigger != nil {
		t.Fatalf("new chat reached wrong workspace: %+v", d.events.active)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for {
		stream, err := server.AcceptStreamWithContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stream.SetDeadline(time.Now().Add(3 * time.Second))
		var req link.Request
		if err := link.Read(stream, &req); err != nil {
			t.Fatal(err)
		}
		stream.Close()
		if req.Op != "call" {
			continue
		}
		var params map[string]string
		if req.Workspace == nil || *req.Workspace != w.path || req.ID != "demo" || req.Method != "sidebar.activate" || json.Unmarshal(req.Params, &params) != nil || !maps.Equal(params, map[string]string{"id": "create", "folder": w.path, "kind": "item"}) {
			t.Fatalf("misrouted chat %+v", req)
		}
		break
	}
}

func TestFolderItemActionValidation(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, _ := sidebarClient(t)
	d.attach("本机", client, &link.Snapshot{Workspace: "/one", OpenWorkspaces: []string{"/one"},
		Plugins:  []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}},
		Sidebars: []link.Sidebar{{Plugin: "demo", Folders: true}}})
	const action = `{"id":"delete","title":"删除","confirm":"确定？"}`
	const prefix = `{"id":"one","title":"测试","method":"run","actions":`
	for _, raw := range []string{
		"null", "{}", "[null]", `[{"title":"x"}]`, `[{"id":"x y","title":"x"}]`,
		`[{"id":"x","title":" "}]`,
		`[{"id":"x","title":"x","method":"run"}]`,
		`[{"id":"x","title":"x","folder":"/two"}]`,
		`[{"id":"x","title":"x","input":null}]`,
		`[{"id":"x","title":"x","input":"a\nb"}]`,
		`[{"id":"x","title":"x","confirm":" "}]`,
		`[{"id":"x","title":"x","confirm":"sure","confirm":null}]`,
		`[{"id":"x","title":"x","confirm":false}]`,
		`[{"id":"x","title":"x","confirmEn":"missing original"}]`,
		`[{"id":"x","title":"x","copy":"other"}]`,
		`[{"id":"x","title":"x","copy":""}]`,
		`[{"id":"x","title":"x","copy":"id","confirm":"sure?"}]`,
		`[{"id":"x","title":"x","input":"value","inlineIcon":"edit"}]`,
		`[{"id":"x","title":"x","inlineIcon":"add"},{"id":"y","title":"y","inlineIcon":"delete"}]`,
		`[{"id":"x","title":"x","titleEn":"A"},{"id":"y","title":"A"}]`,
		"[" + action + `,{"id":"delete","title":"置顶"}]`,
		"[" + action + `,{"id":"pin","title":" 删除 "}]`,
	} {
		if _, err := d.handleFolder(d.active, "demo", "apla.workspace.registerItem", json.RawMessage(prefix+raw+"}")); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for method, raw := range map[string]string{
		"registerItem":   `{"id":"one","title":"测试","actions":[` + action + `]}`,
		"registerAction": prefix + "[" + action + "]}",
	} {
		if _, err := d.handleFolder(d.active, "demo", "apla.workspace."+method, json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s %s", method, raw)
		}
	}
	w := d.active
	d.events.folders[w.path] = map[string][]sidebarItem{}
	d.events.replies <- sidebarReply{source: d.events.sources["demo"].ctx, plugin: "demo", folder: w.path, items: []sidebarListItem{
		{ID: "same", Title: "会话", Actions: json.RawMessage("[" + action + "]")},
		{ID: "same", Title: "重名"},
		{ID: "broken", Title: "无效", Actions: json.RawMessage(`[{"id":"delete","title":"删除","confirm":null}]`)},
	}}
	d.processSidebar()
	if rows := d.sessionItems(w); len(rows) != 2 || rows[0].menu != nil || rows[1].menu != nil || d.unread() == 0 {
		t.Fatal("invalid menus exposed commands or removed legacy rows")
	}
}

func TestFolderItemActions(t *testing.T) {
	setTestHome(t, t.TempDir())
	client, server := sidebarClient(t)
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	snap := &link.Snapshot{Workspace: "/two", OpenWorkspaces: []string{"/one", "/two"},
		Plugins:  []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}},
		Sidebars: []link.Sidebar{{Plugin: "demo", Folders: true}}}
	d.attach("本机", client, snap)
	w, current := d.sessionFor(client, "/one"), d.active
	d.tree.expanded = map[string]bool{folderKey(w.endpoint, w.path): true}
	d.events.folders[current.path] = map[string][]sidebarItem{"demo": {{ID: "one", Title: "另一目录"}}}
	d.tool, d.rightPanel, d.bottomPanel = "editor", "preview", "terminal"
	w.events.active, w.events.text = sidebarItem{Plugin: "demo", ID: "old"}, "原结果"

	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		d.folderTree(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(180, 600))})
		router.Frame(&ops)
	}
	click := func(name string) {
		t.Helper()
		var visible []string
		for _, n := range router.AppendSemantics(nil) {
			visible = append(visible, n.Desc.Description)
			if n.Desc.Description != name {
				continue
			}
			b := n.Desc.Bounds
			if b.Empty() || !b.In(image.Rect(0, 0, 180, 600)) {
				t.Fatalf("%s outside tree: %v", name, b)
			}
			center := b.Min.Add(b.Max).Div(2)
			pos := f32.Pt(float32(center.X), float32(center.Y))
			router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
			frame()
			frame()
			return
		}
		t.Fatalf("missing %q in %v", name, visible)
	}
	press := func(name key.Name) {
		router.Queue(key.Event{Name: name, State: key.Press})
		frame()
		frame()
	}
	reply := func(method string, params map[string]string, response link.Reply) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		stream, err := server.AcceptStreamWithContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		stream.SetDeadline(time.Now().Add(4 * time.Second))
		var req link.Request
		var got map[string]string
		if link.Read(stream, &req) != nil || req.ID != "demo" || req.Method != method || req.Workspace == nil || *req.Workspace != w.path || json.Unmarshal(req.Params, &got) != nil || !maps.Equal(got, params) {
			t.Fatalf("unexpected RPC %+v %v, want %s %v", req, got, method, params)
		}
		if err := link.Write(stream, response); err != nil {
			t.Fatal(err)
		}
		for len(d.eventsFor(w).replies) == 0 {
			select {
			case <-wake:
			case <-ctx.Done():
				t.Fatal("missing reply")
			}
		}
		d.processSidebar()
	}
	const actions = `[{"id":"pin","title":"置顶"},{"id":"rename","title":"重命名","input":"当前标题"},{"id":"delete","title":"删除","confirm":"确定删除当前会话？"}]`
	const item = `{"id":"one","title":"当前标题","actions":` + actions + `}`
	load := func() sidebarItem {
		t.Helper()
		frame()
		reply("sidebar.items", map[string]string{"folder": w.path}, link.Reply{Result: json.RawMessage(`{"items":[` + item + `]}`)})
		frame()
		return d.sessionItems(w)[0]
	}
	check := func() {
		t.Helper()
		if d.active != current || d.tool != "editor" || d.rightPanel != "preview" || d.bottomPanel != "terminal" || w.events.text != "原结果" || w.events.active.ID != "old" || d.events.folders[current.path]["demo"][0].Title != "另一目录" {
			t.Fatal("operation replaced editor, panel, selection or another workspace's cache")
		}
	}
	first := load()
	const more = "更多操作 当前标题"
	click(more)
	click("删除")
	if first.menu.prompt == nil || first.menu.prompt.action.confirm != "确定删除当前会话？" || d.sidebarRunning(w) {
		t.Fatal("delete did not wait for confirmation")
	}
	click("取消")
	click(more)
	click("重命名")
	p := first.menu.prompt
	if p == nil || !p.editor.SingleLine || !router.Source().Focused(&p.editor) || p.editor.SelectedText() != "当前标题" {
		t.Fatal("editor not focused or preselected")
	}
	press(key.NameEscape)
	if first.menu.prompt != nil || d.sidebarRunning(w) {
		t.Fatal("cancel dispatched action or left editor open")
	}
	click(more)
	click("重命名")
	router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 4}, Text: "新标题"})
	frame()
	press(key.NameReturn)
	params := map[string]string{"kind": "item", "folder": w.path, "id": "one", "action": "rename", "value": "新标题"}
	reply("sidebar.activate", params, link.Reply{Error: "标题重名"})
	if n := d.notices.history; len(n) == 0 || !n[len(n)-1].failed || !strings.Contains(n[len(n)-1].message, "标题重名") || d.sessionItems(w)[0].menu != first.menu {
		t.Fatal("rename error lost or refreshed list")
	}
	check()
	click(more)
	click("删除")
	click("确认")
	delete(params, "value")
	params["action"] = "delete"
	reply("sidebar.activate", params, link.Reply{Result: json.RawMessage(`{"title":"会话","text":"已删除"}`)})
	if _, ok := w.events.folders[w.path]["demo"]; ok {
		t.Fatal("success failed to invalidate item list")
	}
	fresh := load()
	d.runItemAction(w, first, &first.menu.actions[0], "")
	d.runItemAction(current, fresh, &fresh.menu.actions[0], "")
	if d.sidebarRunning(current) || d.sidebarRunning(w) {
		t.Fatal("stale or foreign item accepted")
	}
	click(more)
	click("置顶")
	params["action"] = "pin"
	reply("sidebar.activate", params, link.Reply{Result: json.RawMessage("{}")})
	load()
	check()

	register := func() sidebarItem {
		t.Helper()
		_, err := d.handleFolder(w, "demo", "apla.workspace.registerItem", json.RawMessage(`{"id":"one","title":"注册项","method":"chat.edit","actions":[{"id":"edit","title":"编辑","input":"","confirm":"保存修改？"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		frame()
		return w.folders.find("demo", "one").sidebarItem(w)
	}
	old := register()
	click("更多操作 注册项")
	click("编辑")
	press(key.NameReturn)
	if d.sidebarRunning(w) || old.menu.prompt == nil {
		t.Fatal("enter bypassed explicit confirmation")
	}
	old.menu.prompt.submit.Click()
	register()
	d.runItemAction(w, old, &old.menu.actions[0], "stale")
	if d.sidebarRunning(w) {
		t.Fatal("queued click followed a new registration")
	}
	click("更多操作 注册项")
	click("编辑")
	click("确认")
	params["action"], params["value"] = "edit", ""
	reply("chat.edit", params, link.Reply{Result: json.RawMessage("{}")})
	check()
	load()
	snap.Workspace = w.path
	d.apply(snap)
	frame()
	click("当前标题")
	delete(params, "action")
	delete(params, "value")
	reply("sidebar.activate", params, link.Reply{Result: json.RawMessage("{}")})
	if d.active != w || d.events.active.ID != "one" || d.events.active.registered != nil {
		t.Fatal("ordinary click failed to activate the list item")
	}
}

func TestRefreshWorkspaceItems(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, _ := sidebarClient(t)
	d.attach("本机", client, &link.Snapshot{Workspace: "/one", OpenWorkspaces: []string{"/one", "/two"}, Plugins: []link.Plugin{{ID: "chat", Enabled: true, Protocol: "jsonrpc"}, {ID: "tools", Enabled: true, Protocol: "jsonrpc"}}, Sidebars: []link.Sidebar{{Plugin: "chat", Folders: true}, {Plugin: "tools", Folders: true}}})
	for _, path := range []string{"/one", "/two"} {
		e := d.eventsFor(d.sessionFor(client, path))
		e.folders[path] = map[string][]sidebarItem{"chat": {{ID: "old"}}, "tools": {{ID: "tool"}}}
	}
	w := d.active
	source := d.events.sources["chat"]
	const method = "apla.workspace.refreshItems"
	if _, err := d.handleFolder(w, "chat", method, json.RawMessage(`{"folder":"/two"}`)); err == nil {
		t.Fatal("accepted a caller-specified path")
	}
	source.loading[w.path] = true
	if _, err := d.handleFolder(w, "chat", method, json.RawMessage("{}")); err != nil {
		t.Fatal(err)
	}
	d.events.replies <- sidebarReply{plugin: "chat", folder: w.path, source: source.ctx, items: []sidebarListItem{{ID: "stale", Title: "stale"}}}
	d.processSidebar()
	if _, cached := d.events.folders[w.path]["chat"]; cached || source.loading[w.path] || source.stale {
		t.Fatal("stale reply populated cache or blocked refresh")
	}
	if len(d.events.folders[w.path]["tools"]) != 1 || len(d.sessionFor(client, "/two").events.folders["/two"]["chat"]) != 1 {
		t.Fatal("refresh crossed plugin or workspace boundary")
	}
	background := d.sessionFor(client, "/two")
	key := folderKey(background.endpoint, background.path)
	workspaceTreeFrame(t, d, "")
	workspaceTreeFrame(t, d, "folder-actions:"+key)
	workspaceTreeFrame(t, d, "refresh:"+key)
	if d.active != w || len(d.events.folders[w.path]["tools"]) != 1 || d.tree.expanded[key] || len(background.events.folders[background.path]) != 0 || !background.events.sources["chat"].loading[background.path] || !background.events.sources["tools"].loading[background.path] {
		t.Fatal("refresh did not reload just the collapsed background directory")
	}
}

func TestFolderCallbacks(t *testing.T) {
	setTestHome(t, t.TempDir())
	client, server := sidebarClient(t)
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
		deadline := time.After(4 * time.Second)
		for !done() {
			select {
			case <-wake:
				d.ProcessHostCalls()
				d.processSidebar()
			case <-deadline:
				t.Fatal("folder callback stalled")
			}
		}
	}
	const path = "/work/project"
	request := func(method, kind, id string) net.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		stream, err := server.AcceptStreamWithContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stream.Close() })
		stream.SetDeadline(time.Now().Add(4 * time.Second))
		var req link.Request
		var params map[string]string
		if link.Read(stream, &req) != nil || req.ID != "demo" || req.Method != method || req.Workspace == nil || *req.Workspace != path ||
			json.Unmarshal(req.Params, &params) != nil || params["folder"] != path || params["kind"] != kind || params["id"] != id {
			t.Fatalf("unexpected request %+v, %v", req, params)
		}
		return stream
	}
	callback := func(stream net.Conn, method, params string) {
		t.Helper()
		cb := &link.Request{Version: link.Version, Op: "host.call", ID: "demo", Method: method, Params: json.RawMessage(params)}
		if err := link.Write(stream, link.Reply{Callback: cb}); err != nil {
			t.Fatal(err)
		}
		var reply link.Reply
		read := make(chan error, 1)
		go func() { read <- link.Read(stream, &reply); d.invalidate() }()
		await(func() bool {
			select {
			case err := <-read:
				if err != nil || reply.Error != "" {
					t.Fatalf("%s callback: %v %s", method, err, reply.Error)
				}
				return true
			default:
				return false
			}
		})
	}
	snapshot := &link.Snapshot{Workspace: path, OpenWorkspaces: []string{path}, Plugins: []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}}, Sidebars: []link.Sidebar{{Plugin: "demo", Folders: true}}}
	d.attach(sshPrefix+"server", client, snapshot)
	remote := d.active
	workspaceTreeFrame(t, d, "")
	items := request("sidebar.items", "", "")
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: path, OpenWorkspaces: []string{path}, Plugins: snapshot.Plugins})
	local := d.active
	callback(items, "apla.workspace.registerAction", `{"id":"new","title":"新建","method":"create"}`)
	callback(items, "apla.workspace.registerItem", `{"id":"one","title":"远程会话","method":"open"}`)
	if err := link.Write(items, link.Reply{Result: json.RawMessage(`{"items":[{"id":"one","title":"旧会话"}]}`)}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { return len(remote.events.folders[path]) == 1 })
	if len(local.folders.entries) != 0 || len(remote.folders.entries) != 2 || d.active != local {
		t.Fatal("late registrations crossed hosts")
	}
	visible := workspaceTreeFrame(t, d, "")
	if !visible["远程会话 · demo"] || !visible["旧会话"] {
		t.Fatal("legacy and registered rows did not coexist")
	}
	workspaceTreeFrame(t, d, remote.folders.find("demo", "one").key(remote))
	open := request("open", "item", "one")
	if d.active != remote || d.folderItems(path)[0].Active {
		t.Fatal("click selected the wrong workspace or legacy item")
	}
	pending := d.events.activation
	d.returnToWorkspace()
	d.focusSession(local)
	callback(open, "apla.workspace.registerItem", `{"id":"group","title":"分组"}`)
	callback(open, "apla.workspace.registerItem", `{"id":"one","title":"已移动","parent":"group","method":"open"}`)
	if err := link.Write(open, link.Reply{Result: json.RawMessage(`{"text":"原结果"}`)}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { return !d.sidebarRunning(remote) })
	if d.active != local || remote.events.active.Plugin != "" || remote.events.text != "原结果" {
		t.Fatal("moving the item dropped its hidden result or stole focus")
	}
	one := remote.folders.find("demo", "one")
	d.activateFolderEntry(remote, one)
	if title, text := d.sidebarResult(); title != "已移动" || text != "原结果" || d.events.activation != pending {
		t.Fatal("reopening the hidden item should restore its result without another call")
	}
	d.activateFolderEntry(remote, one)
	open = request("open", "item", "one")
	callback(open, "apla.workspace.registerItem", `{"id":"one","title":"新入口","method":"view"}`)
	if err := link.Write(open, link.Reply{Result: json.RawMessage(`{"text":"旧方法的结果"}`)}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { return !d.sidebarRunning(remote) })
	if d.events.text != "" || d.events.active.Plugin != "" {
		t.Fatal("changed method accepted the previous activation's reply")
	}
	d.activateFolderEntry(remote, remote.folders.find("demo", "one"))
	open = request("view", "item", "one")
	d.focusSession(local)
	callback(open, "apla.workspace.unregister", `{"id":"one"}`)
	callback(open, "apla.workspace.registerItem", `{"id":"two","title":"第二项","method":"open"}`)
	if err := link.Write(open, link.Reply{Result: json.RawMessage(`{"text":"stale"}`)}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { return !d.sidebarRunning(remote) })
	if remote.events.text != "" || remote.folders.find("demo", "two") == nil || d.active != local {
		t.Fatal("self-removing RPC lost a callback or restored a stale result")
	}
	workspaceTreeFrame(t, d, "")
	workspaceTreeFrame(t, d, "folder-actions:"+folderKey(remote.endpoint, path))
	workspaceTreeFrame(t, d, "")
	workspaceTreeFrame(t, d, remote.folders.find("demo", "new").key(remote))
	create := request("create", "action", "new")
	callback(create, "apla.layout.registerPage", `{"id":"detail","title":"详情","entry":"detail.js","source":"export default {}","open":true}`)
	if err := link.Write(create, link.Reply{Result: json.RawMessage(`{"title":"会话","text":"完成"}`)}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { return !d.sidebarRunning(remote) })
	if title, text := d.sidebarResult(); title != "会话" || text != "完成" || len(d.folderItems(path)) != 1 {
		t.Fatal("incorrect action result or missing legacy item")
	}
	key := uiKey(remote, "demo", "detail")
	if entry := d.uiEntry(key); d.tool != key || entry == nil || entry.page == nil || entry.page.session != remote {
		t.Fatal("action failed to open a Vue page in its own session")
	}
	d.returnToWorkspace()
	d.activateFolderEntry(remote, remote.folders.find("demo", "new"))
	create = request("create", "action", "new")
	callback(create, "apla.workspace.registerAction", `{"id":"new","title":"再次新建","method":"create"}`)
	if err := link.Write(create, link.Reply{Result: json.RawMessage(`{"title":"新会话","text":"第二次"}`)}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { return !d.sidebarRunning(remote) })
	if title, text := d.sidebarResult(); title != "新会话" || text != "第二次" {
		t.Fatal("repeating a renamed action did not show its latest result")
	}
}

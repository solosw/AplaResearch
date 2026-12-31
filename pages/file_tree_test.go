package pages

import (
	"context"
	"encoding/json"
	"image"
	"slices"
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
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func TestFileTreeSetiIcons(t *testing.T) {
	d := &Desktop{colors: basePalette("vs-dark")}
	for name, key := range map[string]string{
		"main.GO": ".go", "go.mod": ".go", "types.d.ts": ".ts", "App.Vue": ".vue",
		".gitignore": ".gitignore", "notes.md": ".md", "package.json": ".json",
	} {
		n := fileNode{treeEntry: treeEntry{Name: name}}
		icon, dark := n.icon(d, d.colors.Muted)
		want := setiIcons[key]
		if icon == nil || icon != want.icon || dark != rgb(want.dark) {
			t.Errorf("wrong icon for %s", name)
		}
		d.colors.Surface = rgb(0xffffff)
		if lightIcon, light := n.icon(d, d.colors.Muted); lightIcon != icon || light != rgb(want.light) {
			t.Errorf("wrong light icon for %s", name)
		}
		d.colors.Surface = rgb(0)
	}
	unknown := fileNode{treeEntry: treeEntry{Name: "project.go.bak"}}
	if icon, _ := unknown.icon(d, d.colors.Muted); icon != treeFileIcon {
		t.Error("unexpected icon for unknown extension")
	}
	folder := fileNode{treeEntry: treeEntry{Name: "src.ts", Dir: true}}
	if icon, _ := folder.icon(d, d.colors.Muted); icon != folderIcon {
		t.Error("folder rendered as source file")
	}
}

func TestFileTreeReconcile(t *testing.T) {
	root := &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
	tr := fileTree{root: root, selected: root}
	entries := []treeEntry{{"src", true}, {"src2", true}, {"main.go", false}}
	tr.replace(root, entries)
	src, other := root.children[0], root.children[1]
	src.expanded = true
	tr.replace(src, []treeEntry{{"子目录", true}})
	sub := src.children[0]
	sub.expanded = true
	tr.replace(sub, []treeEntry{{"文件.go", false}})
	file := sub.children[0]
	if root.rel() != "" || file.directory() != sub || sub.directory() != sub || file.rel() != "src/子目录/文件.go" {
		t.Fatal("wrong workspace-relative path or creation directory")
	}
	if got := tr.rows(); !slices.Equal(got, []*fileNode{src, sub, file, other, root.children[2]}) {
		t.Fatal("wrong visible order")
	}
	tr.selectNode(&codePage{}, src)
	if len(tr.rows()) != 3 || !sub.expanded || tr.selected != src {
		t.Fatal("folding lost state")
	}
	tr.replace(root, entries)
	if src.expanded || src != root.children[0] || sub != src.children[0] {
		t.Fatal("refresh lost folded branch")
	}
	src.expanded = true
	src.Name = "renamed"
	tr.selected = file
	tr.replace(root, []treeEntry{{"renamed", true}, {"src2", true}})
	if tr.selected != file || file.rel() != "renamed/子目录/文件.go" || len(tr.rows()) != 4 {
		t.Fatal("rename lost descendants")
	}
	tr.replace(src, []treeEntry{{"子目录", false}})
	if tr.selected != src || len(tr.rows()) != 3 || src.children[0].expanded {
		t.Fatal("type change left stale descendants")
	}
	tr.replace(root, entries[1:])
	if tr.selected != root || root.children[0] != other {
		t.Fatal("removed branch affected sibling or left dangling selection")
	}
}

func TestFileTreeSyncExpanded(t *testing.T) {
	root := &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
	tr := fileTree{root: root, selected: root}
	tr.replace(root, []treeEntry{{"src", true}, {"folded", true}, {"gone", true}})
	src := root.children[0]
	src.expanded, root.children[2].expanded = true, true
	tr.replace(src, []treeEntry{{"nested", true}})
	src.children[0].expanded = true
	var pending func(string, string)
	request := func(method string, params, result any, done func()) bool {
		if method != "list" || pending != nil {
			t.Fatalf("unexpected or concurrent request %s", method)
		}
		pending = func(want, response string) {
			t.Helper()
			pending = nil
			if got := params.(map[string]string)["path"]; got != want {
				t.Fatalf("listed %q, want %q", got, want)
			}
			if err := json.Unmarshal([]byte(response), result); err != nil {
				t.Fatal(err)
			}
			done()
		}
		return true
	}
	tr.syncDirs(request, []*fileNode{root})
	pending("", `{"entries":[{"name":"src","dir":true},{"name":"folded","dir":true},{"name":"new","dir":true}]}`)
	pending("src", `{"entries":[{"name":"nested","dir":true}]}`)
	pending("src/nested", `{"entries":[{"name":"test.go","dir":false}]}`)
	if pending != nil || tr.rows()[2].rel() != "src/nested/test.go" {
		t.Fatal("refresh traversed a closed or removed branch, or missed an expanded one")
	}
}

func fileTreeProvider(t *testing.T) (*codePage, func(string, string, string, chan func())) {
	t.Helper()
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	t.Cleanup(d.Close)
	client, server := sidebarClient(t)
	d.attach("本机", client, &link.Snapshot{Workspace: t.TempDir(), Plugins: []link.Plugin{
		{ID: "reader", Name: "Reader", Version: "3", Editor: true, Enabled: true, Protocol: "jsonrpc"},
	}})
	w := d.active
	entry := findUI(w.ui, uiKey(w, "reader", "reader"))
	d.openUI(entry)
	p := newCodePage(d, entry.page, entry.key)
	entry.page.editor = p
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	reply := func(method, params, response string, completed chan func()) {
		t.Helper()
		stream, err := server.AcceptStreamWithContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		var req link.Request
		if err := link.Read(stream, &req); err != nil || req.ID != "reader" || req.Method != "reader."+method || req.PluginVersion != "3" || req.Workspace == nil || *req.Workspace != w.path || string(req.Params) != params {
			t.Fatalf("unexpected editor request %+v params=%s, err=%v", req, req.Params, err)
		}
		if err := link.Write(stream, link.Reply{Result: json.RawMessage(response)}); err != nil {
			t.Fatal(err)
		}
		select {
		case done := <-completed:
			done()
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	return p, reply
}

func TestFileTreeDragMove(t *testing.T) {
	p, reply := fileTreeProvider(t)
	d, tree := p.d, &p.tree
	tree.refresh(p)
	reply("list", `{"path":""}`, `{"entries":[{"name":"src","dir":true},{"name":"out","dir":true},{"name":"a.md"}],"upload":true}`, p.completed)
	src, out, file := tree.rows()[0], tree.rows()[1], tree.rows()[2]
	tree.clipboard, tree.cut = out, true
	p.openFile("a.md", 0, 0)
	reply("read", `{"path":"a.md"}`, `{"text":"hello","revision":"1"}`, p.completed)
	var ops op.Ops
	var router input.Router
	draw := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(image.Pt(2800, 1400))})
		router.Frame(&ops)
	}
	drag := func(from, to string) {
		t.Helper()
		draw()
		var start, end, area image.Rectangle
		for _, item := range router.AppendSemantics(nil) {
			if item.Desc.Label == treeDragLabel {
				area = item.Desc.Bounds
			}
		}
		for _, item := range router.AppendSemantics(nil) {
			if !item.Desc.Bounds.In(area) {
				continue
			}
			switch item.Desc.Description {
			case from:
				start = item.Desc.Bounds
			case to:
				end = item.Desc.Bounds
			}
		}
		if to == "" {
			end = image.Rect(area.Min.X+4, area.Max.Y-36, area.Max.X-4, area.Max.Y-4)
		}
		if start.Empty() || end.Empty() {
			t.Fatalf("missing rows for %s -> %s in %v, got %v and %v", from, to, area, start, end)
		}
		send := func(kind pointer.Kind, bounds image.Rectangle, buttons pointer.Buttons) {
			pt := bounds.Min.Add(bounds.Max).Div(2)
			router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(float32(pt.X), float32(pt.Y)), Buttons: buttons})
			draw()
		}
		send(pointer.Press, start, pointer.ButtonPrimary)
		send(pointer.Move, end, pointer.ButtonPrimary)
		send(pointer.Release, end, 0)
	}
	drag("a.md", "src")
	reply("paste", `{"cut":true,"destination":"src","path":"a.md"}`, `{"path":"src/a.md"}`, p.completed)
	reply("list", `{"path":"src"}`, `{"entries":[{"name":"a.md"}]}`, p.completed)
	if p.activePath() != "src/a.md" || tree.selected != file || !src.expanded || tree.clipboard != out || !tree.cut || !tree.upload {
		t.Fatal("move lost the document, selection, clipboard or root capabilities")
	}
	drag("src", "out")
	reply("paste", `{"cut":true,"destination":"out","path":"src"}`, `{"path":"out/src"}`, p.completed)
	reply("list", `{"path":"out"}`, `{"entries":[{"name":"src","dir":true}]}`, p.completed)
	if p.activePath() != "out/src/a.md" || tree.selected != src {
		t.Fatal("moving a folder lost the open document")
	}
	drag("out", "out/src")
	if p.busy || d.drag.pending != nil {
		t.Fatal("moved a folder into its own child")
	}
	drag("out/src/a.md", "")
	reply("paste", `{"cut":true,"destination":"","path":"out/src/a.md"}`, `{"path":"a.md"}`, p.completed)
	reply("list", `{"path":""}`, `{"entries":[{"name":"out","dir":true},{"name":"a.md"}],"upload":true}`, p.completed)
	if p.activePath() != "a.md" || tree.selected != file {
		t.Fatal("blank area did not move file back to the root")
	}
	p.active.ed.SetText("unsaved")
	tree.paste(p, src, file)
	if p.busy || p.message == "" || file.parent != tree.root {
		t.Fatal("move did not guard unsaved document")
	}
}

func TestFileTreeMenuCapabilities(t *testing.T) {
	p, reply := fileTreeProvider(t)
	p.tree.refresh(p)
	reply("list", `{"path":""}`, `{"entries":[{"name":"a.txt"}],"upload":true}`, p.completed)
	has := func(id string) bool {
		return slices.ContainsFunc(p.tree.actions(C{}, p.d, p), func(a contextAction) bool { return a.id == p.prefix+"tree:"+id && a.run != nil })
	}
	if !has("upload") || !has("reveal") || has("external") {
		t.Fatal("missing local folder actions")
	}
	p.tree.selected = p.tree.rows()[0]
	if has("upload") || !has("reveal") || !has("external") {
		t.Fatal("missing file actions")
	}
	p.page.session.endpoint = sshPrefix + "host"
	if has("reveal") || !has("external") {
		t.Fatal("remote path must not be revealed locally")
	}
	p.tree.selected = p.tree.root
	if !has("upload") {
		t.Fatal("missing remote upload action")
	}
	p.tree.upload = false
	if has("upload") {
		t.Fatal("upload offered by a legacy editor")
	}
}

func TestFileTreeRevealDirectory(t *testing.T) {
	p, reply := fileTreeProvider(t)
	tr := &p.tree
	doc := &codeDocument{name: "draft.txt", focus: true, dirty: true}
	p.active, p.docs, p.hidden = doc, []*codeDocument{doc}, true
	tr.mode, tr.focus, tr.menu.visible, p.editMenu.visible = "search", true, true, true
	const root = `{"entries":[{"name":"other","dir":true},{"name":"src","dir":true}]}`
	tr.revealDirectory(p, "src/子 目录")
	if p.hidden || doc.focus || tr.focus || tr.mode != "" || tr.menu.visible || p.editMenu.visible {
		t.Fatal("tree hidden or still in search mode")
	}
	reply("list", `{"path":""}`, root, p.completed)
	reply("list", `{"path":"src"}`, `{"entries":[{"name":"子 目录","dir":true}]}`, p.completed)
	reply("list", `{"path":"src/子 目录"}`, `{"entries":[{"name":"main.go"}]}`, p.completed)
	if p.busy || p.message != "" || tr.selected.rel() != "src/子 目录" || tr.list.Position.First != 2 || len(tr.rows()) != 4 || tr.rows()[3].rel() != "src/子 目录/main.go" {
		t.Fatalf("target not expanded and visible: %q, %+v, %s", tr.selected.rel(), tr.list.Position, p.message)
	}
	if p.active != doc || len(p.docs) != 1 || p.docs[0] != doc || !doc.dirty {
		t.Fatal("directory jump disturbed the open draft")
	}
	other := tr.root.children[0]
	other.expanded, tr.clipboard, tr.root.expanded = true, other, false
	tr.revealDirectory(p, "src/子 目录")
	reply("list", `{"path":""}`, root, p.completed)
	reply("list", `{"path":"src"}`, `{"entries":[{"name":"子 目录"}]}`, p.completed)
	if p.busy || p.message == "" || tr.selected.rel() != "src" || tr.clipboard != other || !other.expanded || !tr.root.expanded {
		t.Fatal("stale directory treated as a valid path or unrelated state lost")
	}
	tr.revealDirectory(p, "")
	reply("list", `{"path":""}`, root, p.completed)
	if p.busy || p.message != "" || tr.selected != tr.root || tr.list.Position.First != 0 {
		t.Fatal("failed to reveal workspace root")
	}
	tr.revealDirectory(p, "../outside")
	if p.message == "" || p.busy {
		t.Fatal("accepted invalid path")
	}
	tr.begin("folder")
	tr.name.SetText("draft")
	p.message = ""
	tr.revealDirectory(p, "src")
	if p.message == "" || p.busy || tr.mode != "folder" || tr.name.Text() != "draft" {
		t.Fatal("directory jump interrupted pending folder creation")
	}
}

func TestFileTreeDecorations(t *testing.T) {
	p, reply := fileTreeProvider(t)
	d, tr := p.d, &p.tree
	tr.refresh(p)
	reply("list", `{"path":""}`, `{"entries":[{"name":"src","dir":true},{"name":"skip"},{"name":"other"}],"changes":true,"decorations":{"src":{"tone":"modified","badge":"M"},"skip":{"tone":"ignored","badge":"!"},"other":{"tone":"surprise","badge":"M"},"../outside":{"tone":"added"}}}`, p.completed)
	root := tr.root
	src, skip, other := root.children[0], root.children[1], root.children[2]
	if len(root.children) != 3 || src.decoration != (treeDecoration{"modified", "M"}) || other.decoration != (treeDecoration{}) || tr.canOpenChanges(skip) || tr.canOpenChanges(src) || tr.canOpenChanges(other) {
		t.Fatal("invalid marks or pending actions")
	}
	tr.selectNode(p, src)
	reply("list", `{"path":"src"}`, `{"entries":[{"name":"a"}],"decorations":{"a":{"tone":"added","badge":"unsafe"}}}`, p.completed)
	a := src.children[0]
	tr.selected, tr.clipboard, tr.cut = a, a, true
	if a.decoration != (treeDecoration{"added", ""}) || !tr.canOpenChanges(a) {
		t.Fatal("bad badge or missing action on a decorated file")
	}
	var router input.Router
	var ops op.Ops
	draw := func() {
		ops.Reset()
		tr.draw(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(155, 410))}, d, p)
		router.Frame(&ops)
	}
	draw()
	bounds := make(map[string]image.Rectangle)
	for _, n := range router.AppendSemantics(nil) {
		bounds[n.Desc.Description] = n.Desc.Bounds
	}
	if b := bounds["文件变更"]; b.Empty() || b.Max.X > bounds["文件树菜单"].Min.X || b.Min.X < bounds[strings.ReplaceAll(p.root, "\\", "/")].Max.X {
		t.Fatalf("missing or clipped changes button: %v", b)
	}
	d.buttons[p.prefix+"tree:changes"].Click()
	draw()
	reply("openChanges", `{"path":""}`, "{}", p.completed)
	rightClickTree(t, &router, draw, "src/a")
	if !tr.menu.visible || d.buttons[p.prefix+"tree:viewChanges"] == nil {
		t.Fatal("missing file changes action")
	}
	d.buttons[p.prefix+"tree:viewChanges"].Click()
	draw()
	reply("openChanges", `{"path":"src/a"}`, "{}", p.completed)

	// Only src/a is visible. An update must not relist the root or change nodes.
	tr.list.Position = layout.Position{First: 1, Count: 1}
	tr.changed()
	tr.refreshDecorations(C{Now: time.Now()}, p)
	if p.busy || tr.decorating == nil {
		t.Fatal("decorations should update without blocking the editor")
	}
	reply("list", `{"path":"src"}`, `{"entries":[],"decorations":{"a":{"tone":"conflict","badge":"U"}}}`, tr.decorating)
	if tr.selected != a || tr.clipboard != a || !tr.cut || !src.expanded || src.children[0] != a || a.decoration != (treeDecoration{"conflict", "U"}) {
		t.Fatal("decoration changed identity or lost selection, cut or expansion")
	}
	tr.refreshDecorations(C{Now: time.Now().Add(time.Minute)}, p)
	tr.changed()
	reply("list", `{"path":"src"}`, `{"decorations":{}}`, tr.decorating)
	if a.decoration.Tone != "conflict" {
		t.Fatal("stale refresh that started before a mutation overwrote the file status")
	}
	tr.refresh(p)
	reply("list", `{"path":"","refresh":true}`, `{"entries":[{"name":"src","dir":true}]}`, p.completed)
	reply("list", `{"path":"src"}`, `{"entries":[{"name":"a"}]}`, p.completed)
	tr.openChanges(p.request, root)
	tr.openChanges(p.request, a)
	tr.refreshDecorations(C{Now: time.Now().Add(time.Hour)}, p)
	if tr.changes || a.decoration != (treeDecoration{}) || src.decoration != (treeDecoration{}) || p.busy || tr.decorating != nil {
		t.Fatal("omitted fields left stale decorations, actions or background calls")
	}
}

func TestFileTreePathBoundaries(t *testing.T) {
	root := &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
	tr := fileTree{root: root, selected: root}
	for _, bad := range []string{"", ".", "..", "/outside", "../outside", "x/y", "C:target", "C:\\outside", "..\\outside", "a\x00b"} {
		tr.replace(root, []treeEntry{{bad, true}})
		if len(tr.rows()) != 0 {
			t.Errorf("unsafe component %q in listing", bad)
		}
		p := &codePage{}
		tr.begin("file")
		tr.name.SetText(bad)
		tr.submit(p)
		if p.message == "" || p.busy {
			t.Errorf("unsafe creation %q", bad)
		}
	}
	for _, name := range []string{".gitignore", "两个 字.txt", "..notes"} {
		if !treeName(name) {
			t.Errorf("rejected %q", name)
		}
	}
}

func rightClickTree(t *testing.T, router *input.Router, draw func(), label string) {
	t.Helper()
	draw()
	var bounds image.Rectangle
	for _, n := range router.AppendSemantics(nil) {
		if n.Desc.Description == label && (bounds.Empty() || n.Desc.Bounds.Min.X < bounds.Min.X) {
			bounds = n.Desc.Bounds
		}
	}
	if bounds.Empty() {
		t.Fatalf("tree row %q missing", label)
	}
	pos := f32.Pt(float32(bounds.Min.X+8), float32(bounds.Min.Y+bounds.Dy()/2))
	router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonSecondary}, pointer.Event{Kind: pointer.Release, Position: pos})
	draw()
	draw()
}

func TestFileTreePanel(t *testing.T) {
	d := &Desktop{Theme: material.NewTheme(), colors: defaultPalette(), buttons: make(map[string]*widget.Clickable), invalidate: func() {}}
	p := &codePage{prefix: "page-1:", root: "C:\\work\\demo"}
	root := &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
	tr := fileTree{root: root, selected: root}
	tr.replace(root, []treeEntry{{"src", true}, {"test.go", false}})
	var router input.Router
	var ops op.Ops
	frame := func(width int) C {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(width, 360))}
		if size := tr.draw(g, d, p).Size; size != g.Constraints.Max {
			t.Fatalf("unexpected panel size %v", size)
		}
		router.Frame(&ops)
		return g
	}
	click := func(id string) {
		t.Helper()
		b := d.buttons[p.prefix+"tree:"+id]
		if b == nil {
			t.Fatalf("missing button %q", id)
		}
		b.Click()
		frame(185)
		frame(185)
	}
	longName := strings.Repeat("长文件名", 12) + ".go"
	src := root.children[0]
	src.expanded = true
	tr.replace(src, []treeEntry{{longName, false}})
	tr.selected = src.children[0]
	for _, width := range []int{155, 230, 330} {
		frame(width)
		controls := make(map[string]input.SemanticDesc)
		for _, n := range router.AppendSemantics(nil) {
			controls[n.Desc.Description] = n.Desc
		}
		b := controls["C:/work/demo"].Bounds
		if b.Empty() || b.Min.X < 0 || b.Max.X > width || b.Max.Y > 34 {
			t.Fatalf("invalid root at %ddp: %v", width, b)
		}
		if menu := controls["文件树菜单"].Bounds; menu.Empty() || menu.Min.X < b.Max.X || menu.Max.X > width {
			t.Fatalf("missing or clipped tree menu at width %d: %v", width, menu)
		}
		for _, title := range []string{"搜索工作区文本", "刷新文件树", "折叠所有目录", "更多文件操作"} {
			if _, ok := controls[title]; ok {
				t.Errorf("unexpected toolbar action %q", title)
			}
		}
		child := controls["src/"+longName]
		if !child.Selected || child.Bounds.Dy() != 22 || child.Bounds.Dx() < width-14 || child.Bounds.Dy() != controls["src"].Bounds.Dy() {
			t.Fatalf("invalid selected file row at %ddp: %+v", width, child)
		}
		if _, visible := controls["新建文件"]; visible {
			t.Fatal("file actions visible before opening menu")
		}
	}
	click("menu")
	if !tr.menu.visible || tr.selected != root || d.buttons[p.prefix+"tree:search"] == nil {
		t.Fatal("tree menu did not target the workspace root")
	}
	// New File, New Folder, Collapse, then Copy Path. Skip the separator and disabled Paste.
	for range 4 {
		router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	}
	frame(185)
	if !slices.ContainsFunc(router.AppendSemantics(nil), func(n input.SemanticNode) bool { return n.Desc.Description == "复制路径" && n.Desc.Selected }) {
		t.Fatal("keyboard did not skip disabled entries")
	}
	click("file")
	if tr.mode != "file" || !router.Source().Focused(&tr.name) {
		t.Fatal("tree menu could not start creating a file")
	}
	click("cancel")
	right := func(label string) {
		t.Helper()
		rightClickTree(t, &router, func() { frame(185) }, label)
		if !tr.menu.visible {
			t.Fatalf("no menu on %s", label)
		}
	}
	right("src/" + longName)
	outside := f32.Pt(10, 8) // Above the popup, on the root row.
	router.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: outside}, pointer.Event{Kind: pointer.Release, Position: outside})
	frame(185)
	frame(185)
	if tr.menu.visible || tr.selected != src.children[0] || tr.mode != "" {
		t.Fatal("outside click did not dismiss menu cleanly")
	}
	right("src/" + longName)
	click("path")
	if _, data, ok := router.WriteClipboard(); !ok || string(data) != "C:\\work\\demo\\src\\"+longName {
		t.Fatalf("incorrect absolute path %s", data)
	}
	right("src/" + longName)
	click("relative")
	if _, data, ok := router.WriteClipboard(); !ok || string(data) != "src/"+longName {
		t.Fatalf("incorrect relative path %s", data)
	}
	pos := f32.Pt(176, 352)
	router.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonSecondary, Position: pos}, pointer.Event{Kind: pointer.Release, Position: pos})
	frame(185)
	frame(185)
	if tr.selected != root || !tr.menu.visible {
		t.Fatal("blank area should target root")
	}
	for _, node := range router.AppendSemantics(nil) {
		if node.Desc.Description == "新建文件" && !node.Desc.Bounds.In(image.Rect(0, 0, 185, 360)) {
			t.Fatal("menu overflow", node.Desc.Bounds)
		}
	}
	router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Press})
	frame(185)
	frame(185)
	if tr.mode != "file" || tr.menu.visible {
		t.Fatal("keyboard did not choose new file")
	}
	click("cancel")
	right("src")
	if tr.selected != src || !src.expanded {
		t.Fatal("secondary click changed expansion or wrong target")
	}
	click("collapse")
	if tr.selected != root || src.expanded || len(tr.rows()) != 2 {
		t.Fatal("collapse did not reset visible rows and selection")
	}
	right("C:/work/demo")
	for _, n := range router.AppendSemantics(nil) {
		if n.Desc.Description == "删除" {
			t.Fatal("root offers deletion")
		}
	}
	if tr.mode != "" || tr.selected != root {
		t.Fatal("root deletion enabled")
	}
	click("folder")
	if tr.mode != "folder" || !router.Source().Focused(&tr.name) {
		t.Fatal("create directory did not focus name field")
	}
	click("cancel")
	right("test.go")
	if tr.selected != root.children[1] || p.active != nil {
		t.Fatal("right click opened file or selected wrong node")
	}
	click("delete")
	if tr.mode != "delete" || p.busy || len(root.children) != 2 {
		t.Fatal("missing deletion confirmation")
	}
	click("cancel")
	right("test.go")
	click("rename")
	if tr.name.SelectedText() != "test" {
		t.Fatal("name not selected")
	}
	click("cancel")
	tr.startSearch(frame(235))
	frame(235)
	frame(235)
	if !router.Source().Focused(&tr.query) {
		t.Fatal("shortcut did not focus search")
	}
	tr.query.SetText("字")
	tr.searched = "字"
	if err := json.Unmarshal([]byte(`{"matches":[{"path":"src/x.go","line":5,"column":7,"text":"一个字"}],"truncated":true}`), &tr.hits); err != nil {
		t.Fatal(err)
	}
	frame(185)
	if d.buttons[p.prefix+"tree:match:0"] == nil || !tr.hits.Truncated {
		t.Fatal("search result missing")
	}
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame(185)
	if tr.mode != "" || tr.selected != root.children[1] {
		t.Fatal("escape did not restore tree")
	}
	for id := range d.buttons {
		if !strings.HasPrefix(id, p.prefix) {
			t.Errorf("unscoped button %q", id)
		}
	}
}

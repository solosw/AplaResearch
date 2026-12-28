package pages

import (
	"encoding/json"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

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
		if method != "files.list" || pending != nil {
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

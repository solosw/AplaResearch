package pages

import (
	"image"
	"io"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func codeTabsFixture(names ...string) *codePage {
	d := &Desktop{Theme: material.NewTheme(), colors: defaultPalette(), buttons: map[string]*widget.Clickable{}, invalidate: func() {}}
	d.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	p := newCodePage(d, &pluginPage{session: &workspaceSession{path: "/src"}}, "demo")
	for _, name := range names {
		ed := newCodeEditor(d, name, "hello there\nworld\n")
		p.docs = append(p.docs, &codeDocument{name: name, ed: ed, saved: ed.Text(), language: codeLanguage(name)})
	}
	p.selectDoc(p.docs[0], 0, 0)
	return p
}

func TestLargeDocumentSwitch(t *testing.T) {
	p := codeTabsFixture("index.py", "other.txt")
	a, b := p.docs[0], p.docs[1]
	src := strings.Repeat("  print('文字')\r\n", 1800)
	a.ed = newCodeEditor(p.d, a.name, src)
	a.saved = a.ed.Text()
	a.wrap = true
	a.ed.TextView().SetWrapLine(true)
	g := C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(450, 250))}
	p.editor(g)
	old := a.ed
	old.TextView().SetCaret(60, 33)
	old.TextView().ScrollRel(0, 890)
	scroll := old.TextView().ScrollOff()
	p.selectDoc(b, 0, 0)
	if a.ed == old || a.restore == nil || a.ed.Text() != a.saved {
		t.Fatal("large read-only tab retained its layout or lost its buffer")
	}
	p.selectDoc(a, 0, 0)
	g.Ops.Reset()
	p.editor(g)
	if x, y := a.ed.Selection(); x != 60 || y != 33 || scroll.Y == 0 || a.ed.TextView().ScrollOff() != scroll {
		t.Fatalf("restore %d:%d %v want %v", x, y, a.ed.TextView().ScrollOff(), scroll)
	}
	if v := a.ed.TextView(); !v.WrapLine || !v.SoftTab || v.TabWidth != 2 || a.ed.PrepareForSave(a.ed.Text()) != src {
		t.Fatal("lost wrap, indentation or CRLF")
	}
	old = a.ed
	a.ed.Insert("draft")
	a.changed()
	p.selectDoc(b, 0, 0)
	if a.ed != old || !a.dirty {
		t.Fatal("draft lost")
	}
	p.selectDoc(a, 0, 0)
	a.saved, a.dirty = a.ed.Text(), false
	p.selectDoc(b, 0, 0)
	if _, ok := a.ed.TextView().Undo(); !ok || a.ed.PrepareForSave(a.ed.Text()) != src {
		t.Fatal("lost undo after save")
	}
}

func TestCodeDocumentTabs(t *testing.T) {
	p := codeTabsFixture("a/main.go", "b/main.go", "file.json", strings.Repeat("long", 24)+".go")
	a, b, c, long := p.docs[0], p.docs[1], p.docs[2], p.docs[3]
	var router input.Router
	var ops op.Ops
	frame := func(width int) {
		ops.Reset()
		g := C{Ops: &ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(width, 38))}
		window := clip.Rect{Max: g.Constraints.Max}.Push(&ops)
		semantic.DescriptionOp("window").Add(&ops)
		p.tabBar(g)
		window.Pop()
		router.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		button := p.d.buttons[id]
		if button == nil {
			t.Fatal("missing", id)
		}
		button.Click()
		frame(800)
		frame(800)
	}
	frame(800)
	if p.tabCaption(a) == p.tabCaption(b) || p.tabCaption(c) != "file.json" {
		t.Fatal("ambiguous tab labels")
	}
	click("layout:" + p.prefix + "tab:" + b.name)
	click(p.prefix + "tab-close:" + a.name)
	if p.active != b || len(p.docs) != 3 || p.tabCaption(b) != "main.go" {
		t.Fatal("closing inactive tab changed the selection")
	}
	c.ed.Insert("draft")
	click(p.prefix + "tab-close:" + c.name)
	if p.discard != c || p.active != b || len(p.docs) != 3 {
		t.Fatal("dirty background document closed or stole focus")
	}
	p.discard = nil
	p.busy = true
	click(p.prefix + "tab-close:" + b.name)
	if p.active != b || len(p.docs) != 3 {
		t.Fatal("closed busy document")
	}
	p.busy = false
	click(p.prefix + "tab-close:" + b.name)
	if p.active != c || len(p.docs) != 2 {
		t.Fatal("active close did not select a neighbor")
	}
	p.selectDoc(long, 0, 0)
	for _, width := range []int{175, 120, 260} {
		frame(width)
		var closeRect image.Rectangle
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Description == "关闭 "+long.name {
				closeRect = n.Desc.Bounds
			}
		}
		if closeRect.Empty() || closeRect.Max.X > width || closeRect.Min.X < 0 {
			t.Fatalf("long tab close outside %d: %v", width, closeRect)
		}
	}
}

func TestCodeMenuControls(t *testing.T) {
	p := codeTabsFixture("hello.go")
	p.hidden = true
	var router input.Router
	var ops op.Ops
	size := image.Pt(205, 305)
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		panel := clip.Rect{Max: size}.Push(g.Ops)
		semantic.DescriptionOp("panel").Add(g.Ops)
		p.draw(g)
		panel.Pop()
		router.Frame(&ops)
	}
	bounds := func(title string) image.Rectangle {
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Description == title {
				return n.Desc.Bounds
			}
		}
		return image.Rectangle{}
	}
	frame()
	frame()
	for _, width := range []int{165, 205, 600} {
		size.X = width
		frame()
		menu, tab := bounds("编辑器菜单"), bounds("关闭 hello.go")
		if menu.Empty() || tab.Empty() || menu.Overlaps(tab) || !menu.In(image.Rectangle{Max: size}) || !tab.In(image.Rectangle{Max: size}) {
			t.Fatalf("clipped or overlapping menu at %d: menu %v, tab %v", width, menu, tab)
		}
		for _, label := range []string{"保存", "查找", "替换", "格式化文档", "显示文件树"} {
			if !bounds(label).Empty() {
				t.Fatal("permanent toolbar button", label)
			}
		}
	}
	ed := p.active.ed
	ed.SetCaret(5, 0)
	point := bounds("编辑器菜单").Min.Add(image.Pt(5, 5))
	pos := f32.Pt(float32(point.X), float32(point.Y))
	router.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: pos}, pointer.Event{Kind: pointer.Release, Position: pos})
	frame()
	frame()
	if !p.editMenu.visible || ed.SelectedText() != "hello" || bounds("保存").Empty() {
		t.Fatal("menu did not open, or changed selection")
	}
	router.Queue(key.Event{Name: key.NameUpArrow, State: key.Press})
	frame()
	frame()
	if b := bounds("显示文件树"); b.Empty() || !b.In(image.Rectangle{Max: size}) {
		t.Fatal("last keyboard choice not visible", b)
	}
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	frame()
	if p.editMenu.visible || !router.Source().Focused(ed) {
		t.Fatal("menu did not return focus to editor")
	}
	size = image.Pt(500, 490)
	for _, action := range []string{"find", "replace", "goto"} {
		p.d.buttons[p.prefix+"edit:menu"].Click()
		frame()
		frame()
		if b := bounds("格式化文档"); b.Empty() || !b.In(image.Rectangle{Max: size}) {
			t.Fatal("missing format", b)
		}
		p.d.buttons[p.prefix+"edit:"+action].Click()
		frame()
		frame()
		f := &p.active.find
		input := &f.query
		if action == "goto" {
			input = &f.position
		}
		if p.editMenu.visible || f.mode != action || !router.Source().Focused(input) {
			t.Fatalf("menu action %s did not focus %q", action, f.mode)
		}
		f.mode = ""
		frame()
	}
}

func TestCodeCaretPixels(t *testing.T) {
	size := image.Pt(440, 120)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skipf("headless rendering unavailable: %v", err)
	}
	defer win.Release()
	for _, scale := range []int{1, 2} {
		p := codeTabsFixture("launch.json")
		p.d.Theme.Shaper = desktopFonts().newShaper()
		if scale == 2 {
			p.d.colors = basePalette("vs-dark")
		}
		ed := p.active.ed
		styleCodeEditor(p.d, ed)
		var router input.Router
		var ops op.Ops
		frame := func() {
			ops.Reset()
			g := C{Ops: &ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: float32(scale), PxPerSp: float32(scale)}, Constraints: layout.Exact(size)}
			p.editor(g)
			router.Frame(&ops)
		}
		snapshot := func() *image.RGBA {
			t.Helper()
			frame()
			frame()
			if err := win.Frame(&ops); err != nil {
				t.Fatal(err)
			}
			img := image.NewRGBA(image.Rectangle{Max: size})
			if err := win.Screenshot(img); err != nil {
				t.Fatal(err)
			}
			return img
		}
		frame()
		frame()
		if !router.Source().Focused(ed) {
			t.Fatal("opening a file did not focus the editor")
		}
		router.Queue(pointer.Event{Kind: pointer.Move, Position: f32.Pt(float32(ed.GutterWidth()+10), 8)})
		frame()
		if router.Cursor() != pointer.CursorText {
			t.Fatal("missing I-beam over text", router.Cursor())
		}
		// A pointer event activates gvcode's word decoration. SetCaret alone does not.
		const src = "{\n  \"version\": \"0.2.0\",\n  \"configurations\": []\n}"
		ed.SetText(src)
		p.active.saved = ed.Text()
		ed.SetSyntaxTokens(tokenizeCode(p.active.name, src)...)
		frame()
		start := strings.Index(src, "version")
		point := func(i int) f32.Point {
			return ed.TextView().RuneCoords(i).Add(f32.Pt(float32(ed.GutterWidth()), 0))
		}
		click := point(start + 3)
		router.Queue(pointer.Event{Kind: pointer.Press, Position: click, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: click})
		img := snapshot()
		if a, b := ed.Selection(); a != start+3 || b != a {
			t.Fatalf("%dx click on version: selection %d:%d", scale, a, b)
		}
		if p.active.dirty || !p.active.saveAt.IsZero() {
			t.Fatal("clicking a word scheduled a save")
		}
		// Look for the purple JSON key on each side, excluding the caret.
		_, asc, desc := ed.TextView().CaretInfo()
		for _, span := range [][2]int{{start, start + 3}, {start + 3, start + 7}} {
			left, right := point(span[0]).Round(), point(span[1]).Round()
			ink := 0
			for y := left.Y - asc; y < left.Y+desc; y++ {
				for x := left.X; x < right.X-scale; x++ {
					c := img.RGBAAt(x, y)
					if int(c.B)-int(c.G) > 40 && c.R > c.G {
						ink++
					}
				}
			}
			if ink < 10*scale*scale {
				t.Errorf("%dx version[%d:%d] obscured by word highlight: %d syntax pixels", scale, span[0]-start, span[1]-start, ink)
			}
		}
		for _, tc := range []struct {
			text   string
			offset int
		}{{"", 0}, {"hello", 0}, {"hello", 2}, {"一二三", 1}, {"ci中文", 2}, {"中文ci", 4}, {strings.Repeat("long", 50), 200}} {
			ed.SetText(tc.text)
			frame()
			ed.SetCaret(tc.offset, tc.offset)
			focused := snapshot()
			pos, asc, desc := ed.TextView().CaretInfo()
			router.Source().Execute(key.FocusCmd{})
			blurred := snapshot()
			var changed image.Rectangle
			for y := range size.Y {
				for x := range size.X {
					if focused.RGBAAt(x, y) != blurred.RGBAAt(x, y) {
						changed = changed.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			if changed.Dx() != scale || changed.Dy() < 10*scale || changed.Min.X != ed.GutterWidth()+max(0, pos.X-scale) {
				t.Fatalf("%dx caret at %d: changed %v, text point %v, asc=%d desc=%d gutter=%d", scale, tc.offset, changed, pos, asc, desc, ed.GutterWidth())
			}
			router.Source().Execute(key.FocusCmd{Tag: ed})
			frame()
		}
	}
}

func TestCodeEditorContextMenu(t *testing.T) {
	p := codeTabsFixture("hello.go", "other.go")
	doc := p.active
	ed := doc.ed
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(600, 400))}
		p.editor(g)
		router.Frame(&ops)
	}
	frame()
	frame()
	openMenu := func() {
		t.Helper()
		pos := f32.Pt(float32(ed.GutterWidth()+8), 6)
		router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonSecondary}, pointer.Event{Kind: pointer.Release, Position: pos})
		frame()
		frame()
		if !p.editMenu.visible {
			t.Fatal("secondary click did not open editor menu")
		}
	}
	choose := func(id string) {
		t.Helper()
		openMenu()
		button := p.d.buttons[p.prefix+"edit:"+id]
		if button == nil {
			t.Fatal("missing menu item", id)
		}
		button.Click()
		frame()
		frame()
		if p.editMenu.visible {
			t.Fatal("menu still visible after", id)
		}
	}
	ed.SetCaret(5, 0)
	openMenu()
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	frame()
	if p.editMenu.visible || !router.Source().Focused(ed) || ed.SelectedText() != "hello" {
		t.Fatalf("Escape: visible=%t menuFocus=%t editorFocus=%t selection=%q", p.editMenu.visible, router.Source().Focused(&p.editMenu.cursor), router.Source().Focused(ed), ed.SelectedText())
	}
	openMenu()
	var copyBounds image.Rectangle
	for _, n := range router.AppendSemantics(nil) {
		if n.Desc.Description == "复制" {
			copyBounds = n.Desc.Bounds
		}
	}
	if copyBounds.Empty() {
		t.Fatal("no copy action")
	}
	pos := f32.Pt(float32(copyBounds.Min.X+8), float32(copyBounds.Min.Y+8))
	router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
	frame()
	frame()
	if p.editMenu.visible {
		t.Fatal("menu still visible after copy")
	}
	if _, data, ok := router.WriteClipboard(); !ok || string(data) != "hello" || doc.dirty {
		t.Fatalf("copy changed selection, text=%q", data)
	}
	choose("cut")
	if _, data, ok := router.WriteClipboard(); !ok || string(data) != "hello" || !doc.dirty || !strings.HasPrefix(ed.Text(), " there") {
		t.Fatalf("cut %q, remaining %q", data, ed.Text())
	}
	choose("select")
	if ed.SelectedText() != ed.Text() {
		t.Fatalf("selected %q", ed.SelectedText())
	}
	choose("paste")
	if !router.ClipboardRequested() {
		t.Fatal("paste not requested")
	}
	router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("pasted")) }})
	frame()
	if ed.Text() != "pasted" || !doc.dirty {
		t.Fatalf("paste result %q", ed.Text())
	}
	choose("copy")
	if _, data, ok := router.WriteClipboard(); !ok || strings.ReplaceAll(string(data), "\r\n", "\n") != "pasted\n" {
		t.Fatalf("copy with no selection should copy the current line: %q", data)
	}
	choose("wrap")
	if !doc.wrap || !ed.TextView().WrapLine {
		t.Fatal("menu did not toggle wrap")
	}
	p.mutating = true
	frame()
	openMenu()
	p.d.buttons[p.prefix+"edit:cut"].Click()
	frame()
	if !p.editMenu.visible || ed.Text() != "pasted" {
		t.Fatal("cut allowed during file mutation")
	}
	p.selectDoc(p.docs[1], 0, 0)
	if p.editMenu.visible {
		t.Fatal("context menu carried into another document")
	}
}

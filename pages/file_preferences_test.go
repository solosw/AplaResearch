package pages

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestFilePreferences(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	entry := func(scope string) *uiEntry {
		w := &workspaceSession{path: "/project"}
		w.uiSources.Store(&uiSources{"reader": {ID: "reader", Editor: true, Enabled: true, Protocol: "jsonrpc"}})
		page := &pluginPage{session: w, owner: "reader", registration: &pageRegistration{Kind: "editor"}}
		e := &uiEntry{owner: "reader", region: UITab, key: uiKey(w, "reader", "reader"), scope: scope, UIItem: UIItem{ID: "reader"}, page: page}
		w.ui = []*uiEntry{e}
		return e
	}
	e := entry("local:")
	p := newCodePage(d, e.page, e.key)
	ed := newCodeEditor(d, "a.go", "package draft\n")
	doc := &codeDocument{name: "a.go", ed: ed, saved: "package saved\n", dirty: true, theme: d.appearance.active}
	p.active, p.docs, p.hidden = doc, []*codeDocument{doc}, true
	hasNumbers := func(doc *codeDocument) bool {
		g := C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerSp: 1, PxPerDp: 1}, Constraints: layout.Exact(image.Pt(400, 200))}
		doc.ed.Layout(d.applyTypography(g), d.Theme.Shaper)
		return doc.ed.GutterWidth() > 0
	}
	p.applyFilePreferences(doc)
	if doc.wrap || !hasNumbers(doc) {
		t.Fatal("expected line numbers without word wrap by default")
	}
	ed.SetCaret(3, 7)
	var ops op.Ops
	var router input.Router
	frame := func() {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerSp: 1, PxPerDp: 1}, Constraints: layout.Constraints{Min: image.Pt(560, 0), Max: image.Pt(560, 1e6)}}
		var rows []layout.FlexChild
		for _, w := range d.filePreferences(e) {
			rows = append(rows, fixed(w))
		}
		if size := col(12, rows...)(d.applyTypography(g)).Size; size.X != 560 || size.Y <= 0 || size.Y > 300 {
			t.Fatalf("unexpected row layout %v", size)
		}
		router.Frame(&ops)
	}
	click := func(name string) {
		t.Helper()
		frame()
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Class != semantic.Switch || n.Desc.Description != name {
				continue
			}
			b := n.Desc.Bounds
			if b.Empty() || b.Min.X < 450 || b.Max.X > 560 {
				t.Fatalf("%s switch outside row: %v", name, b)
			}
			pt := b.Min.Add(b.Max).Div(2)
			pos := f32.Pt(float32(pt.X), float32(pt.Y))
			router.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: pos}, pointer.Event{Kind: pointer.Release, Position: pos})
			frame()
			return
		}
		t.Fatalf("missing switch %q", name)
	}
	click("自动折行")
	click("显示行号")
	g := C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerSp: 1, PxPerDp: 1}, Constraints: layout.Exact(image.Pt(560, 300))}
	p.draw(d.applyTypography(g))
	if !doc.wrap || !ed.TextView().WrapLine || ed.GutterWidth() != 0 {
		t.Fatal("changes did not reach the open editor")
	}
	start, end := ed.Selection()
	if ed != doc.ed || start != 3 || end != 7 || doc.ed.Text() != "package draft\n" || !doc.dirty {
		t.Fatalf("draft after changes: text=%q dirty=%t selection=(%d,%d)", doc.ed.Text(), doc.dirty, start, end)
	}
	restored := newDesktop(t.Context(), func() {})
	defer restored.Close()
	for _, scope := range []string{"local:", "remote:"} {
		other := entry(scope)
		fresh := &codeDocument{ed: newCodeEditor(restored, "b.go", "")}
		newCodePage(restored, other.page, other.key).applyFilePreferences(fresh)
		if fresh.ed.TextView().WrapLine != (scope == "local:") || hasNumbers(fresh) != (scope == "remote:") {
			t.Fatalf("wrong preferences for %s", scope)
		}
	}
	doc.toggleWrap()
	d.prefs.Language, d.prefs.FontSize = "en", 22
	click("Show line numbers")
	p.applyFilePreferences(doc)
	if doc.wrap || ed.TextView().WrapLine || !hasNumbers(doc) {
		t.Fatal("changing line numbers lost the manual Alt+Z override")
	}
	click("Word wrap")
	p.applyFilePreferences(doc)
	doc.toggleWrap()
	p.applyFilePreferences(doc)
	if !doc.wrap || !ed.TextView().WrapLine {
		t.Fatal("manual word wrap was lost on redraw")
	}
}

func TestFilePreferencesWithoutEditor(t *testing.T) {
	var d Desktop
	for _, e := range []*uiEntry{nil, {}, {owner: "reader", UIItem: UIItem{ID: "reader"}, page: &pluginPage{}}} {
		if len(d.filePreferences(e)) != 0 {
			t.Fatal("settings offered without a registered files editor")
		}
	}
	var p codePage
	p.applyFilePreferences(nil)
	p.applyFilePreferences(&codeDocument{})
}

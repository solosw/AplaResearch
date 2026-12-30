package pages

import (
	"image"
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
)

func TestCodeHorizontalScroll(t *testing.T) {
	p := codeTabsFixture("a.txt", "b.txt")
	doc := p.active
	v := doc.ed.TextView()
	v.SetWrapLine(false)
	doc.wrap = false
	var router input.Router
	var ops op.Ops
	size := image.Pt(300, 160)
	frame := func() {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Constraints: layout.Exact(size), Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		if got := p.editor(g).Size; got != size {
			t.Fatalf("editor size %v, want %v", got, size)
		}
		router.Frame(&ops)
	}
	check := func(want bool) {
		t.Helper()
		frame()
		frame()
		if doc.showHorizontal != want || (v.Viewport().Dy() < size.Y) != want {
			t.Fatalf("bar visible=%t, want %t, viewport %v, content %v", doc.showHorizontal, want, v.Viewport(), v.FullDimensions())
		}
	}
	drag := func(x, to int) {
		t.Helper()
		for _, e := range []struct {
			kind pointer.Kind
			x    int
		}{{pointer.Press, x}, {pointer.Move, x + 3}, {pointer.Move, to}, {pointer.Release, to}} {
			ev := pointer.Event{Kind: e.kind, Position: f32.Pt(float32(e.x), float32(size.Y-5))}
			if e.kind != pointer.Release {
				ev.Buttons = pointer.ButtonPrimary
			}
			router.Queue(ev)
			frame()
		}
		frame()
	}
	check(false)
	doc.ed.SetText(strings.Repeat("abcdefgh", 120) + strings.Repeat("\nshort", 24))
	check(true)
	for _, mods := range []key.Modifiers{0, key.ModShift} {
		for _, dx := range []float32{31, -31} {
			x := v.ScrollOff().X
			router.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(100, 60), Scroll: f32.Pt(dx, 0), Modifiers: mods})
			frame()
			if got := v.ScrollOff().X - x; got != int(dx) {
				t.Fatalf("horizontal wheel %v: %d, want %v", mods, got, dx)
			}
		}
	}
	router.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(100, 60), Scroll: f32.Pt(0, 45)})
	frame()
	if off := v.ScrollOff(); off != image.Pt(0, 45) {
		t.Fatal("vertical wheel blocked", off)
	}
	start, end := doc.ed.Selection()
	drag(doc.ed.GutterWidth()+6, size.X/2)
	if x := v.ScrollOff().X; x < v.ScrollBounds().Max.X/4 || x > v.ScrollBounds().Max.X*3/4 {
		t.Fatalf("drag failed: %d / %d", x, v.ScrollBounds().Max.X)
	}
	if a, b := doc.ed.Selection(); a != start || b != end {
		t.Fatal("drag moved caret")
	}
	off := v.ScrollOff()
	p.selectDoc(p.docs[1], 0, 0)
	frame()
	if p.active.showHorizontal || p.active.ed.TextView().ScrollOff().X != 0 {
		t.Fatal("scroll state leaked to short tab")
	}
	p.selectDoc(doc, 0, 0)
	check(true)
	if v.ScrollOff() != off {
		t.Fatal("lost scroll when switching tabs", v.ScrollOff(), off)
	}
	router.Queue(key.Event{Name: "Z", Modifiers: key.ModAlt, State: key.Press})
	check(false)
	if !v.WrapLine || v.ScrollOff().X != 0 {
		t.Fatal("wrap retained scroll offset", v.ScrollOff())
	}
	doc.toggleWrap()
	size.X = 120
	check(true)
	drag(doc.ed.GutterWidth()+6, size.X+25)
	if v.ScrollOff().X != v.ScrollBounds().Max.X {
		t.Fatal("right edge unreachable", v.Viewport(), v.ScrollBounds())
	}
	doc.ed.SetText(strings.Repeat("abc", 8))
	check(true)
	size.X = 500
	check(false)
	if v.ScrollOff().X != 0 {
		t.Fatal("resize retained offset", v.ScrollOff())
	}
	size.X = 140
	check(true)
	doc.ed.SetText("short")
	check(false)
}

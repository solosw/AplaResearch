package nativevue

import (
	"image"
	"io"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"github.com/solosw/AplaResearch/sdk/gopage"
)

func sampleGrid() *Node {
	return &Node{
		ID: 8, Tag: "grid", Attr: map[string]string{"autofocus": ""},
		Style: map[string]string{"font-size": "14px", "font-family": "monospace", "background": "#ffffff", "color": "#000000"},
		Grid: &gopage.Grid{Cols: 24, Rows: 8,
			Cursor: &gopage.Cursor{X: 6, Y: 1},
			Lines: [][]gopage.Run{
				{{Text: "AB", Width: 1, Bold: true}, {Text: "中", Width: 2, BG: "#008000"}, {Text: "e\u0301", Width: 0, Italic: true}, {Text: "   ", Width: 1, BG: "#ff0000"}},
				{{Text: "grid", Width: 1, Underline: true, Strike: true}},
			}}}
}

func TestGridRender(t *testing.T) {
	var f viewFixture
	n := sampleGrid()
	f.draw(n)
	f.draw(n)
	st := f.view.controls[n.ID].grid
	if !f.router.Source().Focused(st) || len(f.events) != 1 || f.events[0].Type != "resize" || int(f.events[0].X) != 400/st.cell.X || int(f.events[0].Y) != 320/st.cell.Y {
		t.Fatalf("focus or resize %v, %v", st, f.events)
	}
	size := st.size
	n.Style["font-size"] = "22px"
	f.draw(n)
	if st.size.X >= size.X || st.size.Y >= size.Y || len(f.events) != 2 {
		t.Fatal(st.size, size, f.events)
	}
	win, err := headless.NewWindow(400, 320)
	if err != nil {
		t.Skipf("headless rendering unavailable: %v", err)
	}
	defer win.Release()
	for _, shape := range []string{"bar", "underline", "block"} {
		n.Grid.Cursor.Shape = shape
		f.draw(n)
		if err := win.Frame(&f.ops); err != nil {
			t.Fatal(err)
		}
		pixels := image.NewRGBA(image.Rect(0, 0, 400, 320))
		if err := win.Screenshot(pixels); err != nil {
			t.Fatal(err)
		}
		// Two single widths, one double and one combining cluster precede red.
		dx, dy := st.cell.X, st.cell.Y
		if c := pixels.RGBAAt(5*dx+1, 1); c.R != 255 || c.G != 0 {
			t.Fatalf("run misplaced: %v, pitch %v", c, st.cell)
		}
		x, y := 6*dx, dy
		if shape == "underline" {
			y += dy - 1
		}
		if c := pixels.RGBAAt(x, y); c.R > 220 {
			t.Fatalf("missing %s cursor: %v", shape, c)
		}
	}
}

func TestGridFocusedKeys(t *testing.T) {
	var f viewFixture
	n := sampleGrid()
	f.draw(n)
	f.draw(n)
	f.events = nil
	f.router.Queue(
		key.Event{Name: "A"}, key.EditEvent{Text: "a"},
		key.Event{Name: "A", State: key.Release},
		key.Event{Name: key.NameReturn},
		input.SystemEvent{Event: key.Event{Name: key.NameTab}},
		key.Event{Name: "C", Modifiers: key.ModCtrl},
		key.Event{Name: key.NameF1},
		key.Event{Name: key.NameUpArrow, Modifiers: key.ModAlt},
	)
	f.draw(n)
	want := []Event{
		{ID: 8, Type: "text", Value: "a"},
		{ID: 8, Type: "key", Key: "⏎"},
		{ID: 8, Type: "key", Key: "Tab"},
		{ID: 8, Type: "key", Key: "C", Mods: "Ctrl"},
		{ID: 8, Type: "key", Key: "F1"},
		{ID: 8, Type: "key", Key: "↑", Mods: "Alt"},
	}
	if !slices.Equal(f.events, want) {
		t.Fatalf("keys %+v", f.events)
	}
	f.events = nil
	f.router.Queue(key.EditEvent{Text: "ni"}, key.CompositionEvent{End: 2}, key.SelectionEvent{Start: 2, End: 2})
	f.draw(n)
	if len(f.events) > 0 {
		t.Fatal("uncommitted preedit sent", f.events)
	}
	f.router.Queue(key.EditEvent{Range: key.Range{End: 2}, Text: "你"}, key.CompositionEvent{Start: -1, End: -1})
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "text", Value: "你"}}) {
		t.Fatal(f.events)
	}
	f.events = nil
	f.router.Source().Execute(key.FocusCmd{})
	f.draw(n)
	f.router.Queue(key.EditEvent{Text: "hidden"}, key.Event{Name: "C", Modifiers: key.ModCtrl})
	f.draw(n)
	if len(f.events) != 0 {
		t.Fatal("unfocused grid got input", f.events)
	}
	f.click(n, 24, 30)
	f.router.Queue(key.EditEvent{Text: "active"})
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "text", Value: "active"}}) {
		t.Fatal("click to focus", f.events)
	}
	n.Attr["disabled"] = ""
	f.draw(n)
	f.events = nil
	f.router.Queue(key.EditEvent{Text: "disabled"})
	f.draw(n)
	if len(f.events) != 0 {
		t.Fatal("disabled grid got input", f.events)
	}
}

func TestGridResizeAndIsolation(t *testing.T) {
	var f viewFixture
	n := sampleGrid()
	n.Style["flex"] = "1"
	root := &Node{
		ID: 1, Tag: "div",
		Style:    map[string]string{"display": "flex", "flex-direction": "column", "height": "100%"},
		Children: []*Node{{ID: 2, Tag: "div", Style: map[string]string{"height": "64px"}}, n},
	}
	f.draw(root)
	f.draw(root)
	st := f.view.controls[n.ID].grid
	if st.size.Y != 256/st.cell.Y || len(f.events) != 1 {
		t.Fatal(st.size, st.cell, f.events)
	}
	root.Children[0].Style["height"] = "128px"
	f.draw(root)
	f.draw(root)
	if st.size.Y != 192/st.cell.Y || len(f.events) != 2 {
		t.Fatal(st.size, st.cell, f.events)
	}
	f.events = nil
	f.router.Queue(key.EditEvent{Text: "a"}, key.EditEvent{Text: "b"}, key.Event{Name: key.NameSpace, Modifiers: key.ModCtrl})
	f.draw(root)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "text", Value: "a"}, {ID: 8, Type: "text", Value: "b"}, {ID: 8, Type: "key", Key: "Space", Mods: "Ctrl"}}) {
		t.Fatal(f.events)
	}
	f.events = nil
	f.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut})
	f.draw(root)
	if !f.router.ClipboardRequested() {
		t.Fatal("paste not requested")
	}
	f.router.Queue(key.EditEvent{Text: "pending"})
	f.view = View{}
	f.draw(root)
	f.draw(root)
	f.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("stale")) }})
	f.draw(root)
	if len(f.events) != 1 || f.events[0].Type != "resize" {
		t.Fatal("input crossed view reset", f.events)
	}
}

func TestGridClipboardAndMouse(t *testing.T) {
	var f viewFixture
	n := sampleGrid()
	f.draw(n)
	f.draw(n)
	f.events = nil
	st := f.view.controls[n.ID].grid
	point := func(x, y int) f32.Point { return f32.Pt(float32(x*st.cell.X+1), float32(y*st.cell.Y+1)) }
	press := pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: point(1, 0)}
	end := pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: point(2, 1)}
	f.router.Queue(press, pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: end.Position}, end)
	f.draw(n)
	f.draw(n)
	f.router.Queue(key.Event{Name: "C", Modifiers: key.ModShortcut})
	f.draw(n)
	if _, data, ok := f.router.WriteClipboard(); !ok || string(data) != "B中e\u0301\ngr" {
		t.Fatalf("selection %q, %+v", data, st)
	}
	f.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut})
	f.draw(n)
	if !f.router.ClipboardRequested() {
		t.Fatal("paste not requested")
	}
	f.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("a中")) }})
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "paste", Value: "a中"}}) {
		t.Fatal(f.events)
	}
	f.events = nil
	f.router.Queue(pointer.Event{Source: pointer.Mouse, Kind: pointer.Scroll, Position: point(1, 1), Scroll: f32.Pt(0, -float32(st.cell.Y*2))})
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "scroll", Y: -2}}) {
		t.Fatal(f.events)
	}
	f.events = nil
	n.Grid.Mouse = true
	f.router.Queue(press, end)
	f.draw(n)
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "mouse", Key: "press", Value: "left", X: 1}, {ID: 8, Type: "mouse", Key: "release", Value: "left", X: 2, Y: 1}}) {
		t.Fatal(f.events)
	}
	f.events = nil
	f.router.Queue(pointer.Event{Source: pointer.Mouse, Kind: pointer.Scroll, Position: point(3, 1), Scroll: f32.Pt(0, -float32(st.cell.Y))})
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 8, Type: "mouse", Key: "press", Value: "wheelUp", X: 3, Y: 1}}) {
		t.Fatal(f.events)
	}
	f.events = nil
	press.Modifiers = key.ModShift
	f.router.Queue(press, end)
	f.draw(n)
	if len(f.events) > 0 || st.selection(n.Grid) != "B中e\u0301\ngr" {
		t.Fatal("shift selection in mouse mode", f.events, st.selection(n.Grid))
	}
}

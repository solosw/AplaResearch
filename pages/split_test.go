package pages

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestPaneSplitterDrag(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := &Desktop{invalidate: func() {}}
	var ops op.Ops
	var router input.Router
	var s paneSplitter
	var widths [3]int
	var panes [3]W
	size := image.Pt(1200, 560)
	scale := float32(1)
	for i := range panes {
		panes[i] = func(g C) D {
			if g.Constraints.Min != g.Constraints.Max || g.Constraints.Max.Y != size.Y {
				t.Fatalf("loose pane %d: %v", i, g.Constraints)
			}
			widths[i] = g.Constraints.Max.X
			return D{Size: g.Constraints.Max}
		}
	}
	frame := func() {
		t.Helper()
		ops.Reset()
		widths = [3]int{}
		g := C{Ops: &ops, Constraints: layout.Exact(size), Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}}
		off := op.Offset(image.Pt(8, 40)).Push(g.Ops)
		if got := s.layout(g, d, panes).Size; got != size {
			t.Fatalf("got %v, want %v", got, size)
		}
		off.Pop()
		router.Frame(&ops)
	}
	send := func(kind pointer.Kind, x int) {
		t.Helper()
		e := pointer.Event{Kind: kind, Position: f32.Pt(float32(8+x), 80), PointerID: 2}
		if kind == pointer.Press || kind == pointer.Move {
			e.Buttons = pointer.ButtonPrimary
		}
		router.Queue(e)
		frame()
	}
	check := func(want [3]int) {
		t.Helper()
		if widths != want {
			t.Fatalf("got %v, want %v", widths, want)
		}
	}
	frame()
	check([3]int{240, 548, 396})
	send(pointer.Press, 244)
	send(pointer.Move, 304)
	check([3]int{300, 488, 396})
	frame()
	check([3]int{300, 488, 396})
	send(pointer.Move, 294)
	check([3]int{290, 498, 396})
	var restored Desktop
	restored.loadPrefs()
	if d.prefs.LeftWidth != 0 || restored.prefs.LeftWidth != 0 {
		t.Fatal("drag preview persisted before release")
	}
	send(pointer.Release, 294)
	check([3]int{290, 498, 396})
	send(pointer.Press, 800)
	send(pointer.Move, 1500)
	check([3]int{290, 634, 260})
	send(pointer.Move, 760)
	send(pointer.Release, 760)
	check([3]int{290, 458, 436})
	restored.loadPrefs()
	if restored.prefs.LeftWidth != 290 || restored.prefs.RightWidth != 436 {
		t.Fatalf("restart lost widths: %+v", restored.prefs)
	}

	center := panes[1]
	panes[1] = nil
	frame()
	x := widths[0] + 4
	send(pointer.Press, x)
	send(pointer.Move, 604)
	send(pointer.Release, 604)
	check([3]int{600, 0, 592})
	restored.loadPrefs()
	if restored.prefs.PairRatio != float32(600.0/1192) {
		t.Fatalf("lost ratio: %f", restored.prefs.PairRatio)
	}
	size.X = 2400
	scale = 2
	frame()
	check([3]int{1200, 0, 1184})
	panes[1] = center
	frame()
	check([3]int{580, 916, 872})
	send(pointer.Press, 588)
	send(pointer.Move, 720)
	check([3]int{712, 784, 872})
	send(pointer.Cancel, 720)
	check([3]int{580, 916, 872})
	send(pointer.Press, 588)
	send(pointer.Move, 720)
	size.X = 2300
	frame()
	send(pointer.Release, 720)
	check([3]int{580, 816, 872})
	send(pointer.Press, 588)
	send(pointer.Move, 720)
	panes[1] = nil
	frame()
	send(pointer.Release, 720)
	panes[1] = center
	frame()
	check([3]int{580, 816, 872})
}

func TestPaneSplitterGeometry(t *testing.T) {
	for mask := 1; mask < 8; mask++ {
		var panes [3]W
		n := 0
		for i := range panes {
			if mask&(1<<i) != 0 {
				panes[i] = func(g C) D { return D{} }
				n++
			}
		}
		for _, w := range []int{0, 1, 23, 240, 904, 1280, 3600} {
			g := C{Constraints: layout.Exact(image.Pt(w, 480))}
			m := measurePanes(g, preferences{LeftWidth: 1500, RightWidth: 1800, PairRatio: 0.01}, panes)
			total := m.gap * (n - 1)
			for i, width := range m.width {
				if width < 0 || width > 0 && panes[i] == nil || w >= 904 && width < m.minimum[i] {
					t.Fatalf("width %d panes %b: %+v", w, mask, m)
				}
				total += width
			}
			if total != w {
				t.Fatalf("width %d panes %b fill %d", w, mask, total)
			}
		}
	}
}

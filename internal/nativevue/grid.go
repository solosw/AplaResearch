package nativevue

import (
	"image"
	"image/color"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget/material"
	"github.com/solosw/AplaResearch/sdk/gopage"
	"golang.org/x/image/math/fixed"
)

type gridState struct {
	size, cell  image.Point
	reported    image.Point
	anchor, end int
	drag        bool
	button      string
	scroll      float32
	paste       bool
	preedit     []rune
	composing   bool
	caret       int
}

func (s *scene) grid(g layout.Context, n *Node, fg color.NRGBA) layout.Dimensions {
	c := s.state(n)
	if c.grid == nil {
		c.grid = new(gridState)
	}
	state := c.grid
	return s.box(g, n, background(n, color.NRGBA{}, fg), false, func(g layout.Context) layout.Dimensions {
		size := g.Constraints.Constrain(image.Pt(min(s.width, g.Constraints.Max.X), min(s.height, g.Constraints.Max.Y)))
		defer clip.Rect(image.Rectangle{Max: size}).Push(g.Ops).Pop()
		label := material.Label(s.theme, s.fontSize(n), "")
		s.styleLabel(n, &label)
		style := text.Parameters{Font: label.Font, PxPerEm: fixed.I(max(1, g.Sp(label.TextSize))), MaxWidth: 1 << 20, MaxLines: 1, DisableSpaceTrim: true, Locale: g.Locale}
		shaper := s.theme.Shaper
		shaper.LayoutString(style, "M")
		glyph, _ := shaper.NextGlyph()
		up, down := glyph.Ascent.Ceil(), glyph.Descent.Ceil()
		state.cell = image.Pt(max(1, glyph.Advance.Round()), max(1, up+down, g.Sp(label.LineHeight)))
		baseline := up + (state.cell.Y-up-down)/2
		state.size = image.Pt(max(2, min(320, size.X/state.cell.X)), max(1, min(140, size.Y/state.cell.Y)))
		fresh := state.reported == (image.Point{})
		if g.Enabled() && state.size != state.reported {
			state.reported = state.size
			state.anchor, state.end = 0, 0
			s.send(Event{ID: n.ID, Type: "resize", X: float64(state.size.X), Y: float64(state.size.Y)})
		}
		semantic.Editor.Add(g.Ops)
		semantic.LabelOp(n.Attr["aria-label"]).Add(g.Ops)
		if g.Enabled() {
			pointer.CursorText.Add(g.Ops)
			event.Op(g.Ops, state)
			key.InputHintOp{Tag: state, Hint: key.HintAny}.Add(g.Ops)
			state.input(g, n, s.send)
			if !c.request && attrSet(n, "autofocus") {
				// Wait for the first frame to retire the previous view's tag.
				// Gio can otherwise reroute pending edits to the new focus.
				if fresh {
					g.Execute(op.InvalidateCmd{})
				} else {
					c.request = true
					g.Execute(key.FocusCmd{Tag: state})
				}
			}
		}
		state.draw(g, n.Grid, shaper, style, fg, baseline)
		return layout.Dimensions{Size: size}
	})
}

func gridWidth(run gopage.Run) int {
	if run.Width == 1 {
		return utf8.RuneCountInString(run.Text)
	}
	return max(1, run.Width)
}

// Each run is shaped once. Align cluster origins to the cell pitch so even long
// rows and runs with fallback fonts keep their columns and mouse coordinates.
func (st *gridState) draw(g layout.Context, grid *gopage.Grid, shaper *text.Shaper, style text.Parameters, fg color.NRGBA, base int) {
	var scratch [128]text.Glyph
	glyphs := scratch[:0]
	draw := func(r gopage.Run, at image.Point, w int) {
		bounds := image.Rectangle{Min: at, Max: at.Add(image.Pt(w, st.cell.Y))}
		if r.BG != "" {
			paint.FillShape(g.Ops, uiColor(r.BG, color.NRGBA{}), clip.Rect(bounds).Op())
		}
		ink := uiColor(r.FG, fg)
		if r.Underline {
			paint.FillShape(g.Ops, ink, clip.Rect(image.Rect(at.X, at.Y+base+1, at.X+w, at.Y+base+2)).Op())
		}
		if r.Strike {
			paint.FillShape(g.Ops, ink, clip.Rect(image.Rect(at.X, at.Y+base/2, at.X+w, at.Y+base/2+1)).Op())
		}
		if strings.Trim(r.Text, " ") == "" {
			return
		}
		params := style
		if r.Bold {
			params.Font.Weight = font.Bold
		}
		if r.Italic {
			params.Font.Style = font.Italic
		}
		shaper.LayoutString(params, r.Text)
		glyphs = glyphs[:0]
		var pos, offset fixed.Int26_6
		newCluster := true
		for glyph, ok := shaper.NextGlyph(); ok; glyph, ok = shaper.NextGlyph() {
			if newCluster {
				offset = pos - glyph.X
			}
			glyph.X += offset
			glyphs = append(glyphs, glyph)
			newCluster = r.Width == 1 && glyph.Flags&text.FlagClusterBreak != 0
			if newCluster {
				pos += fixed.I(st.cell.X * int(glyph.Runes))
			}
		}
		if len(glyphs) == 0 {
			return
		}
		tr := op.Offset(at.Add(image.Pt(0, base))).Push(g.Ops)
		paint.FillShape(g.Ops, ink, clip.Outline{Path: shaper.Shape(glyphs)}.Op())
		shaper.Bitmaps(glyphs).Add(g.Ops)
		tr.Pop()
	}
	lo, hi := min(st.anchor, st.end), max(st.anchor, st.end)
	for y, line := range grid.Lines {
		if y >= st.size.Y {
			break
		}
		x := 0
		for _, r := range line {
			if x >= st.size.X {
				break
			}
			width := gridWidth(r)
			draw(r, image.Pt(x*st.cell.X, y*st.cell.Y), width*st.cell.X)
			x += width
		}
		start, stop := max(0, lo-y*grid.Cols), min(grid.Cols, hi-y*grid.Cols)
		if start < stop {
			paint.FillShape(g.Ops, color.NRGBA{67, 137, 235, 110}, clip.Rect(image.Rect(start*st.cell.X, y*st.cell.Y, stop*st.cell.X, (y+1)*st.cell.Y)).Op())
		}
	}
	var pos image.Point
	if cur := grid.Cursor; cur != nil {
		pos = image.Pt(cur.X*st.cell.X, cur.Y*st.cell.Y)
		if g.Focused(st) && len(st.preedit) == 0 {
			rect := image.Rectangle{Min: pos, Max: pos.Add(st.cell)}
			ink := fg
			switch cur.Shape {
			case "bar":
				rect.Max.X = rect.Min.X + max(1, g.Dp(2))
			case "underline":
				rect.Min.Y = rect.Max.Y - max(1, g.Dp(2))
			default:
				ink.A = 144
			}
			paint.FillShape(g.Ops, ink, clip.Rect(rect).Op())
		}
	}
	if !g.Focused(st) {
		return
	}
	var mark image.Rectangle
	if len(st.preedit) > 0 {
		width := len(st.preedit) * st.cell.X
		pos.X = max(0, min(pos.X, g.Constraints.Max.X-width))
		draw(gopage.Run{Text: string(st.preedit), Width: 1, Underline: true, BG: "#254f85", FG: "#ffffff"}, pos, width)
		mark = image.Rectangle{Min: pos, Max: pos.Add(image.Pt(width, st.cell.Y))}
		pos.X += st.caret * st.cell.X
	}
	g.Execute(key.SnippetCmd{Tag: st, Snippet: key.Snippet{Range: key.Range{End: len(st.preedit)}, Text: string(st.preedit)}})
	g.Execute(key.SelectionCmd{
		Tag: st, Range: key.Range{Start: st.caret, End: st.caret},
		Caret:             key.Caret{Pos: layout.FPt(pos.Add(image.Pt(0, base))), Ascent: float32(base), Descent: float32(st.cell.Y - base)},
		CompositionBounds: mark,
	})
}

// A selection uses a half-open range in cells, not bytes or code points.
func (st *gridState) selection(grid *gopage.Grid) string {
	lo, hi := min(st.anchor, st.end), max(st.anchor, st.end)
	if lo >= hi || grid.Cols < 1 {
		return ""
	}
	var b strings.Builder
	for y := lo / grid.Cols; y < len(grid.Lines) && y*grid.Cols < hi; y++ {
		if y != lo/grid.Cols {
			b.WriteByte('\n')
		}
		var line strings.Builder
		start := y * grid.Cols
		for _, r := range grid.Lines[y] {
			if start >= hi {
				break
			}
			end := start + gridWidth(r)
			if end > lo {
				if r.Width != 1 || lo <= start && hi >= end {
					line.WriteString(r.Text)
				} else {
					chars := []rune(r.Text)
					line.WriteString(string(chars[max(lo-start, 0):min(hi-start, len(chars))]))
				}
			}
			start = end
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
	}
	return b.String()
}

func (st *gridState) input(g layout.Context, n *Node, send func(Event)) {
	const mods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModCommand | key.ModSuper
	filters := []event.Filter{
		key.FocusFilter{Target: st}, transfer.TargetFilter{Target: st, Type: "application/text"},
		pointer.Filter{Target: st, Kinds: pointer.Press | pointer.Release | pointer.Drag | pointer.Cancel | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -10000, Max: 10000}},
		key.Filter{Focus: st, Name: key.NameTab, Optional: mods}, key.Filter{Focus: st, Optional: mods},
	}
	emit := func(e Event) { e.ID = n.ID; send(e) }
	// Edits and their composition ranges arrive separately. Keep marked text
	// local and forward only a committed edit, before the next special key.
	flush := func() {
		if !st.composing && len(st.preedit) > 0 {
			if g.Focused(st) {
				emit(Event{Type: "text", Value: string(st.preedit)})
			}
			st.preedit = nil
			st.caret = 0
		}
	}
	for {
		ev, ok := g.Event(filters...)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			st.composing, st.paste = false, false
			st.preedit, st.caret = nil, 0
			if e.Focus {
				g.Execute(key.SoftKeyboardCmd{Show: true})
			}
		case pointer.Event:
			st.pointer(g, n.Grid, e, emit)
		case key.EditEvent:
			if !g.Focused(st) {
				continue
			}
			flush()
			first := max(0, min(e.Range.Start, len(st.preedit)))
			last := max(first, min(e.Range.End, len(st.preedit)))
			text := []rune(e.Text)
			st.preedit = slices.Replace(st.preedit, first, last, text...)
			st.caret = first + len(text)
			st.anchor, st.end = 0, 0
		case key.CompositionEvent:
			st.composing = e.Start >= 0 && e.End > e.Start
		case key.SelectionEvent:
			st.caret = max(0, min(len(st.preedit), e.End))
		case key.Event:
			if !g.Focused(st) || e.State != key.Press || st.composing {
				continue
			}
			flush()
			shortcut := e.Modifiers == key.ModShortcut || e.Modifiers == key.ModCtrl|key.ModShift
			switch {
			case shortcut && e.Name == "V":
				st.paste = true
				g.Execute(clipboard.ReadCmd{Tag: st})
			case shortcut && e.Name == "C" && st.anchor != st.end:
				if value := st.selection(n.Grid); value != "" {
					g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(value))})
				}
				st.anchor, st.end = 0, 0
			case gridKey(e):
				st.anchor, st.end = 0, 0
				emit(Event{Type: "key", Key: string(e.Name), Mods: e.Modifiers.String()})
			}
		case transfer.DataEvent:
			if !st.paste || !g.Focused(st) {
				continue
			}
			st.paste = false
			data := e.Open()
			b, err := io.ReadAll(io.LimitReader(data, (8<<10)+1))
			data.Close()
			if err == nil && len(b) > 0 && len(b) <= 8<<10 && utf8.Valid(b) {
				emit(Event{Type: "paste", Value: string(b)})
			}
		}
	}
	flush()
}

func gridKey(e key.Event) bool {
	switch e.Name {
	case key.NameShift, key.NameAlt, key.NameCtrl, key.NameCommand, key.NameSuper, "":
		return false
	case key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow,
		key.NameReturn, key.NameEnter, key.NameTab, key.NameEscape, key.NameHome, key.NameEnd,
		key.NamePageUp, key.NamePageDown, key.NameDeleteBackward, key.NameDeleteForward,
		key.NameF1, key.NameF2, key.NameF3, key.NameF4, key.NameF5, key.NameF6,
		key.NameF7, key.NameF8, key.NameF9, key.NameF10, key.NameF11, key.NameF12:
		return true
	}
	// Unmodified printable input is delivered as EditEvent, including Space.
	return e.Modifiers&(key.ModCtrl|key.ModAlt) != 0
}

func (st *gridState) pointer(g layout.Context, grid *gopage.Grid, e pointer.Event, emit func(Event)) {
	x := max(0, min(grid.Cols-1, int(e.Position.X)/st.cell.X))
	y := max(0, min(grid.Rows-1, int(e.Position.Y)/st.cell.Y))
	index := y*grid.Cols + max(0, min(grid.Cols, (int(e.Position.X)+st.cell.X/2)/st.cell.X))
	mouse := grid.Mouse && !e.Modifiers.Contain(key.ModShift)
	report := func(action, button string) {
		emit(Event{Type: "mouse", Key: action, Value: button, Mods: e.Modifiers.String(), X: float64(x), Y: float64(y)})
	}
	switch e.Kind {
	case pointer.Press:
		g.Execute(key.FocusCmd{Tag: st})
		st.anchor, st.end = index, index
		if mouse {
			switch {
			case e.Buttons.Contain(pointer.ButtonSecondary):
				st.button = "right"
			case e.Buttons.Contain(pointer.ButtonTertiary):
				st.button = "middle"
			default:
				st.button = "left"
			}
			report("press", st.button)
		} else if e.Buttons.Contain(pointer.ButtonPrimary) {
			st.drag = true
		}
	case pointer.Drag, pointer.Release, pointer.Cancel:
		if st.drag && e.Kind != pointer.Cancel {
			st.end = index
		}
		if st.button != "" && grid.Mouse {
			if e.Kind == pointer.Drag {
				report("move", st.button)
			} else {
				report("release", st.button)
			}
		}
		if e.Kind != pointer.Drag {
			st.drag = false
			st.button = ""
		}
	case pointer.Scroll:
		st.scroll += e.Scroll.Y / float32(st.cell.Y)
		rows := int(st.scroll)
		st.scroll -= float32(rows)
		if rows == 0 {
			return
		}
		st.anchor, st.end = 0, 0
		if mouse {
			if rows < 0 {
				report("press", "wheelUp")
			} else {
				report("press", "wheelDown")
			}
		} else {
			emit(Event{Type: "scroll", Y: float64(max(-140, min(140, rows)))})
		}
	}
}

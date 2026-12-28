package pages

import (
	"image"
	"image/color"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Both the workbench and Settings must keep one available pane visible.
func (d *Desktop) paneControls() ([3]*bool, int) {
	hidden := [3]*bool{&d.prefs.HideLeft, &d.prefs.HideCenter, nil}
	if len(d.uiItems(UIRight)) != 0 {
		hidden[2] = &d.prefs.HideRight
	}
	visible := 0
	for _, hide := range hidden {
		if hide != nil && !*hide {
			visible++
		}
	}
	return hidden, visible
}

// Pane indexes are always left, center, right, even with the center hidden.
type paneGeometry struct {
	size           image.Point
	scale          float32
	visible        [3]bool
	gap            int
	width, minimum [3]int
}

func measurePanes(g C, p preferences, panes [3]W) paneGeometry {
	m := paneGeometry{size: g.Constraints.Max, scale: g.Metric.PxPerDp}
	limits := [3]int{g.Dp(180), g.Dp(330), g.Dp(260)}
	count, minimum := 0, 0
	for i, pane := range panes {
		if pane != nil {
			count++
			m.visible[i] = true
			m.minimum[i] = limits[i]
			minimum += limits[i]
		}
	}
	if count == 1 {
		for i, visible := range m.visible {
			if visible {
				m.width[i] = m.size.X
			}
		}
		return m
	}
	m.gap = min(g.Dp(8), m.size.X/(count*2))
	available := m.size.X - (count-1)*m.gap
	if available < minimum {
		// A transient window smaller than the supported minimum still has to fit.
		remaining := available
		for i, v := range m.minimum {
			if v > 0 {
				m.width[i] = remaining * v / minimum
				remaining -= m.width[i]
				minimum -= v
			}
		}
		m.minimum = m.width
		return m
	}
	left, right := g.Dp(unit.Dp(p.LeftWidth)), g.Dp(unit.Dp(p.RightWidth))
	if left == 0 {
		left = min(g.Dp(254), m.size.X*205/1000)
		if !m.visible[2] {
			left = min(g.Dp(300), m.size.X/5)
		}
	}
	if right == 0 {
		right = min(g.Dp(362), m.size.X*29/100)
	}
	if !m.visible[1] {
		ratio := p.PairRatio
		if ratio == 0 {
			ratio = float32(left) / float32(left+right)
		}
		left = int(math.Round(float64(ratio) * float64(available)))
	}
	if m.visible[0] {
		m.width[0] = min(max(left, m.minimum[0]), available-m.minimum[1]-m.minimum[2])
	}
	if !m.visible[1] {
		m.width[2] = available - m.width[0]
	} else {
		if m.visible[2] {
			m.width[2] = min(max(right, m.minimum[2]), available-m.width[0]-m.minimum[1])
		}
		m.width[1] = available - m.width[0] - m.width[2]
	}
	return m
}

type paneDivider struct{ hover bool }

type paneSplitter struct {
	dividers [2]paneDivider
	active   *paneDivider
	id       pointer.ID
	start    paneGeometry
	origin   float32
	delta    int
}

func (s *paneSplitter) update(g C, d *Desktop, panes [3]W, m *paneGeometry, a, b int) {
	h := &s.dividers[a]
	f := pointer.Filter{Target: h, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Enter | pointer.Leave | pointer.Cancel}
	for {
		raw, ok := g.Event(f)
		if !ok {
			break
		}
		e := raw.(pointer.Event)
		switch e.Kind {
		case pointer.Enter, pointer.Leave:
			h.hover = e.Kind == pointer.Enter
		case pointer.Press:
			if s.active == nil && (e.Source == pointer.Touch || e.Buttons.Contain(pointer.ButtonPrimary)) {
				s.active, s.id, s.start, s.origin, s.delta = h, e.PointerID, *m, e.Position.X, 0
				g.Execute(pointer.GrabCmd{Tag: h, ID: s.id})
			}
		case pointer.Cancel:
			h.hover = false
			if s.active == h {
				s.active = nil
			}
		case pointer.Drag, pointer.Release:
			if s.active != h || e.PointerID != s.id {
				continue
			}
			dx := int(math.Round(float64(e.Position.X - s.origin)))
			s.delta = min(max(dx, m.minimum[a]-s.start.width[a]), s.start.width[b]-m.minimum[b])
			if e.Kind == pointer.Release {
				s.active = nil
				if s.delta == 0 {
					continue
				}
				switch {
				case a == 0 && b == 2:
					d.prefs.PairRatio = float32(m.width[0]+s.delta) / float32(m.width[0]+m.width[2])
				case a == 0:
					d.prefs.LeftWidth = float32(g.Metric.PxToDp(m.width[0] + s.delta))
					// A previously clamped right pane must not jump when the left one shrinks.
					if measurePanes(g, d.prefs, panes).width[2] != m.width[2] {
						d.prefs.RightWidth = float32(g.Metric.PxToDp(m.width[2]))
					}
				default:
					d.prefs.RightWidth = float32(g.Metric.PxToDp(m.width[2] - s.delta))
				}
				d.savePrefs()
				*m = measurePanes(g, d.prefs, panes)
			}
		}
	}
	if s.active == h {
		m.width[a] += s.delta
		m.width[b] -= s.delta
	}
}

func (s *paneSplitter) layout(g C, d *Desktop, panes [3]W) D {
	m := measurePanes(g, d.prefs, panes)
	if s.active != nil && s.start != m {
		s.active = nil
	}
	prev := -1
	for i, pane := range panes {
		if pane == nil {
			continue
		}
		if prev >= 0 {
			s.update(g, d, panes, &m, prev, i)
		}
		prev = i
	}
	x := 0
	for i, pane := range panes {
		if pane == nil {
			continue
		}
		cell := g
		cell.Constraints = layout.Exact(image.Pt(m.width[i], m.size.Y))
		offset := op.Offset(image.Pt(x, 0)).Push(g.Ops)
		bounds := clip.Rect{Max: cell.Constraints.Max}.Push(g.Ops)
		markDragPane(cell, i)
		pane(cell)
		bounds.Pop()
		offset.Pop()
		x += m.width[i]
		if i == prev {
			break
		}
		// Clip without translating the pointer tag, so dragging uses a fixed origin.
		h := &s.dividers[i]
		area := clip.Rect(image.Rect(x, 0, x+m.gap, m.size.Y)).Push(g.Ops)
		event.Op(g.Ops, h)
		pointer.CursorColResize.Add(g.Ops)
		border := "panel.border"
		if i == 0 {
			border = "sideBar.border"
		}
		tint, width := d.color(border, color.NRGBA{}), 1
		if h.hover || s.active == h {
			tint = d.colors.shade(0xb5bab9, d.colors.Muted)
			if s.active == h {
				tint, width = d.colors.Accent, g.Dp(2)
			}
			tint = d.color("sash.hoverBorder", tint)
		}
		if tint.A != 0 {
			center := x + (m.gap-width)/2
			paint.FillShape(g.Ops, tint, clip.Rect(image.Rect(center, 0, center+width, m.size.Y)).Op())
		}
		area.Pop()
		x += m.gap
	}
	return D{Size: m.size}
}

package pages

import (
	"image"
	"image/color"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// A pass-through listener keeps the ordinary primary click and list scrolling.
// Each row identifies the target. The enclosing listener supplies tree coordinates.
func secondaryPress(g C, tag event.Tag, size image.Point) (image.Point, bool) {
	area := clip.Rect{Max: size}.Push(g.Ops)
	pass := pointer.PassOp{}.Push(g.Ops)
	event.Op(g.Ops, tag)
	pass.Pop()
	area.Pop()
	for {
		ev, ok := g.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			return image.Point{}, false
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			return e.Position.Round(), true
		}
	}
}

type contextAction struct {
	id, title, shortcut string
	icon                *widget.Icon
	pluginIcon          string
	danger              bool
	run                 func()
}

type contextMenu struct {
	visible bool
	pos     image.Point
	cursor  int
	list    layout.List
}

func (m *contextMenu) openAt(g C, pos image.Point) {
	m.visible, m.pos, m.cursor = true, pos, -1
	m.list = layout.List{Axis: layout.Vertical}
	g.Execute(key.FocusCmd{Tag: &m.cursor})
	g.Execute(op.InvalidateCmd{})
}

func (m *contextMenu) close() { m.visible = false }

func (m *contextMenu) draw(g C, d *Desktop, items []contextAction) {
	if !m.visible {
		return
	}
	if !g.Enabled() || len(items) == 0 {
		m.close()
		return
	}
	invoke := func(a contextAction) {
		m.close()
		if a.run != nil {
			a.run()
		}
		d.invalidate()
	}
	for {
		evt, ok := g.Event(key.FocusFilter{Target: &m.cursor}, pointer.Filter{Target: &m.visible, Kinds: pointer.Press}, pointer.Filter{Target: &m.pos, Kinds: pointer.Move},
			key.Filter{Focus: &m.cursor, Name: key.NameEscape}, key.Filter{Focus: &m.cursor, Name: key.NameReturn}, key.Filter{Focus: &m.cursor, Name: key.NameEnter},
			key.Filter{Focus: &m.cursor, Name: key.NameUpArrow}, key.Filter{Focus: &m.cursor, Name: key.NameDownArrow})
		if !ok {
			break
		}
		switch e := evt.(type) {
		case pointer.Event:
			if e.Kind == pointer.Move {
				m.cursor = -1
			}
			if e.Kind == pointer.Press {
				invoke(contextAction{})
				return
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameEscape:
				invoke(contextAction{})
				return
			case key.NameReturn, key.NameEnter:
				if m.cursor >= 0 && m.cursor < len(items) && items[m.cursor].run != nil {
					invoke(items[m.cursor])
					return
				}
			default:
				step := 1
				if e.Name == key.NameUpArrow {
					step = -1
					if m.cursor < 0 {
						m.cursor = 0
					}
				}
				for range items {
					m.cursor = (m.cursor + step + len(items)) % len(items)
					if items[m.cursor].run != nil {
						break
					}
				}
				if m.cursor < m.list.Position.First || m.cursor >= m.list.Position.First+m.list.Position.Count-1 {
					m.list.ScrollTo(m.cursor)
				}
				d.invalidate()
			}
		}
	}
	rowHeight, sep := max(g.Dp(28), g.Sp(24)), g.Dp(9)
	gap := g.Dp(4)
	size := image.Pt(max(g.Dp(184), g.Sp(166)), 2*g.Dp(4))
	for _, a := range items {
		if a.id == "" {
			size.Y += sep
			continue
		}
		size.Y += rowHeight
		if a.shortcut != "" {
			size.X = max(size.X, g.Sp(246))
		}
		if d.button(a.id).Clicked(g) && a.run != nil {
			invoke(a)
			return
		}
	}
	bounds := image.Rectangle{Max: g.Constraints.Max}.Inset(gap)
	if bounds.Empty() {
		return
	}
	size.X, size.Y = min(size.X, bounds.Dx()), min(size.Y, bounds.Dy())
	pos := m.pos
	if pos.Y+size.Y > bounds.Max.Y && pos.Y-size.Y >= gap {
		pos.Y -= size.Y
	}
	pos.X = min(max(pos.X, gap), bounds.Max.X-size.X)
	pos.Y = min(max(pos.Y, gap), bounds.Max.Y-size.Y)
	// Defer lifts the popup out of list and editor clips. The dismissal layer
	// consumes the first outside press without activating the underlying control.
	record := op.Record(g.Ops)
	shield := clip.Rect(image.Rect(-1e6, -1e6, 1e6, 1e6)).Push(g.Ops)
	event.Op(g.Ops, &m.visible)
	shield.Pop()
	offset := op.Offset(pos).Push(g.Ops)
	outer := image.Rectangle{Max: size}
	for i := 12; i > 0; i-- {
		r := outer.Inset(-g.Dp(unit.Dp(i))).Add(image.Pt(0, g.Dp(4)))
		paint.FillShape(g.Ops, color.NRGBA{A: uint8(1 + (12-i)/2)}, clip.UniformRRect(r, g.Dp(unit.Dp(8+i))).Op(g.Ops))
	}
	region := clip.UniformRRect(outer, g.Dp(8)).Push(g.Ops)
	event.Op(g.Ops, &m.cursor)
	g.Constraints = layout.Exact(size)
	border := widget.Border{Color: d.color("menu.border", d.colors.Border), Width: 1, CornerRadius: 8}
	bg := d.color("menu.background", d.colors.Surface)
	border.Layout(g, box(bg, 8, inset(4, 4, func(g C) D {
		return m.list.Layout(g, len(items), func(g C, i int) D {
			a := items[i]
			g.Constraints.Min.X = g.Constraints.Max.X
			if a.id == "" {
				g.Constraints.Min.Y, g.Constraints.Max.Y = sep, sep
				return inset(6, 0, func(g C) D {
					return layout.W.Layout(g, func(g C) D {
						g.Constraints.Min = image.Pt(g.Constraints.Max.X, 1)
						fill(g, d.color("menu.separatorBackground", d.colors.Border), 0)
						return D{Size: g.Constraints.Min}
					})
				})(g)
			}
			g.Constraints.Min.Y, g.Constraints.Max.Y = rowHeight, rowHeight
			b := d.button(a.id)
			fg, back := d.color("menu.foreground", d.colors.Text), color.NRGBA{}
			hint := d.colors.Muted
			hot := i == m.cursor || m.cursor < 0 && b.Hovered()
			if a.danger {
				fg = d.color("errorForeground", d.colors.Danger)
			}
			if a.run == nil {
				g = g.Disabled()
				fg = hint
				fg.A, hint.A = 145, 145
			} else if hot && a.danger {
				back = fg
				back.A = 28
				hint = fg
			} else if hot {
				back = d.color("menu.selectionBackground", d.colors.Selection)
				fg = d.color("menu.selectionForeground", d.colors.Text)
				hint = fg
			}
			return b.Layout(g, func(g C) D {
				semantic.Button.Add(g.Ops)
				semantic.DescriptionOp(a.title).Add(g.Ops)
				semantic.EnabledOp(a.run != nil).Add(g.Ops)
				semantic.SelectedOp(hot && a.run != nil).Add(g.Ops)
				if a.run != nil {
					pointer.CursorPointer.Add(g.Ops)
				}
				var cells []layout.FlexChild
				if a.icon != nil && size.X >= g.Dp(135) {
					tint := hint
					if hot || a.danger {
						tint = fg
					}
					cells = append(cells, fixed(d.pluginIcons.widget(a.pluginIcon, 16, glyph(a.icon, 16, tint))))
				}
				cells = append(cells, grow(d.singleLine(a.title, fg)))
				if a.shortcut != "" && size.X >= g.Sp(228) {
					cells = append(cells, fixed(d.label(a.shortcut, 12, hint, false)))
				}
				return box(back, 6, inset(8, 0, func(g C) D { return layout.Center.Layout(g, row(8, cells...)) }))(g)
			})
		})
	})))
	pass := pointer.PassOp{}.Push(g.Ops)
	event.Op(g.Ops, &m.pos)
	pass.Pop()
	region.Pop()
	offset.Pop()
	op.Defer(g.Ops, record.Stop())
	if !g.Focused(&m.cursor) {
		g.Execute(key.FocusCmd{Tag: &m.cursor})
	}
}

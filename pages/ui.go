package pages

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type C = layout.Context
type D = layout.Dimensions
type W = layout.Widget

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{R: byte(v >> 16), G: byte(v >> 8), B: byte(v), A: 255}
}
func fill(g C, c color.NRGBA, r unit.Dp) {
	paint.FillShape(g.Ops, c, clip.UniformRRect(image.Rectangle{Max: g.Constraints.Min}, g.Dp(r)).Op(g.Ops))
}
func box(c color.NRGBA, r unit.Dp, child W) W {
	return func(g C) D {
		return layout.Background{}.Layout(g, func(g C) D { fill(g, c, r); return D{Size: g.Constraints.Min} }, child)
	}
}
func inset(x, y unit.Dp, w W) W {
	return func(g C) D { return layout.Inset{Left: x, Right: x, Top: y, Bottom: y}.Layout(g, w) }
}
func col(gap unit.Dp, children ...layout.FlexChild) W {
	return func(g C) D { return layout.Flex{Axis: layout.Vertical, Gap: g.Dp(gap)}.Layout(g, children...) }
}
func row(gap unit.Dp, children ...layout.FlexChild) W {
	return func(g C) D { return layout.Flex{Alignment: layout.Middle, Gap: g.Dp(gap)}.Layout(g, children...) }
}
func fixed(w W) layout.FlexChild { return layout.Rigid(w) }
func grow(w W) layout.FlexChild  { return layout.Flexed(1, w) }
func (d *Desktop) rule(g C) D {
	g.Constraints.Min = image.Pt(g.Constraints.Max.X, 1)
	fill(g, d.colors.Border, 0)
	return D{Size: g.Constraints.Min}
}
func (d *Desktop) label(s string, size unit.Sp, c color.NRGBA, bold bool) W {
	return func(g C) D {
		l := material.Label(d.Theme, size, s)
		l.Color = c
		if bold {
			l.Font.Weight = font.Bold
		}
		l.Font = d.textFont(l.Font)
		return l.Layout(g)
	}
}
func (d *Desktop) title(s string) W { return d.label(s, 18, d.colors.Text, true) }
func (d *Desktop) sub(s string) W   { return d.label(s, 13, d.colors.Muted, false) }

func (d *Desktop) button(id string) *widget.Clickable {
	b := d.buttons[id]
	if b == nil {
		b = new(widget.Clickable)
		d.buttons[id] = b
	}
	return b
}

func (d *Desktop) action(id, label string, primary, enabled bool, fn func()) W {
	return func(g C) D {
		b := d.button(id)
		if !enabled {
			g = g.Disabled()
		}
		if b.Clicked(g) && enabled {
			fn()
			d.invalidate()
		}
		style := material.Button(d.Theme, b, label)
		style.Font = d.textFont(style.Font)
		style.TextSize = 13
		style.Inset = layout.Inset{Top: 7, Bottom: 7, Left: 11, Right: 11}
		style.CornerRadius = 7
		if primary {
			style.Color = d.color("button.foreground", style.Color)
			style.Background = d.color("button.background", style.Background)
			if b.Hovered() && enabled {
				style.Background = d.color("button.hoverBackground", style.Background)
			}
		} else {
			style.Color = d.color("button.secondaryForeground", d.colors.Text)
			style.Background = d.color("button.secondaryBackground", d.colors.shade(0xedeef0, d.colors.Selection))
			if b.Hovered() && enabled {
				style.Background = d.color("button.secondaryHoverBackground", style.Background)
			}
		}
		return style.Layout(g)
	}
}
func (d *Desktop) field(e *widget.Editor, hint string) W {
	return func(g C) D {
		edge := d.color("input.border", d.colors.Border)
		if g.Focused(e) {
			edge = d.color("focusBorder", d.colors.Accent)
		}
		editor := material.Editor(d.Theme, e, hint)
		editor.Font = d.textFont(editor.Font)
		editor.Color = d.color("input.foreground", d.colors.Text)
		editor.HintColor = d.color("input.placeholderForeground", d.colors.Muted)
		bg := d.color("input.background", d.colors.Surface)
		return box(edge, 8, inset(1, 1, box(bg, 7, inset(10, 8, editor.Layout))))(g)
	}
}

package nativevue

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func cssDP(value string, fallback unit.Dp) unit.Dp {
	d := cssLength(value, -1, -1, -1, 14, -1)
	if d < 0 {
		return fallback
	}
	return min(4096, d)
}

func uiColor(v string, fallback color.NRGBA) color.NRGBA {
	return cssColor(v, fallback, fallback)
}

// Keep spaces inside calc(), minmax() and color-mix() in the same token.
func cssWords(value string, limit int) []string {
	var words []string
	for value = strings.TrimSpace(value); value != "" && len(words) < limit; {
		end := cssBreak(value, " \t\r\n")
		words = append(words, value[:end])
		value = strings.TrimSpace(value[end:])
	}
	return words
}

func cssSides(st map[string]string, prop string) [4]string {
	var sides [4]string
	v := cssWords(st[prop], 5)
	switch len(v) {
	case 1:
		sides = [4]string{v[0], v[0], v[0], v[0]}
	case 2:
		sides = [4]string{v[0], v[1], v[0], v[1]}
	case 3:
		sides = [4]string{v[0], v[1], v[2], v[1]}
	case 4:
		copy(sides[:], v)
	}
	for i, axis := range []string{"-block", "-inline"} {
		if pair := cssWords(st[prop+axis], 2); len(pair) > 0 {
			sides[i] = pair[0]
			sides[i+2] = pair[len(pair)-1]
		}
	}
	for i, side := range []string{"-top", "-right", "-bottom", "-left"} {
		if v := st[prop+side]; v != "" {
			sides[i] = v
		}
	}
	return sides
}
func autoMargin(st map[string]string) (bool, bool) {
	if st["margin-left"] != "auto" && st["margin-right"] != "auto" && !strings.Contains(st["margin"], "auto") && !strings.Contains(st["margin-inline"], "auto") {
		return false, false
	}
	m := cssSides(st, "margin")
	return m[3] == "auto", m[1] == "auto"
}
func (s *scene) length(g layout.Context, v string, basis int, fallback unit.Dp) unit.Dp {
	if v == "" {
		return fallback
	}
	return cssLength(v, g.Metric.PxToDp(basis), g.Metric.PxToDp(s.width), g.Metric.PxToDp(s.height), s.textRem(), fallback)
}
func (s *scene) inset(g layout.Context, st map[string]string, prop string, base layout.Inset) layout.Inset {
	values := cssSides(st, prop)
	for i, p := range []*unit.Dp{&base.Top, &base.Right, &base.Bottom, &base.Left} {
		*p = s.length(g, values[i], g.Constraints.Max.X, *p)
	}
	return base
}

func (s *scene) boxSize(g layout.Context, st map[string]string, field bool) layout.Constraints {
	c := g.Constraints
	for _, axis := range []struct {
		name   string
		lo, hi *int
		basis  int
	}{
		{"width", &c.Min.X, &c.Max.X, c.Max.X}, {"height", &c.Min.Y, &c.Max.Y, min(s.height, c.Max.Y)},
	} {
		name := axis.name
		px := func(v string) int {
			d := s.length(g, v, axis.basis, -1)
			if d < 0 {
				return -1
			}
			return g.Dp(d)
		}
		lo, hi := *axis.lo, *axis.hi
		if v := px(st["max-"+name]); v >= 0 {
			hi = min(hi, v)
		}
		if v := px(st[name]); v >= 0 {
			lo = min(hi, v)
			hi = lo
		} else if st[name] == "fit-content" || st[name] == "max-content" {
			lo = 0
		}
		lower := px(st["min-"+name])
		if field && name == "height" && lower < 0 && st[name] == "" && st["padding"] == "" {
			lower = g.Dp(26)
		}
		if lower > 0 {
			hi = min(*axis.hi, max(hi, lower))
			lo = max(lo, lower)
		}
		*axis.lo, *axis.hi = min(lo, hi), hi
	}
	return c
}

// Gio's Inset preserves a loose minimum, while CSS sizes the full box.
// Deduct padding from both ends of the content constraint before measuring.
func padded(g layout.Context, pad layout.Inset, body layout.Widget) layout.Dimensions {
	g.Constraints.Min.X = max(0, g.Constraints.Min.X-g.Dp(pad.Left)-g.Dp(pad.Right))
	g.Constraints.Min.Y = max(0, g.Constraints.Min.Y-g.Dp(pad.Top)-g.Dp(pad.Bottom))
	return pad.Layout(g, body)
}

func (s *scene) box(g layout.Context, n *Node, bg color.NRGBA, focus bool, body layout.Widget) layout.Dimensions {
	st := n.Style
	field := n.Tag == "input" || n.Tag == "textarea" || n.Tag == "select" || n.Tag == "button"
	var pad layout.Inset
	var radius unit.Dp
	if field {
		pad = layout.Inset{Top: 5, Bottom: 5, Left: 8, Right: 8}
		radius = 5
	}
	pad = s.inset(g, st, "padding", pad)
	return padded(g, s.inset(g, st, "margin", layout.Inset{}), func(g layout.Context) layout.Dimensions {
		g.Constraints = s.boxSize(g, st, field)
		rec := op.Record(g.Ops)
		d := padded(g, pad, body)
		call := rec.Stop()
		d.Size = g.Constraints.Constrain(d.Size)
		if d.Size.X <= 0 || d.Size.Y <= 0 {
			return d
		}
		side := min(d.Size.X, d.Size.Y)
		r := clip.UniformRRect(image.Rectangle{Max: d.Size}, min(g.Dp(radius), side/2))
		if st["border-radius"] != "" {
			radii := cssSides(st, "border-radius")
			for i, target := range []*int{&r.NW, &r.NE, &r.SE, &r.SW} {
				*target = min(g.Dp(s.length(g, radii[i], side, radius)), side/2)
			}
		}
		fg := uiColor(st["color"], s.theme.Fg)
		shadow := st["box-shadow"]
		inset := strings.HasPrefix(shadow, "inset ")
		if shadow != "" && !inset {
			s.shadow(g, r, shadow, fg)
		}
		if bg.A > 0 {
			paint.FillShape(g.Ops, bg, r.Op(g.Ops))
		}
		if inset {
			s.shadow(g, r, shadow, fg)
		}
		if st["overflow"] == "hidden" || st["overflow"] == "clip" {
			stack := r.Push(g.Ops)
			call.Add(g.Ops)
			stack.Pop()
		} else {
			call.Add(g.Ops)
		}
		edge := s.theme.Fg
		edge.A = 54
		border := st["border"]
		if focus && st["outline"] != "none" {
			border = st["outline"]
			edge = s.theme.ContrastBg
		}
		if strings.Contains(border, "solid") || (border == "" && (focus || field && n.Tag != "button")) {
			w, ink := borderInk(g, border, fg, edge)
			if !focus {
				ink = cssColor(st["border-color"], fg, ink)
				w = g.Dp(cssDP(st["border-width"], g.Metric.PxToDp(w)))
			}
			if ink.A > 0 && w > 0 {
				paint.FillShape(g.Ops, ink, clip.Stroke{Path: r.Path(g.Ops), Width: float32(w)}.Op())
			}
		}
		for i, side := range []string{"border-top", "border-right", "border-bottom", "border-left"} {
			if b := st[side]; strings.Contains(b, "solid") {
				w, ink := borderInk(g, b, fg, fg)
				ink = cssColor(st[side+"-color"], fg, cssColor(st["border-color"], fg, ink))
				rect := image.Rectangle{Max: d.Size}
				switch i {
				case 0:
					rect.Max.Y = min(w, d.Size.Y)
				case 1:
					rect.Min.X = max(0, d.Size.X-w)
				case 2:
					rect.Min.Y = max(0, d.Size.Y-w)
				case 3:
					rect.Max.X = min(w, d.Size.X)
				}
				if ink.A > 0 && !rect.Empty() {
					paint.FillShape(g.Ops, ink, clip.Rect(rect).Op())
				}
			}
		}
		return d
	})
}
func (s *scene) shadow(g layout.Context, rect clip.RRect, value string, fg color.NRGBA) {
	parts := cssWords(value, 5)
	if len(parts) != 4 {
		return
	}
	if parts[0] == "inset" {
		x, y := g.Dp(cssDP(parts[1], 0)), g.Dp(cssDP(parts[2], 0))
		if x == 0 && y == 0 {
			return
		}
		bounds := rect.Rect
		if x > 0 {
			bounds.Max.X = min(x, bounds.Max.X)
		} else if x < 0 {
			bounds.Min.X = max(0, bounds.Max.X+x)
		}
		if y > 0 {
			bounds.Max.Y = min(y, bounds.Max.Y)
		} else if y < 0 {
			bounds.Min.Y = max(0, bounds.Max.Y+y)
		}
		paint.FillShape(g.Ops, cssColor(parts[3], fg, color.NRGBA{}), clip.Rect(bounds).Op())
		return
	}
	ink := cssColor(parts[3], fg, color.NRGBA{})
	if ink.A == 0 {
		return
	}
	dx, dy := g.Dp(cssDP(parts[0], 0)), g.Dp(cssDP(parts[1], 0))
	blur := min(g.Dp(32), g.Dp(cssDP(parts[2], 0)))
	// Approximate one soft shadow with a bounded stack of rounded layers.
	layers := min(6, max(1, blur))
	ink.A = uint8((int(ink.A) + layers/2) / layers)
	for i := 0; i < layers; i++ {
		spread := i * blur / (layers * 2)
		bounds := rect.Rect.Add(image.Pt(dx, dy)).Inset(-spread)
		paint.FillShape(g.Ops, ink, clip.UniformRRect(bounds, rect.NW+spread).Op(g.Ops))
	}
}

func borderInk(g layout.Context, border string, fg, ink color.NRGBA) (int, color.NRGBA) {
	w := max(1, g.Dp(1))
	for _, v := range cssWords(border, 3) {
		if v == "solid" {
			continue
		}
		if width := cssDP(v, -1); width >= 0 {
			w = g.Dp(width)
		} else {
			ink = cssColor(v, fg, ink)
		}
	}
	return w, ink
}

func background(n *Node, base, fg color.NRGBA) color.NRGBA {
	return cssColor(n.Style["background-color"], fg, cssColor(n.Style["background"], fg, base))
}

func (s *scene) fontSize(n *Node) unit.Sp {
	rem := s.textRem()
	size := rem
	switch n.Tag {
	case "small":
		size *= .87
	case "h1":
		size *= 1.45
	case "h2", "h3":
		size *= 1.2
	}
	return unit.Sp(max(6, min(128, cssLength(n.Style["font-size"], rem, -1, -1, rem, size))))
}

func (s *scene) label(g layout.Context, n *Node, fg color.NRGBA, value string, button bool) layout.Dimensions {
	if value == "" {
		return layout.Dimensions{Size: g.Constraints.Min}
	}
	label := material.Label(s.theme, s.fontSize(n), value)
	label.Color = fg
	s.styleLabel(n, &label)
	// Gio uses line height for baseline spacing. Reserve it for a single line too.
	if label.LineHeight > 0 {
		g.Constraints.Min.Y = min(g.Constraints.Max.Y, max(g.Constraints.Min.Y, g.Sp(label.LineHeight)))
	}
	if n.Style["white-space"] == "nowrap" || n.Style["text-overflow"] == "ellipsis" {
		label.MaxLines = 1
	}
	if n.Style["text-align"] == "center" || button && n.Style["text-align"] != "left" {
		label.Alignment = text.Middle
	}
	if n.Style["text-align"] == "right" {
		label.Alignment = text.End
	}
	if !button && !n.Events["click"] && (n.Tag == "pre" || n.Tag == "code" || n.Style["user-select"] == "text") {
		c := s.state(n)
		if c.selection == nil {
			c.selection = new(widget.Selectable)
		}
		label.State = c.selection
	}
	align := layout.W
	if label.Alignment == text.Middle {
		align = layout.Center
	} else if label.Alignment == text.End {
		align = layout.E
	}
	return align.Layout(g, label.Layout)
}

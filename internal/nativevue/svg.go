package nativevue

import (
	"cmp"
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

func svgValue(n *Node, key string) string {
	return cmp.Or(n.Style[key], n.Attr[key])
}

func svgNumber(n *Node, key string, fallback float32) float32 {
	return float32(cssDP(svgValue(n, key), unit.Dp(fallback)))
}

func svgColor(value string, fg color.NRGBA, alpha float32) color.NRGBA {
	c := cssColor(value, fg, color.NRGBA{})
	c.A = uint8(float32(c.A)*min(alpha, 1) + .5)
	return c
}

func svgShape(ops *op.Ops, n *Node, budget *int) (clip.PathSpec, bool) {
	switch n.Tag {
	case "rect":
		x, y := int(svgNumber(n, "x", 0)), int(svgNumber(n, "y", 0))
		w, h := int(svgNumber(n, "width", 0)), int(svgNumber(n, "height", 0))
		if w > 0 && h > 0 {
			return clip.UniformRRect(image.Rect(x, y, x+w, y+h), min(w/2, h/2, int(svgNumber(n, "rx", 0)))).Path(ops), true
		}
	case "ellipse":
		cx, cy := svgNumber(n, "cx", 0), svgNumber(n, "cy", 0)
		rx, ry := svgNumber(n, "rx", 0), svgNumber(n, "ry", 0)
		lo, hi := f32.Pt(cx-rx, cy-ry).Round(), f32.Pt(cx+rx, cy+ry).Round()
		if lo.X < hi.X && lo.Y < hi.Y {
			return clip.Ellipse{Min: lo, Max: hi}.Path(ops), true
		}
	case "circle":
		center := f32.Pt(svgNumber(n, "cx", 0), svgNumber(n, "cy", 0))
		radius := svgNumber(n, "r", 0)
		fraction := float32(1)
		if length := svgNumber(n, "pathLength", 0); length > 0 {
			r := svgReader(svgValue(n, "stroke-dasharray"))
			if dash, ok := r.number(); ok {
				fraction = min(1, dash/length)
			}
		}
		if radius > 0 && fraction > 0 {
			var p clip.Path
			p.Begin(ops)
			p.MoveTo(center.Add(f32.Pt(radius, 0)))
			p.ArcTo(center, center, 2*math.Pi*fraction)
			return p.End(), true
		}
	case "path":
		var p clip.Path
		p.Begin(ops)
		ok := svgPath(&p, n.Attr["d"], budget)
		return p.End(), ok
	}
	return clip.PathSpec{}, false
}

// Keep each label, shortcut and badge in the button's flex row so it can
// retain its own styling, grow factor and auto margins.
func (s *scene) svgButton(g layout.Context, n *Node, fg color.NRGBA, depth int) (layout.Dimensions, bool) {
	if len(n.Children) > 32 {
		return layout.Dimensions{}, false
	}
	var icon *Node
	visible := 0
	for _, ch := range n.Children {
		if !notDisplayed(ch) {
			visible++
			if ch.Tag == "svg" {
				icon = ch
			}
		}
	}
	if icon == nil {
		return layout.Dimensions{}, false
	}
	if visible == 1 {
		if icon.Style["color"] != n.Style["color"] {
			fg = uiColor(icon.Style["color"], fg)
		}
		// Icon-only buttons bypass node so a failed drawing can fall back
		// to the accessible name. Apply their CSS opacity here instead.
		if a := cssDP(icon.Style["opacity"], 1); a < 1 {
			defer paint.PushOpacity(g.Ops, float32(a)).Pop()
		}
		return s.svg(g, icon, fg)
	}
	children := make([]*Node, 0, visible)
	for _, ch := range n.Children {
		if !notDisplayed(ch) {
			children = append(children, ch)
		}
	}
	gap := s.length(g, cmp.Or(n.Style["column-gap"], n.Style["gap"]), g.Constraints.Max.X, 4)
	return s.line(g, n, children, fg, depth+1, true, gap, nil), true
}

func svgViewBox(v string) (box [4]float32) {
	r := svgReader(v)
	for i := range box {
		x, ok := r.number()
		if !ok {
			return [4]float32{}
		}
		box[i] = x
	}
	r.skip()
	if len(r) != 0 {
		return [4]float32{}
	}
	return box
}

// Inline icons only. No external resources, scripts or references are resolved.
func (s *scene) svg(g layout.Context, n *Node, fg color.NRGBA) (layout.Dimensions, bool) {
	if notDisplayed(n) || n.Tag != "svg" || len(n.Children) > 32 {
		return layout.Dimensions{}, false
	}
	var drawn bool
	dim := s.inset(g, n.Style, "margin", layout.Inset{}).Layout(g, func(g layout.Context) layout.Dimensions {
		d, ok := s.drawSVG(g, n, fg)
		drawn = ok
		return d
	})
	return dim, drawn
}

func (s *scene) drawSVG(g layout.Context, n *Node, fg color.NRGBA) (layout.Dimensions, bool) {
	w := float32(s.length(g, svgValue(n, "width"), g.Constraints.Max.X, 16))
	h := float32(s.length(g, svgValue(n, "height"), g.Constraints.Max.Y, 16))
	size := image.Pt(min(g.Constraints.Max.X, g.Dp(unit.Dp(min(w, 256)))), min(g.Constraints.Max.Y, g.Dp(unit.Dp(min(h, 256)))))
	box := [4]float32{0, 0, w, h}
	if v := cmp.Or(n.Attr["viewBox"], n.Attr["viewbox"]); v != "" {
		box = svgViewBox(v)
	}
	if size.X <= 0 || size.Y <= 0 || box[2] < 1 || box[3] < 1 {
		return layout.Dimensions{}, false
	}
	dims := layout.Dimensions{Size: g.Constraints.Constrain(size)}
	defer clip.Rect(image.Rectangle{Max: dims.Size}).Push(g.Ops).Pop()
	scale := min(float32(size.X)/box[2], float32(size.Y)/box[3])
	center := f32.Pt(float32(dims.Size.X)/2, float32(dims.Size.Y)/2)
	m := f32.AffineId().Offset(f32.Pt(-box[0]-box[2]/2, -box[1]-box[3]/2)).Scale(f32.Point{}, f32.Pt(scale, scale)).Offset(center)
	switch n.Style["transform"] {
	case "rotate(-90deg)":
		m = m.Rotate(center, -math.Pi/2)
	case "rotate(180deg)":
		m = m.Rotate(center, math.Pi)
	}
	defer op.Affine(m).Push(g.Ops).Pop()
	// CSS opacity is applied to the entire element by node or svgButton.
	opacity := float32(1)
	if n.Style["opacity"] == "" {
		opacity = min(1, svgNumber(n, "opacity", 1))
	}
	budget, drawn := 256, false
	for _, ch := range n.Children {
		if notDisplayed(ch) {
			continue
		}
		shape, ok := svgShape(g.Ops, ch, &budget)
		if !ok {
			continue
		}
		alpha := opacity * min(1, svgNumber(ch, "opacity", 1))
		ink := fg
		if ch.Style["color"] != n.Style["color"] {
			ink = uiColor(ch.Style["color"], fg)
		}
		fill := svgColor(cmp.Or(svgValue(ch, "fill"), svgValue(n, "fill"), "black"), ink, alpha)
		stroke := svgColor(cmp.Or(svgValue(ch, "stroke"), svgValue(n, "stroke")), ink, alpha)
		width := svgNumber(ch, "stroke-width", svgNumber(n, "stroke-width", 1))
		if fill.A > 0 {
			paint.FillShape(g.Ops, fill, clip.Outline{Path: shape}.Op())
			drawn = true
		}
		if stroke.A > 0 && width > 0 {
			paint.FillShape(g.Ops, stroke, clip.Stroke{Path: shape, Width: width}.Op())
			drawn = true
		}
	}
	if !drawn {
		return layout.Dimensions{}, false
	}
	return dims, true
}

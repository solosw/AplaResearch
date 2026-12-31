package nativevue

import (
	"image"
	"image/color"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// Text paragraphs can include inline text buttons. Leave other controls,
// positioning and independent blocks to the normal node layout.
func (s *scene) inline(g layout.Context, n *Node, fg color.NRGBA, depth int) (layout.Dimensions, bool) {
	if len(n.Children) < 2 && n.Tag != "code" || len(n.Children) > 128 || g.Constraints.Max.X <= 0 || g.Constraints.Max.Y <= 0 || n.Events["click"] {
		return layout.Dimensions{}, false
	}
	if n.Style["overflow-y"] == "auto" || n.Style["overflow-y"] == "scroll" || n.Style["overflow"] == "auto" || n.Style["white-space"] == "pre" && n.Tag != "code" || n.Style["white-space"] == "nowrap" {
		return layout.Dimensions{}, false
	}
	switch n.Style["display"] {
	case "", "block", "inline", "list-item":
	default:
		return layout.Dimensions{}, false
	}
	switch n.Tag {
	case "code", "p", "div", "li", "span", "blockquote", "td", "th", "h1", "h2", "h3", "h4", "h5", "h6", "strong", "em", "b", "i", "small":
	default:
		return layout.Dimensions{}, false
	}
	p := paragraph{width: g.Constraints.Max.X, nodes: 128, bytes: 8192}
	base := inlineStyle{label: material.Label(s.theme, s.fontSize(n), ""), selectable: n.Tag == "code"}
	base.label.Color = fg
	s.styleLabel(n, &base.label)
	for _, ch := range n.Children {
		if !p.append(s, g, ch, n, base, depth) {
			return layout.Dimensions{}, false
		}
	}
	if len(p.fragments) == 0 {
		return layout.Dimensions{}, false
	}
	return p.draw(s, g, n, max(g.Sp(base.label.LineHeight), g.Sp(base.label.TextSize))), true
}

// Large highlighted blocks can exceed the shaping budget. Keep their original
// whitespace in one selectable label, without swallowing interactive elements.
func codeText(n *Node, out *strings.Builder, depth int) bool {
	if depth > 128 || len(n.Events) != 0 {
		return false
	}
	if notDisplayed(n) {
		return true
	}
	switch n.Tag {
	case "span", "code", "#text":
	case "br":
		out.WriteByte('\n')
		return true
	default:
		return false
	}
	if len(n.Children) == 0 {
		out.WriteString(n.Text)
	}
	for _, c := range n.Children {
		if !codeText(c, out, depth+1) {
			return false
		}
	}
	return true
}

type inlineStyle struct {
	label      material.LabelStyle
	background color.NRGBA
	padding    layout.Inset
	radius     int
	selectable bool
	button     *Node
}

type inlineFragment struct {
	style             inlineStyle
	id, row, x, width int
}

type paragraph struct {
	width, x, row int
	nodes, bytes  int
	fragments     []inlineFragment
}

func (p *paragraph) next() {
	p.x = 0
	p.row++
}

func (p *paragraph) append(s *scene, g layout.Context, n, parent *Node, st inlineStyle, depth int) bool {
	p.nodes--
	if p.nodes < 0 || depth > 128 || n == nil || len(n.Children) > 128 {
		return false
	}
	if notDisplayed(n) {
		return true
	}
	css := n.Style
	if n.Tag == "button" && css["display"] == "inline" && st.button == nil && !attrSet(n, "disabled") {
		st.button = n
	} else if len(n.Events) > 0 || n.Hover != nil || n.Focus != nil || n.trackHover || n.parentHover != nil {
		return false
	}
	if css["display"] != "" && css["display"] != "inline" || css["position"] != "" && css["position"] != "static" ||
		css["visibility"] == "hidden" || css["opacity"] != "" && css["opacity"] != "1" || css["white-space"] == "nowrap" {
		return false
	}
	switch n.Tag {
	case "br":
		p.next()
		return true
	case "#text":
	case "button", "span", "strong", "b", "em", "i", "small", "code", "kbd", "samp", "mark", "del", "s", "u":
		if n.Tag == "button" && st.button != n {
			return false
		}
		if css["color"] != parent.Style["color"] {
			st.label.Color = uiColor(css["color"], st.label.Color)
		}
		st.background = background(n, st.background, st.label.Color)
		st.padding = s.inset(g, css, "padding", st.padding)
		st.radius = g.Dp(cssDP(css["border-radius"], g.Metric.PxToDp(st.radius)))
		st.label.TextSize = s.fontSize(n)
		inherited := st.label.Font
		s.styleLabel(n, &st.label)
		if css["font-weight"] == parent.Style["font-weight"] {
			st.label.Font.Weight = inherited.Weight
			if n.Tag == "b" || n.Tag == "strong" {
				st.label.Font.Weight = font.Bold
			}
		}
		if n.Tag == "i" || n.Tag == "em" {
			st.label.Font.Style = font.Italic
		}
		st.selectable = st.selectable || n.Tag == "code"
	default:
		return false
	}
	if len(n.Children) > 0 {
		for _, ch := range n.Children {
			if !p.append(s, g, ch, n, st, depth+1) {
				return false
			}
		}
		return true
	}
	p.bytes -= len(n.Text)
	if p.bytes < 0 {
		return false
	}
	st.selectable = css["user-select"] != "none" && (st.selectable || css["user-select"] == "text" || parent.Style["user-select"] == "text")
	value := n.Text
	switch css["text-transform"] {
	case "uppercase":
		value = strings.ToUpper(value)
	case "lowercase":
		value = strings.ToLower(value)
	}
	part := 0
	for {
		line, rest, more := strings.Cut(value, "\n")
		if line != "" && !p.wrap(g, st, n.ID, line, &part) {
			return false
		}
		if !more {
			return true
		}
		p.next()
		if p.row > 256 {
			return false
		}
		value = rest
	}
}

// Shape at most twice per run. Only the first line may need a narrower
// measure. Let Gio choose Unicode word and grapheme boundaries on full lines.
func (p *paragraph) wrap(g layout.Context, st inlineStyle, id int, value string, part *int) bool {
	pad := g.Dp(st.padding.Left) + g.Dp(st.padding.Right)
	l := st.label
	for value != "" {
		remaining := p.width - p.x - pad
		if remaining <= 0 && p.x > 0 {
			p.next()
			continue
		}
		partial := p.x != 0
		policy := l.WrapPolicy
		if partial && policy != text.WrapGraphemes {
			policy = text.WrapWords
		}
		l.Shaper.LayoutString(text.Parameters{Font: l.Font, PxPerEm: fixed.I(g.Sp(l.TextSize)), Locale: g.Locale, MaxWidth: max(1, remaining), WrapPolicy: policy, DisableSpaceTrim: true}, value)
		var advance fixed.Int26_6
		end := 0
		for {
			glyph, ok := l.Shaper.NextGlyph()
			if !ok || glyph.Flags&text.FlagTowardOrigin != 0 {
				return false
			}
			advance += glyph.Advance
			for range glyph.Runes {
				_, size := utf8.DecodeRuneInString(value[end:])
				end += size
			}
			if glyph.Flags&text.FlagLineBreak == 0 {
				continue
			}
			if partial && advance.Ceil() > remaining {
				p.next()
				break
			}
			if end == 0 || len(p.fragments) >= 256 || p.row >= 256 {
				return false
			}
			st.label.Text = value[:end]
			// Vue IDs are positive. Wrapped lines need independent selection
			// state, reclaimed by View.Layout when the fragment disappears.
			key := id
			if *part > 0 {
				key = -id*256 - *part
			}
			*part++
			w := advance.Ceil() + pad
			p.fragments = append(p.fragments, inlineFragment{st, key, p.row, p.x, w})
			p.x += w
			value = value[end:]
			if value == "" {
				return true
			}
			p.next()
			if partial {
				break
			}
			advance, end = 0, 0
		}
	}
	return true
}

func (p *paragraph) draw(s *scene, g layout.Context, n *Node, lineHeight int) layout.Dimensions {
	type piece struct {
		call      op.CallOp
		x, ascent int
	}
	var pieces []piece
	var size image.Point
	defer clip.Rect(image.Rectangle{Max: g.Constraints.Max}).Push(g.Ops).Pop()
	for row := 0; row <= p.row && size.Y < g.Constraints.Max.Y; row++ {
		pieces = pieces[:0]
		width, above, below, h := 0, 0, 0, lineHeight
		for len(p.fragments) > 0 && p.fragments[0].row == row {
			f := p.fragments[0]
			p.fragments = p.fragments[1:]
			st := f.style
			if st.button == nil && st.selectable && s.View != nil && s.controls != nil {
				c := s.state(&Node{ID: f.id})
				if c.selection == nil {
					c.selection = new(widget.Selectable)
				}
				st.label.State = c.selection
			}
			ctx := g
			// Wrap decisions are final. Reshaping a fragment can change its edge
			// kerning, so avoid wrapping the same fragment a second time.
			ctx.Constraints = layout.Constraints{Max: image.Pt(max(p.width, f.width+2), g.Constraints.Max.Y)}
			rec := op.Record(g.Ops)
			var d layout.Dimensions
			if button := st.button; button != nil {
				// Each wrapped piece has separate hit bounds but sends the source button ID.
				c := s.state(&Node{ID: f.id})
				s.clicks(ctx, button, c, func() {
					s.send(Event{ID: button.ID, Type: "click", Value: button.Attr["value"]})
				})
				d = c.click.Layout(ctx, func(g layout.Context) layout.Dimensions {
					semantic.Button.Add(g.Ops)
					semantic.LabelOp(st.label.Text).Add(g.Ops)
					pointer.CursorPointer.Add(g.Ops)
					if c.click.Hovered() {
						st.label.Color = uiColor(button.Hover["color"], st.label.Color)
					}
					return st.padding.Layout(g, st.label.Layout)
				})
			} else {
				d = st.padding.Layout(ctx, st.label.Layout)
			}
			call := rec.Stop()
			rec = op.Record(g.Ops)
			if st.background.A != 0 {
				r := image.Rect(0, 0, f.width, d.Size.Y)
				paint.FillShape(g.Ops, st.background, clip.UniformRRect(r, min(st.radius, r.Dx()/2, r.Dy()/2)).Op(g.Ops))
			}
			call.Add(g.Ops)
			ascent := d.Size.Y - d.Baseline
			pieces = append(pieces, piece{rec.Stop(), f.x, ascent})
			width = f.x + f.width
			above, below = max(above, ascent), max(below, d.Baseline)
			h = max(h, g.Sp(st.label.LineHeight))
		}
		h = max(h, above+below)
		left := 0
		switch n.Style["text-align"] {
		case "right", "end":
			left = max(0, p.width-width)
		case "center":
			left = max(0, (p.width-width)/2)
		}
		for _, part := range pieces {
			pos := op.Offset(image.Pt(left+part.x, size.Y+(h-above-below)/2+above-part.ascent)).Push(g.Ops)
			part.call.Add(g.Ops)
			pos.Pop()
		}
		size.X = max(size.X, left+width)
		size.Y += h
	}
	return layout.Dimensions{Size: g.Constraints.Constrain(size)}
}

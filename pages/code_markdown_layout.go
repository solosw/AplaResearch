package pages

import (
	"image"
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
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	ext "github.com/yuin/goldmark/extension/ast"
	mathfixed "golang.org/x/image/math/fixed"
)

func (p *codePage) drawMarkdown(g C, doc *codeDocument) D {
	if p.markdown == nil {
		// A final edit can share a frame with the Preview click.
		doc.updateEditor(g)
		p.startMarkdown(doc)
	}
	m, d := p.markdown, p.d
	defer clip.Rect(image.Rectangle{Max: g.Constraints.Max}).Push(g.Ops).Pop()
	if m.content == nil {
		select {
		case m.content = <-m.ready:
			if doc.previewAnchor != "" {
				p.jumpMarkdown(m, doc.previewAnchor)
				doc.previewAnchor = ""
			}
		default:
			return layout.Center.Layout(g, d.sub(d.tr("正在预览…", "Preparing preview…")))
		}
	}
	list := material.List(d.Theme, &m.list)
	return list.Layout(g, len(m.content.blocks), func(g C, index int) D {
		b := &m.content.blocks[index]
		margin := max(g.Dp(12), (g.Constraints.Max.X-g.Sp(860))/2)
		pad := layout.Inset{Top: 6, Bottom: 6, Left: g.Metric.PxToDp(margin) + unit.Dp(min(b.indent, 8)*16), Right: g.Metric.PxToDp(margin)}
		if b.indent > 0 {
			pad.Top, pad.Bottom = 2, 2
		}
		if b.heading > 0 {
			pad.Top = 16
		}
		if index == 0 {
			pad.Top = 16
		}
		if index == len(m.content.blocks)-1 {
			pad.Bottom = 32
		}
		return pad.Layout(g, func(g C) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			switch {
			case b.rule:
				return d.rule(g)
			case b.table != nil || b.pre:
				return m.wide(g, d, b)
			case b.quote:
				dim := box(d.color("textBlockQuote.background", d.colors.Panel), 2, inset(12, 6, func(g C) D { return m.paragraph(g, d, b) }))(g)
				paint.FillShape(g.Ops, d.color("textBlockQuote.border", d.colors.Accent), clip.Rect(image.Rect(0, 0, g.Dp(3), dim.Size.Y)).Op())
				return dim
			case b.heading == 1 || b.heading == 2:
				return col(6, fixed(func(g C) D { return m.paragraph(g, d, b) }), fixed(d.rule))(g)
			default:
				return m.paragraph(g, d, b)
			}
		})
	})
}

// A horizontal list keeps wide code and table columns out of the surrounding
// vertical scroll. Column cells use the same line height and never soft-wrap.
func (m *markdownPreview) wide(g C, d *Desktop, b *markdownBlock) D {
	if b.horizontal == nil {
		b.horizontal = new(widget.List)
		b.horizontal.Axis = layout.Horizontal
	}
	cols := 1
	if len(b.table) > 0 {
		cols = len(b.table[0])
	}
	viewport := g.Constraints.Max.X
	return material.List(d.Theme, b.horizontal).Layout(g, cols, func(g C, i int) D {
		if b.pre {
			g.Constraints.Min.X = max(0, viewport-2*g.Dp(12))
			return box(d.color("textCodeBlock.background", d.colors.Panel), 5, inset(12, 10, func(g C) D { return m.paragraph(g, d, b) }))(g)
		}
		width := g.Sp(64)
		type cell struct {
			draw  op.CallOp
			width int
		}
		rows := make([]cell, 0, len(b.table))
		height := g.Sp(30)
		for j, cells := range b.table {
			var runs []markdownRun
			if i < len(cells) {
				runs = cells[i]
			}
			rec := op.Record(g.Ops)
			dim := m.inline(g, d, runs, 14, j == 0)
			rows = append(rows, cell{rec.Stop(), dim.Size.X})
			width = max(width, dim.Size.X+g.Dp(20))
		}
		for j, item := range rows {
			pos := op.Offset(image.Pt(0, j*height)).Push(g.Ops)
			rect := image.Rect(0, 0, width, height)
			paint.FillShape(g.Ops, d.colors.Border, clip.Rect(rect).Op())
			bg := d.color("editor.background", d.colors.Surface)
			if j%2 == 0 {
				bg = d.colors.Panel
			}
			paint.FillShape(g.Ops, bg, clip.Rect(rect.Inset(1)).Op())
			x := g.Dp(10)
			switch b.align[i] {
			case ext.AlignRight:
				x = width - item.width - x
			case ext.AlignCenter:
				x = (width - item.width) / 2
			}
			textPos := op.Offset(image.Pt(x, g.Sp(4))).Push(g.Ops)
			item.draw.Add(g.Ops)
			textPos.Pop()
			pos.Pop()
		}
		return D{Size: g.Constraints.Constrain(image.Pt(width, len(rows)*height))}
	})
}

func (m *markdownPreview) paragraph(g C, d *Desktop, b *markdownBlock) D {
	size := [...]unit.Sp{15, 28, 23, 20, 18, 16, 15}[b.heading]
	if len(b.runs) == 1 && b.runs[0].link == nil && !b.runs[0].strike {
		l := b.runs[0].label(d, size, b.heading > 0)
		if b.selection == nil {
			b.selection = new(widget.Selectable)
		}
		l.State = b.selection
		return l.Layout(g)
	}
	return m.inline(g, d, b.runs, size, b.heading > 0)
}

func (r markdownRun) label(d *Desktop, size unit.Sp, bold bool) material.LabelStyle {
	l := material.Label(d.Theme, size, r.text)
	l.LineHeight = size * 1.55
	l.Color = d.color("editor.foreground", d.colors.Text)
	if r.bold || bold {
		l.Font.Weight = font.Bold
	}
	if r.italic {
		l.Font.Style = font.Italic
	}
	if r.code {
		l.Font.Typeface = font.Typeface("Go Mono, Menlo, Consolas, monospace")
		if fallback := desktopFonts().fallback; fallback != "" {
			l.Font.Typeface += ", " + fallback
		}
	}
	if r.link != nil {
		l.Color = d.color("textLink.foreground", d.colors.Accent)
	}
	l.Font = d.textFont(l.Font)
	return l
}

// Ask the text shaper for Unicode line boundaries before drawing each styled
// fragment. The first line may start in the middle of a paragraph.
func markdownBreaks(g C, l material.LabelStyle, x int) []int {
	var ends []int
	start := 0
	for start < len(l.Text) {
		width := max(1, g.Constraints.Max.X-x)
		l.Shaper.LayoutString(text.Parameters{Font: l.Font, PxPerEm: mathfixed.I(g.Sp(l.TextSize)), Locale: g.Locale, MaxWidth: width, DisableSpaceTrim: true}, l.Text[start:])
		offset := start
		for glyph, ok := l.Shaper.NextGlyph(); ok; glyph, ok = l.Shaper.NextGlyph() {
			for range glyph.Runes {
				_, n := utf8.DecodeRuneInString(l.Text[offset:])
				offset += n
			}
			if glyph.Flags&text.FlagLineBreak != 0 && offset > start && (len(ends) == 0 || offset > ends[len(ends)-1]) {
				ends = append(ends, offset)
				if x != 0 {
					break
				}
			}
		}
		if offset <= start {
			break
		}
		x, start = 0, offset
	}
	return ends
}

func (m *markdownPreview) inline(g C, d *Desktop, runs []markdownRun, size unit.Sp, bold bool) D {
	x, y, width := 0, 0, 0
	line := g.Sp(size * 1.55)
	for _, r := range runs {
		if x >= g.Constraints.Max.X {
			y += line
			x = 0
		}
		l := r.label(d, size, bold)
		start := 0
		for _, end := range markdownBreaks(g, l, x) {
			l.Text = strings.TrimSuffix(r.text[start:end], "\n")
			ctx := g
			ctx.Constraints.Min = image.Point{}
			ctx.Constraints.Max.X = 1 << 20
			pos := op.Offset(image.Pt(x, y)).Push(g.Ops)
			if r.link != nil && (r.link.button.Hovered() || g.Focused(&r.link.button)) {
				l.Color = d.color("textLink.activeForeground", d.colors.Text)
			}
			draw := l.Layout
			if r.code {
				draw = box(d.color("textCodeBlock.background", d.colors.Panel), 3, draw)
			}
			if link := r.link; link != nil {
				if link.button.Clicked(g) {
					m.clicked = link
					g.Execute(op.InvalidateCmd{})
				}
				label := draw
				draw = func(g C) D {
					return link.button.Layout(g, func(g C) D {
						pointer.CursorPointer.Add(g.Ops)
						semantic.Button.Add(g.Ops)
						semantic.LabelOp(l.Text).Add(g.Ops)
						return label(g)
					})
				}
			}
			dim := draw(ctx)
			if r.strike || r.link != nil {
				at := dim.Size.Y / 2
				if !r.strike {
					at = dim.Size.Y - dim.Baseline + 2
				}
				paint.FillShape(g.Ops, l.Color, clip.Rect(image.Rect(0, at, dim.Size.X, at+1)).Op())
			}
			pos.Pop()
			x += dim.Size.X
			width = max(width, x)
			if end < len(r.text) || r.text[end-1] == '\n' {
				y += line
				x = 0
			}
			start = end
		}
	}
	return D{Size: g.Constraints.Constrain(image.Pt(width, y+line))}
}

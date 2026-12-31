package nativevue

import (
	"image"
	"image/color"
	"maps"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// View holds only Gio state. Use one View per mounted document on the window thread.
type View struct {
	session string
	// Fallback is the desktop face for glyphs absent from a CSS font family.
	Fallback font.Typeface
	controls map[int]*control
	lists    map[int]*scrollState
	frame    uint64
	open     *control
}

type scrollState struct {
	widget.List
	seen uint64
}

type scene struct {
	*View
	theme         *material.Theme
	send          func(Event)
	height, width int
	rem           unit.Dp
	imagePixels   int
	imageBytes    int
	interactions  int
	shrink        bool
	parentColor   string
}

func (v *View) LayoutFrame(g layout.Context, th *material.Theme, f *Frame, send func(Event)) layout.Dimensions {
	if f.session != v.session {
		*v = View{session: f.session, Fallback: v.Fallback}
	}
	return v.Layout(g, th, f.Tree, send)
}

func (v *View) Layout(g layout.Context, th *material.Theme, root *Node, send func(Event)) layout.Dimensions {
	if root == nil {
		*v = View{}
		return layout.Dimensions{Size: g.Constraints.Min}
	}
	if v.controls == nil {
		v.controls = make(map[int]*control)
		v.lists = make(map[int]*scrollState)
	}
	v.frame++
	if root.Style["--vscode-font-size"] != "" {
		// The desktop's font preference is already reflected in CSS px and rem.
		g.Metric.PxPerSp = g.Metric.PxPerDp
	}
	if send == nil {
		send = func(Event) {}
	}
	s := scene{View: v, theme: th, width: g.Constraints.Max.X, height: g.Constraints.Max.Y, rem: cssDP(root.Style["--vscode-font-size"], 14)}
	s.send = func(ev Event) {
		if ev.Type == "click" || ev.Type == "change" || ev.Type == "focus" {
			s.interactions++
		}
		send(ev)
	}
	defer clip.Rect(image.Rectangle{Max: g.Constraints.Max}).Push(g.Ops).Pop()
	if root.Tag == "body" {
		if bg := background(root, color.NRGBA{}, th.Fg); bg.A > 0 {
			paint.Fill(g.Ops, bg)
		}
	}
	// The viewport scrolls when a document is taller than its panel. List children
	// are measured lazily, including when the parent is itself a scroll container.
	dim := s.list(g, nil, 1, func(g layout.Context, i int) layout.Dimensions {
		g.Constraints.Min.X = g.Constraints.Max.X
		return s.node(g, root, th.Fg, 0)
	})
	for id, c := range v.controls {
		if c.seen != v.frame {
			if c == v.open {
				v.open = nil
			}
			delete(v.controls, id)
		}
	}
	for id, l := range v.lists {
		if l.seen != v.frame {
			delete(v.lists, id)
		}
	}
	return dim
}

func (s *scene) list(g layout.Context, n *Node, count int, item layout.ListElement) layout.Dimensions {
	id := -1
	if n != nil {
		id = n.ID
	}
	l := s.lists[id]
	if l == nil {
		l = new(scrollState)
		l.Axis = layout.Vertical
		s.lists[id] = l
	}
	follow := n != nil && attrSet(n, "data-scroll-to-end") && n.Attr["data-scroll-to-end"] != "false"
	if follow && !l.ScrollToEnd {
		l.Position.BeforeEnd = false
	}
	l.ScrollToEnd = follow
	l.seen = s.frame
	bar := material.List(s.theme, &l.List)
	bar.AnchorStrategy = material.Overlay
	if n != nil && n.Style["scrollbar-width"] == "thin" {
		bar.Indicator.MinorWidth = 4
		bar.Indicator.Color.A = 78
		bar.Track.MinorPadding = 0
	}
	if !follow {
		return bar.Layout(g, count, item)
	}
	// Gio bottom-aligns short lists when following the tail. In a CSS scroll
	// container only overflowing content scrolls. Move input and paint together.
	rec := op.Record(g.Ops)
	dim := bar.Layout(g, count, item)
	call := rec.Stop()
	if space := l.Position.OffsetLast; space > 0 {
		// Keep the translated list's scroll handler out of preceding controls.
		defer clip.Rect(image.Rectangle{Max: dim.Size}).Push(g.Ops).Pop()
		defer op.Offset(image.Pt(0, -space)).Push(g.Ops).Pop()
	}
	call.Add(g.Ops)
	return dim
}

func attrSet(n *Node, k string) bool { _, ok := n.Attr[k]; return ok }
func notDisplayed(n *Node) bool {
	return n == nil || n.Tag == "#comment" || n.Tag == "style" || n.Tag == "script" || attrSet(n, "hidden") || n.Style["display"] == "none" || n.Tag == "input" && n.Attr["type"] == "hidden"
}

func (s *scene) node(g layout.Context, n *Node, fg color.NRGBA, depth int) layout.Dimensions {
	if depth > 128 || notDisplayed(n) || g.Constraints.Max.X <= 0 || g.Constraints.Max.Y <= 0 {
		return layout.Dimensions{}
	}
	if c := s.controls[n.ID]; c != nil && g.Enabled() && !attrSet(n, "disabled") {
		if c.focused && n.Focus != nil {
			copy := *n
			copy.Style = n.Focus
			n = &copy
		} else if c.click.Hovered() && n.Hover != nil {
			copy := *n
			copy.Style = n.Hover
			n = &copy
		}
	}
	st := n.Style
	if attrSet(n, "disabled") {
		g = g.Disabled()
		if st["opacity"] == "" {
			defer paint.PushOpacity(g.Ops, .5).Pop()
		}
	}
	if st["visibility"] == "hidden" || st["pointer-events"] == "none" {
		g = g.Disabled()
	}
	if st["visibility"] == "hidden" {
		defer paint.PushOpacity(g.Ops, 0).Pop()
	} else if v := st["opacity"]; v != "" {
		if a, err := strconv.ParseFloat(v, 32); err == nil && a < 1 {
			defer paint.PushOpacity(g.Ops, float32(max(0, a))).Pop()
		}
	}
	if s.parentColor != st["color"] {
		fg = uiColor(st["color"], fg)
	}
	previous, shrink := s.parentColor, s.shrink
	s.parentColor = st["color"]
	if w := st["width"]; w != "" {
		s.shrink = w == "fit-content" || w == "max-content"
	}
	defer func() { s.parentColor = previous; s.shrink = shrink }()
	left, right := autoMargin(st)
	if left || right || n.Tag == "dialog" {
		dir := layout.W
		if left {
			dir = layout.E
		}
		if left && right || n.Tag == "dialog" {
			dir = layout.Center
		}
		return dir.Layout(g, func(g layout.Context) layout.Dimensions { return s.element(g, n, fg, depth) })
	}
	return s.element(g, n, fg, depth)
}

func (s *scene) element(g layout.Context, n *Node, fg color.NRGBA, depth int) layout.Dimensions {
	if n.Tag == "button" || n.Tag == "a" || n.Tag == "select" || n.Tag == "input" || n.Tag == "textarea" {
		return s.field(g, n, fg, depth)
	}
	if n.Tag == "grid" && n.Grid != nil {
		return s.grid(g, n, fg)
	}
	if n.Tag == "hr" {
		return widget.Border{Color: fg, Width: 1}.Layout(g, func(g layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(g.Constraints.Max.X, 1)}
		})
	}
	if n.Tag == "img" {
		return s.picture(g, n, fg)
	}
	if n.Tag == "svg" {
		if d, ok := s.svg(g, n, fg); ok {
			return d
		}
		return s.label(g, n, fg, controlText(n), false)
	}
	body := func(g layout.Context) layout.Dimensions {
		return s.box(g, n, background(n, color.NRGBA{}, fg), false, func(g layout.Context) layout.Dimensions {
			if len(n.Children) == 0 {
				return s.label(g, n, fg, n.Text, false)
			}
			return s.children(g, n, fg, depth+1)
		})
	}
	if n.Events["click"] || n.Hover != nil || n.trackHover {
		c := s.state(n)
		// Gio can report the same press to nested clickables. Send only the
		// innermost target and let JavaScript handle bubbling and .stop.
		before := s.interactions
		clicked := false
		s.clicks(g, n, c, func() { clicked = true })
		dims := c.click.Layout(g, body)
		if clicked && n.Events["click"] && s.interactions == before {
			s.send(Event{ID: n.ID, Type: "click"})
		}
		return dims
	}
	return body(g)
}

// Position menus relative to the measured content without moving the input
// or messages. The surrounding panel clip remains active for draw and input.
func (s *scene) positioned(g layout.Context, n *Node, fg color.NRGBA, depth int, box image.Point) {
	st := n.Style
	g.Constraints = layout.Constraints{Max: image.Pt(box.X, s.height)}
	if d := s.length(g, st["max-height"], box.Y, -1); d > 0 {
		g.Constraints.Max.Y = min(s.height, g.Dp(d))
		// The percentage in max-height refers to the containing block. Do
		// not resolve it a second time against the reduced popup height.
		popup := *n
		popup.Style = maps.Clone(st)
		delete(popup.Style, "max-height")
		n = &popup
	}
	rec := op.Record(g.Ops)
	dim := s.node(g, n, fg, depth)
	call := rec.Stop()
	offset := func(near, far string, extent, size int) int {
		if d := s.length(g, near, extent, -1); d >= 0 {
			return g.Dp(d)
		}
		if d := s.length(g, far, extent, -1); d >= 0 {
			return extent - size - g.Dp(d)
		}
		if strings.HasPrefix(near, "-") {
			return -g.Dp(s.length(g, near[1:], extent, 0))
		}
		return 0
	}
	pos := image.Pt(offset(st["left"], st["right"], box.X, dim.Size.X), offset(st["top"], st["bottom"], box.Y, dim.Size.Y))
	defer op.Offset(pos).Push(g.Ops).Pop()
	call.Add(g.Ops)
}

func (s *scene) children(g layout.Context, n *Node, fg color.NRGBA, depth int) (result layout.Dimensions) {
	st := n.Style
	if dims, ok := s.inline(g, n, fg, depth); ok {
		return dims
	}
	if n.Tag == "code" && st["white-space"] == "pre" {
		var plain strings.Builder
		if codeText(n, &plain, depth) {
			return s.label(g, n, fg, plain.String(), false)
		}
	}
	// A modal takes over this panel. Don't leave underlying controls active.
	for i := len(n.Children) - 1; i >= 0 && len(n.Children) <= 64; i-- {
		c := n.Children[i]
		if notDisplayed(c) {
			continue
		}
		if c.Tag == "dialog" && attrSet(c, "open") || (c.Style["position"] == "absolute" || c.Style["position"] == "fixed") && c.Style["inset"] == "0" && (c.Style["z-index"] != "" || c.Style["justify-content"] == "center") {
			g.Constraints.Max.Y = min(g.Constraints.Max.Y, s.height)
			g.Constraints.Min = g.Constraints.Max
			return s.node(g, c, fg, depth)
		}
	}
	var columns []string
	gaps := cssWords(st["gap"], 2)
	var rowGap, colGap unit.Dp
	if len(gaps) > 0 {
		rowGap = s.length(g, gaps[0], g.Constraints.Max.X, 0)
		colGap = s.length(g, gaps[len(gaps)-1], g.Constraints.Max.X, 0)
	}
	rowGap = s.length(g, st["row-gap"], g.Constraints.Max.X, rowGap)
	colGap = s.length(g, st["column-gap"], g.Constraints.Max.X, colGap)
	if st["display"] == "grid" {
		columns = s.columns(g, st["grid-template-columns"], g.Dp(colGap), len(n.Children))
	}
	row := (st["display"] == "flex" || st["display"] == "inline-flex") && st["flex-direction"] != "column" || len(columns) > 1
	if st["place-items"] == "center" && st["display"] == "grid" && len(n.Children) == 1 {
		return layout.Center.Layout(g, func(g layout.Context) layout.Dimensions { return s.node(g, n.Children[0], fg, depth) })
	}
	if n.Tag == "label" && len(n.Children) > 0 && n.Children[0] != nil && isToggle(n.Children[0]) {
		row = true
	}
	scroll := st["overflow"] == "auto" || st["overflow-y"] == "auto" || st["overflow-y"] == "scroll"
	tableRow := n.Tag == "tr" && (st["display"] == "" || st["display"] == "table-row") && len(n.Children) <= 64
	if !row && !tableRow && (len(n.Children) > 32 || scroll && st["display"] != "flex") {
		g.Constraints.Max.Y = min(g.Constraints.Max.Y, s.height)
		g.Constraints.Min.Y = min(g.Constraints.Min.Y, g.Constraints.Max.Y)
		return s.list(g, n, len(n.Children), func(g layout.Context, i int) layout.Dimensions {
			ch := n.Children[i]
			if notDisplayed(ch) {
				return layout.Dimensions{}
			}
			if !s.shrink {
				g.Constraints.Min.X = g.Constraints.Max.X
			}
			d := s.blockChild(g, n, ch, fg, depth, i)
			if i+1 < len(n.Children) {
				d.Size.Y += g.Dp(rowGap)
			}
			return d
		})
	}
	children := make([]*Node, 0, len(n.Children))
	var floating []*Node
	for _, ch := range n.Children {
		if notDisplayed(ch) {
			continue
		}
		if ch.Style["position"] == "absolute" && ch.Style["inset"] != "0" {
			if ch.parentHover != nil && s.controls[n.ID] != nil && s.controls[n.ID].click.Hovered() {
				active := *ch
				active.Style = ch.parentHover
				ch = &active
			}
			if ch.Style["opacity"] != "0" {
				floating = append(floating, ch)
			}
			continue
		}
		children = append(children, ch)
	}
	// Keep a label's text and inline hint together above its block field.
	if n.Tag == "label" && !row && len(children) > 2 && children[0].Tag == "#text" && children[1].Tag == "small" && children[1].Style["display"] != "block" {
		caption := &Node{Tag: "span", Style: map[string]string{"display": "flex", "align-items": "center"}, Children: children[:2]}
		children = append([]*Node{caption}, children[2:]...)
	}
	if len(floating) > 0 {
		defer func() {
			pad := s.inset(g, st, "padding", layout.Inset{})
			box := g.Constraints.Constrain(result.Size).Add(image.Pt(g.Dp(pad.Left)+g.Dp(pad.Right), g.Dp(pad.Top)+g.Dp(pad.Bottom)))
			defer op.Offset(image.Pt(-g.Dp(pad.Left), -g.Dp(pad.Top))).Push(g.Ops).Pop()
			for _, ch := range floating {
				s.positioned(g, ch, fg, depth, box)
			}
		}()
	}
	if len(children) == 0 {
		return layout.Dimensions{}
	}
	if tableRow {
		columns = make([]string, len(children))
		for i := range columns {
			columns[i] = "1fr"
		}
		return s.line(g, n, children, fg, depth, true, 0, columns)
	}
	if len(columns) > 1 && len(children) > len(columns) {
		var lines []layout.FlexChild
		for len(children) > 0 {
			line := children[:min(len(columns), len(children))]
			children = children[len(line):]
			lines = append(lines, layout.Rigid(func(g layout.Context) layout.Dimensions { return s.line(g, n, line, fg, depth, true, colGap, columns) }))
		}
		return layout.Flex{Axis: layout.Vertical, Gap: g.Dp(rowGap)}.Layout(g, lines...)
	}
	gap := rowGap
	if row {
		gap = colGap
	} else {
		columns = nil
	}
	return s.line(g, n, children, fg, depth, row, gap, columns)
}

// Fixed tracks reserve space before the fr tracks divide the remainder.
func (s *scene) columns(g layout.Context, spec string, gap, count int) []string {
	tracks := cssWords(spec, 64)
	if len(tracks) != 1 || !strings.HasPrefix(spec, "repeat(") || !strings.HasSuffix(spec, ")") {
		return tracks
	}
	args := spec[len("repeat(") : len(spec)-1]
	kind, track, ok := strings.Cut(args, ",")
	if !ok {
		return nil
	}
	track = strings.TrimSpace(track)
	number, _ := strconv.Atoi(strings.TrimSpace(kind))
	if (kind == "auto-fit" || kind == "auto-fill") && strings.HasPrefix(track, "minmax(") && strings.HasSuffix(track, ")") {
		bounds := track[len("minmax(") : len(track)-1]
		minSize := bounds[:cssBreak(bounds, ",")]
		width := g.Dp(s.length(g, minSize, g.Constraints.Max.X, 0))
		if width <= 0 {
			return nil
		}
		number = (g.Constraints.Max.X + gap) / (width + gap)
		if kind == "auto-fit" {
			number = min(count, number)
		}
	}
	tracks = make([]string, min(64, max(1, number)))
	for i := range tracks {
		tracks[i] = track
	}
	return tracks
}
func frWeight(v string) float32 {
	if strings.HasPrefix(v, "minmax(") && strings.HasSuffix(v, ")") {
		v = strings.TrimSpace(v[strings.LastIndexByte(v, ',')+1 : len(v)-1])
	}
	if number, ok := strings.CutSuffix(v, "fr"); ok {
		if f, err := strconv.ParseFloat(number, 32); err == nil && f > 0 && f < 1e5 {
			return float32(f)
		}
	}
	return 0
}
func (s *scene) blockChild(g layout.Context, parent, child *Node, fg color.NRGBA, depth, index int) layout.Dimensions {
	if child.Tag != "li" || (parent.Tag != "ol" && parent.Tag != "ul") || child.Style["list-style"] == "none" || parent.Style["list-style"] == "none" || child.Style["list-style-type"] == "none" {
		return s.node(g, child, fg, depth)
	}
	marker := "•"
	if parent.Tag == "ol" {
		start, err := strconv.Atoi(parent.Attr["start"])
		if err != nil {
			start = 1
		}
		marker = strconv.Itoa(start+index) + "."
	}
	indent := g.Dp(s.length(g, parent.Style["padding-inline-start"], g.Constraints.Max.X, 0))
	return layout.Flex{Alignment: layout.Start, Gap: g.Dp(5)}.Layout(g,
		layout.Rigid(func(g layout.Context) layout.Dimensions {
			g.Constraints.Min.X = min(g.Constraints.Max.X, max(0, indent-g.Dp(5)))
			return s.label(g, parent, fg, marker, true)
		}),
		layout.Flexed(1, func(g layout.Context) layout.Dimensions { return s.node(g, child, fg, depth) }))
}

func (s *scene) line(g layout.Context, parent *Node, nodes []*Node, fg color.NRGBA, depth int, row bool, gap unit.Dp, columns []string) layout.Dimensions {
	flex := layout.Flex{Axis: layout.Vertical, Gap: g.Dp(gap)}
	if row {
		flex.Axis = layout.Horizontal
		flex.Alignment = layout.Middle
	}
	align := parent.Style["align-items"]
	switch align {
	case "start", "flex-start":
		flex.Alignment = layout.Start
	case "end", "flex-end":
		flex.Alignment = layout.End
	case "center":
		flex.Alignment = layout.Middle
	}
	switch parent.Style["justify-content"] {
	case "space-between":
		flex.Spacing = layout.SpaceBetween
	case "center":
		flex.Spacing = layout.SpaceSides
	case "flex-end", "end":
		flex.Spacing = layout.SpaceStart
	case "space-around":
		flex.Spacing = layout.SpaceAround
	case "space-evenly":
		flex.Spacing = layout.SpaceEvenly
	}
	hasGrow := false
	kids := make([]layout.FlexChild, 0, max(len(nodes), len(columns)))
	for i := 0; i < max(len(nodes), len(columns)); i++ {
		var ch *Node
		if i < len(nodes) {
			ch = nodes[i]
		}
		var weight float32
		fixed := -1
		if i < len(columns) {
			track := columns[i]
			weight = frWeight(track)
			if v := s.length(g, track, g.Constraints.Max.X, -1); v >= 0 {
				fixed = g.Dp(v)
			}
		} else if ch != nil {
			if row || g.Constraints.Max.Y <= s.height {
				grow := ch.Style["flex-grow"]
				if grow == "" {
					grow, _, _ = strings.Cut(ch.Style["flex"], " ")
				}
				if v, err := strconv.ParseFloat(grow, 32); err == nil && v > 0 && v < 1e5 {
					weight = float32(v)
				}
			}
			if row && ch.Style["flex"] != "none" && weight == 0 && ch.Style["flex-grow"] != "0" {
				if ch.Tag == "input" && !isToggle(ch) || ch.Tag == "select" || ch.Tag == "textarea" || len(nodes) > 1 && (ch.Tag == "div" && ch.Style["display"] != "flex" || ch.Tag == "section" || ch.Tag == "nav" || ch.Tag == "p" || ch.Tag == "button" && ch.Style["flex"] == "" && ch.Style["min-width"] == "0" && ch.Style["width"] == "" && ch.Style["display"] == "flex" && parent.Style["flex-wrap"] != "wrap") {
					weight = 1
				}
			}
			if row && ch.Style["margin-left"] == "auto" && weight == 0 && i > 0 && !hasGrow {
				kids = append(kids, layout.Flexed(1, func(g layout.Context) layout.Dimensions { return layout.Dimensions{Size: g.Constraints.Min} }))
			}
		}
		hasGrow = hasGrow || weight > 0
		draw := func(g layout.Context) layout.Dimensions {
			if fixed >= 0 {
				g.Constraints.Max.X = min(g.Constraints.Max.X, fixed)
				g.Constraints.Min.X = g.Constraints.Max.X
			}
			if ch == nil {
				return layout.Dimensions{Size: g.Constraints.Min}
			}
			if row {
				if align != "stretch" && (align != "" || len(columns) == 0) {
					g.Constraints.Min.Y = 0
				}
			} else if align == "center" || align == "flex-start" || align == "start" || align == "flex-end" || align == "end" {
				g.Constraints.Min.X = 0
			} else if !s.shrink && ((ch.Tag != "button" && ch.Tag != "a") || ch.Style["width"] == "100%") && !isToggle(ch) {
				g.Constraints.Min.X = g.Constraints.Max.X
			}
			return s.blockChild(g, parent, ch, fg, depth, i)
		}
		if weight > 0 {
			kids = append(kids, layout.Flexed(weight, draw))
		} else {
			kids = append(kids, layout.Rigid(draw))
		}
	}
	return flex.Layout(g, kids...)
}

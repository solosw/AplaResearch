package nativevue

import (
	"cmp"
	"image"
	"image/color"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type control struct {
	seen                      uint64
	click                     widget.Clickable
	selection                 *widget.Selectable
	image                     *imageState
	grid                      *gridState
	edit                      *widget.Editor
	model                     string
	editID                    uint64
	request, focused, changed bool
}

func (s *scene) state(n *Node) *control {
	c := s.controls[n.ID]
	if c == nil {
		c = new(control)
		s.controls[n.ID] = c
	}
	c.seen = s.frame
	return c
}

func isToggle(n *Node) bool {
	return n.Tag == "input" && (n.Attr["type"] == "checkbox" || n.Attr["type"] == "radio")
}

func controlContent(n *Node) string {
	var b strings.Builder
	var walk func(*Node, int)
	walk = func(child *Node, depth int) {
		if depth > 128 || notDisplayed(child) || child.Tag == "svg" || child.Tag == "img" {
			return
		}
		if len(child.Children) == 0 {
			b.WriteString(child.Text)
			return
		}
		for _, sub := range child.Children {
			walk(sub, depth+1)
		}
	}
	walk(n, 0)
	return strings.TrimSpace(b.String())
}

func controlText(n *Node) string {
	text := controlContent(n)
	if text == "" && n.Tag == "button" && (n.Attr["title"] != "" || n.Attr["aria-label"] != "") {
		title, _, _ := strings.Cut(cmp.Or(n.Attr["title"], n.Attr["aria-label"]), " · ")
		if len([]rune(title)) > 10 {
			title = string([]rune(title)[:9]) + "…"
		}
		return title
	}
	return cmp.Or(text, n.Attr["aria-label"], n.Attr["title"], n.Attr["alt"], n.Attr["value"])
}

func (s *scene) focus(g layout.Context, n *Node, c *control) {
	var tag any = &c.click
	if c.edit != nil {
		tag = c.edit
	}
	request := attrSet(n, "focused") || attrSet(n, "autofocus")
	if request && !c.request && g.Enabled() {
		g.Execute(key.FocusCmd{Tag: tag})
	} else if !request && c.request && g.Focused(tag) {
		g.Execute(key.FocusCmd{})
	}
	c.request = request
	has := g.Focused(tag)
	if has != c.focused {
		typ := "focus"
		if !has {
			typ = "blur"
		}
		c.focused = has
		if n.Focus != nil {
			g.Execute(op.InvalidateCmd{})
		}
		if n.Events[typ] {
			e := Event{ID: n.ID, Type: typ}
			if c.edit != nil {
				e.Value = c.edit.Text()
			}
			s.send(e)
		}
	}
	for {
		ev, ok := g.Event(key.Filter{Focus: tag, Name: key.NameEscape})
		if !ok {
			break
		}
		if k, ok := ev.(key.Event); ok && k.State == key.Press {
			s.open = nil
			s.send(Event{ID: n.ID, Type: "keydown", Key: "Escape"})
		}
	}
}

func (s *scene) clicks(g layout.Context, n *Node, c *control, fn func()) {
	s.focus(g, n, c)
	hovered := c.click.Hovered()
	for c.click.Clicked(g) {
		if g.Enabled() && !attrSet(n, "disabled") {
			fn()
		}
	}
	if (n.Hover != nil || n.trackHover) && c.click.Hovered() != hovered {
		g.Execute(op.InvalidateCmd{})
	}
}

func (s *scene) field(g layout.Context, n *Node, fg color.NRGBA, depth int) layout.Dimensions {
	c := s.state(n)
	if n.Tag == "select" {
		return s.selectBox(g, n, c, fg)
	}
	if isToggle(n) {
		checked := attrSet(n, "checked")
		s.clicks(g, n, c, func() {
			checked = !checked || n.Attr["type"] == "radio"
			s.send(Event{ID: n.ID, Type: "change", Checked: checked, Value: n.Attr["value"]})
		})
		return c.click.Layout(g, func(g layout.Context) layout.Dimensions {
			semantic.CheckBox.Add(g.Ops)
			semantic.SelectedOp(checked).Add(g.Ops)
			semantic.LabelOp(n.Attr["aria-label"]).Add(g.Ops)
			icon := s.theme.Icon.CheckBoxUnchecked
			if checked {
				icon = s.theme.Icon.CheckBoxChecked
				fg = s.theme.ContrastBg
			}
			if n.Attr["type"] == "radio" {
				icon = s.theme.Icon.RadioUnchecked
				if checked {
					icon = s.theme.Icon.RadioChecked
				}
			}
			side := min(g.Dp(17), g.Constraints.Max.X, g.Constraints.Max.Y)
			g.Constraints = layout.Exact(image.Pt(side, side))
			return icon.Layout(g, fg)
		})
	}
	if n.Tag == "textarea" || (n.Tag == "input" && n.Attr["type"] != "submit" && n.Attr["type"] != "button") {
		return s.editor(g, n, c, fg)
	}
	return s.button(g, n, c, fg, depth, controlText(n), func() { s.send(Event{ID: n.ID, Type: "click", Value: n.Attr["value"]}) })
}

func (s *scene) button(g layout.Context, n *Node, c *control, fg color.NRGBA, depth int, title string, action func()) layout.Dimensions {
	s.clicks(g, n, c, action)
	return c.click.Layout(g, func(g layout.Context) layout.Dimensions {
		semantic.Button.Add(g.Ops)
		semantic.LabelOp(cmp.Or(n.Attr["aria-label"], n.Attr["title"], title)).Add(g.Ops)
		bg := fg
		bg.A = 18
		bg = background(n, bg, fg)
		if n.Attr["aria-pressed"] == "true" || n.Attr["aria-current"] == "true" || attrSet(n, "selected") {
			if n.Style["background"] == "" && n.Style["background-color"] == "" {
				bg = s.theme.ContrastBg
				if n.Style["color"] == "" {
					fg = s.theme.ContrastFg
				}
			}
		}
		if c.click.Hovered() && g.Enabled() {
			pointer.CursorPointer.Add(g.Ops)
			if n.Hover == nil {
				bg = s.theme.ContrastBg
				bg.A = 42
				if c.click.Pressed() {
					bg.A = 78
				}
				fg = s.theme.Fg
			}
		}
		return s.box(g, n, bg, c.focused, func(g layout.Context) layout.Dimensions {
			if len(n.Children) == 1 && !notDisplayed(n.Children[0]) && n.Children[0].Tag == "img" {
				return s.picture(g, n.Children[0], fg)
			}
			if n.Tag == "select" {
				return layout.Flex{Alignment: layout.Middle, Gap: g.Dp(4)}.Layout(g,
					layout.Flexed(1, func(g layout.Context) layout.Dimensions { return s.label(g, n, fg, title, false) }),
					layout.Rigid(func(g layout.Context) layout.Dimensions {
						side := min(g.Dp(9), g.Constraints.Max.X, g.Constraints.Max.Y)
						var path clip.Path
						path.Begin(g.Ops)
						w := float32(side)
						path.MoveTo(f32.Pt(0, w*.3))
						path.LineTo(f32.Pt(w*.5, w*.8))
						path.LineTo(f32.Pt(w, w*.3))
						paint.FillShape(g.Ops, fg, clip.Stroke{Path: path.End(), Width: float32(max(1, g.Dp(1)))}.Op())
						return layout.Dimensions{Size: image.Pt(side, side)}
					}))
			}
			if n.before != nil {
				gap := s.length(g, n.Style["gap"], g.Constraints.Max.X, 0)
				if len(n.Children) == 0 {
					return layout.Flex{Alignment: layout.Middle, Gap: g.Dp(gap)}.Layout(g,
						layout.Rigid(func(g layout.Context) layout.Dimensions { return s.node(g, n.before, fg, depth+1) }),
						layout.Rigid(func(g layout.Context) layout.Dimensions { return s.label(g, n, fg, title, true) }))
				}
				children := append([]*Node{n.before}, n.Children...)
				return s.line(g, n, children, fg, depth+1, true, gap, nil)
			}
			if dims, ok := s.svgButton(g, n, fg, depth); ok {
				return dims
			}
			if n.Tag == "button" && len(n.Children) > 1 {
				switch n.Style["display"] {
				case "flex", "inline-flex", "grid":
					return s.children(g, n, fg, depth+1)
				}
			}
			return s.label(g, n, fg, title, true)
		})
	})
}

// Options expand inline, so the picker stays clipped to the owning plugin.
func (s *scene) selectBox(g layout.Context, n *Node, c *control, fg color.NRGBA) layout.Dimensions {
	value := n.Attr["value"]
	title := ""
	for _, ch := range n.Children {
		if notDisplayed(ch) || ch.Tag != "option" {
			continue
		}
		if attrSet(ch, "selected") || (attrSet(n, "value") && ch.Attr["value"] == value) {
			title = controlText(ch)
			break
		}
		if title == "" {
			title = controlText(ch)
		}
	}
	top := layout.Rigid(func(g layout.Context) layout.Dimensions {
		g.Constraints.Min.X = g.Constraints.Max.X
		return s.button(g, n, c, fg, 0, title, func() {
			if s.open == c {
				s.open = nil
			} else {
				s.open = c
			}
			g.Execute(op.InvalidateCmd{})
		})
	})
	bottom := layout.Rigid(func(g layout.Context) layout.Dimensions {
		if s.open != c || !g.Enabled() {
			return layout.Dimensions{}
		}
		g.Constraints.Max.Y = min(g.Constraints.Max.Y, g.Dp(220))
		return s.list(g, n, len(n.Children), func(g layout.Context, i int) layout.Dimensions {
			choice := n.Children[i]
			if notDisplayed(choice) || choice.Tag != "option" {
				return layout.Dimensions{}
			}
			if attrSet(choice, "disabled") {
				g = g.Disabled()
			}
			g.Constraints.Min.X = g.Constraints.Max.X
			g.Constraints.Min.Y = g.Dp(26)
			return s.button(g, choice, s.state(choice), fg, 0, controlText(choice), func() {
				s.open = nil
				v, ok := choice.Attr["value"]
				if !ok {
					v = controlText(choice)
				}
				s.send(Event{ID: n.ID, Type: "change", Value: v})
				g.Execute(op.InvalidateCmd{})
			})
		})
	})
	return layout.Flex{Axis: layout.Vertical}.Layout(g, top, bottom)
}

func placeholderColor(st map[string]string, fg color.NRGBA) color.NRGBA {
	fallback := fg
	fallback.A = uint8(float32(fg.A) * .65)
	hint := cssColor(st["placeholder-color"], fg, fallback)
	if v, err := strconv.ParseFloat(st["placeholder-opacity"], 32); err == nil && v >= 0 && v < 1 {
		hint.A = uint8(float64(hint.A) * v)
	}
	return hint
}

func (s *scene) editor(g layout.Context, n *Node, c *control, fg color.NRGBA) layout.Dimensions {
	if c.edit == nil {
		c.edit = new(widget.Editor)
	}
	e := c.edit
	e.ReadOnly = attrSet(n, "readonly")
	e.SingleLine = n.Tag == "input"
	e.Submit = e.SingleLine || n.Events["keydown"]
	e.Mask = 0
	e.InputHint = key.HintAny
	if n.Attr["type"] == "password" {
		e.Mask = '•'
		e.InputHint = key.HintPassword
	}
	e.MaxLen, _ = strconv.Atoi(n.Attr["maxlength"])
	e.MaxLen = max(0, e.MaxLen)
	value, has := n.Attr["value"]
	if !has {
		value = n.Text
	}
	// Never reset the editor for an unchanged render. It may contain a newer
	// local edit than the most recent snapshot received from the JS thread.
	if n.Edit >= c.editID && (value != c.model || (c.editID > 0 && e.Text() != value)) {
		c.editID = n.Edit
		c.model = value
		if e.Text() != value {
			e.SetText(value)
			e.SetCaret(e.Len(), e.Len())
			c.changed = false
		}
	}
	s.focus(g, n, c)
	submit := false
	for {
		ev, ok := e.Update(g)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			if text := e.Text(); text != c.model || c.changed {
				c.changed = true
				c.editID = max(n.Edit, c.editID) + 1
				s.send(Event{ID: n.ID, Edit: c.editID, Type: "input", Value: text})
			}
		case widget.SubmitEvent:
			submit = true
		}
	}
	if c.changed && (!c.focused || submit) {
		if n.Events["change"] {
			s.send(Event{ID: n.ID, Type: "change", Value: e.Text()})
		}
		c.changed = false
	}
	if submit {
		s.send(Event{ID: n.ID, Type: "keydown", Key: "Enter", Value: e.Text()})
	}
	return s.box(g, n, background(n, s.theme.Bg, fg), c.focused, func(g layout.Context) layout.Dimensions {
		g.Constraints.Min.X = g.Constraints.Max.X
		if !e.SingleLine {
			rows, _ := strconv.Atoi(n.Attr["rows"])
			if rows <= 0 {
				rows = 3
			}
			h := g.Dp(unit.Dp(min(rows, 30) * 20))
			g.Constraints.Min.Y = min(g.Constraints.Max.Y, h)
			g.Constraints.Max.Y = g.Constraints.Min.Y
		}
		ed := material.Editor(s.theme, e, n.Attr["placeholder"])
		ed.Color = fg
		label := material.Label(s.theme, s.fontSize(n), "")
		s.styleLabel(n, &label)
		ed.TextSize, ed.Font = label.TextSize, label.Font
		ed.LineHeight, ed.LineHeightScale = label.LineHeight, label.LineHeightScale
		ed.HintColor = placeholderColor(n.Style, fg)
		rec := op.Record(g.Ops)
		dims := ed.Layout(g)
		draw := rec.Stop()
		defer clip.Rect(image.Rectangle{Max: dims.Size}).Push(g.Ops).Pop()
		semantic.Editor.Add(g.Ops)
		semantic.LabelOp(cmp.Or(n.Attr["aria-label"], n.Attr["placeholder"])).Add(g.Ops)
		draw.Add(g.Ops)
		return dims
	})
}

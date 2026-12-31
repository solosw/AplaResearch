package nativevue

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func inlineContext(width int) (*scene, layout.Context) {
	s := &scene{View: &View{controls: make(map[int]*control)}, theme: material.NewTheme(), width: width, height: 400, rem: 14}
	g := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(width, 400)}}
	return s, g
}

func TestInlineMixedText(t *testing.T) {
	s, g := inlineContext(390)
	root := &Node{ID: 1, Tag: "p", Children: []*Node{
		{ID: 2, Tag: "#text", Text: "先  "},
		{ID: 3, Tag: "strong", Children: []*Node{{ID: 4, Tag: "em", Text: "read"}}},
		{ID: 5, Tag: "#text", Text: "  "},
		{ID: 6, Tag: "code", Children: []*Node{{ID: 7, Tag: "#text", Text: "go test"}}},
		{ID: 8, Tag: "#text", Text: "。"},
	}}
	ApplyStyles(root, `p{font-weight:400;line-height:2;user-select:text}code{color:var(--ink);background:color-mix(in srgb,currentColor 10%,transparent);padding:2px 4px;border-radius:5px}`, map[string]string{"--ink": "#fafafa"}, 390)
	d, ok := s.inline(g, root, s.theme.Fg, 0)
	if !ok || d.Size.Y != 28 || d.Size.X < 60 || d.Size.X > 200 {
		t.Fatalf("unexpected mixed line: %v, %v", d, ok)
	}
	for id, want := range map[int]string{2: "先  ", 4: "read", 5: "  ", 7: "go test", 8: "。"} {
		if c := s.controls[id]; c == nil || c.selection == nil || c.selection.Text() != want {
			t.Fatalf("missing selectable fragment %d: %q", id, want)
		}
	}
	p := paragraph{width: 390, nodes: 128, bytes: 8192}
	style := inlineStyle{label: material.Label(s.theme, 14, "")}
	for _, c := range root.Children {
		if !p.append(s, g, c, root, style, 0) {
			t.Fatal(c.Tag)
		}
	}
	if len(p.fragments) != 5 {
		t.Fatal(p.fragments)
	}
	if strong := p.fragments[1].style.label.Font; strong.Weight != font.Bold || strong.Style != font.Italic {
		t.Fatal(strong)
	}
	if p.fragments[2].width <= 0 {
		t.Fatal("lost inter-element spaces")
	}
	code := p.fragments[3].style
	if code.label.Color != (color.NRGBA{250, 250, 250, 255}) || code.background.A < 24 || code.background.A > 27 || code.padding.Left != 4 || code.radius != 5 {
		t.Fatal(code)
	}
}

func TestInlineButton(t *testing.T) {
	s, g := inlineContext(290)
	var router input.Router
	var events []Event
	s.send = func(e Event) { events = append(events, e) }
	root := &Node{ID: 1, Tag: "p", Children: []*Node{
		{ID: 2, Tag: "#text", Text: "Open "},
		{ID: 3, Tag: "code", Children: []*Node{{ID: 4, Tag: "button", Events: map[string]bool{"click": true}, Children: []*Node{{ID: 5, Tag: "#text", Text: "main.go"}}}}},
		{ID: 6, Tag: "#text", Text: " now"},
	}}
	ApplyStyles(root, "p{line-height:2;user-select:text}button{display:inline;color:#458899}", nil, 290)
	draw := func() {
		g.Ops.Reset()
		g.Source = router.Source()
		d, ok := s.inline(g, root, s.theme.Fg, 0)
		if !ok || d.Size.Y != 28 {
			t.Fatalf("broken inline layout: %v %v", d, ok)
		}
		router.Frame(g.Ops)
	}
	draw()
	var bounds image.Rectangle
	for _, n := range router.AppendSemantics(nil) {
		if n.Desc.Class == semantic.Button && n.Desc.Label == "main.go" {
			bounds = n.Desc.Bounds
		}
	}
	if bounds.Empty() || bounds.Min.X <= 0 || bounds.Max.X > 130 {
		t.Fatalf("invalid inline bounds %v", bounds)
	}
	pt := bounds.Min.Add(bounds.Max).Div(2)
	pos := f32.Pt(float32(pt.X), float32(pt.Y))
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	draw()
	draw()
	if len(events) != 1 || events[0].ID != 4 || events[0].Type != "click" {
		t.Fatalf("button event: %+v", events)
	}
}

func TestInlineWrapping(t *testing.T) {
	s, g := inlineContext(65)
	base := inlineStyle{label: material.Label(s.theme, 14, "")}
	for _, value := range []string{"你好，世界！这是一个换行测试。", "LongLongLongLongLongWord  hello world!", strings.Repeat("A\u0301", 25)} {
		p := paragraph{width: 65, x: 35}
		part := 0
		if !p.wrap(g, base, 3, value, &part) || p.row == 0 {
			t.Fatal(value, p.row)
		}
		var joined strings.Builder
		for _, f := range p.fragments {
			if f.x+f.width > p.width || strings.HasPrefix(f.style.label.Text, "\u0301") {
				t.Fatalf("bad fragment %q at %d+%d", f.style.label.Text, f.x, f.width)
			}
			joined.WriteString(f.style.label.Text)
		}
		if joined.String() != value {
			t.Fatal(joined.String())
		}
	}
	root := &Node{ID: 1, Tag: "p", Children: []*Node{{ID: 2, Tag: "#text", Text: "a\n\nb"}, {ID: 3, Tag: "br"}, {ID: 4, Tag: "small", Text: "end"}}}
	ApplyStyles(root, "p{line-height:24px}", nil, 65)
	if d, ok := s.inline(g, root, s.theme.Fg, 0); !ok || d.Size.Y != 96 {
		t.Fatal(ok, d)
	}
}

func TestHighlightedCode(t *testing.T) {
	s, g := inlineContext(400)
	block := &Node{ID: 1, Tag: "code", Children: []*Node{{ID: 2, Tag: "span", Children: []*Node{{ID: 3, Tag: "span", Text: "var"}, {ID: 4, Tag: "#text", Text: " x = 3\n  "}, {ID: 5, Tag: "span", Text: "return"}}}}}
	ApplyStyles(block, "code{white-space:pre;line-height:26px}", nil, 400)
	if d, ok := s.inline(g, block, s.theme.Fg, 0); !ok || d.Size.Y != 52 {
		t.Fatal(d, ok)
	}
	long := strings.Repeat("  x\n", 260)
	block.Children[0].Children[1].Text = long
	s.children(g, block, s.theme.Fg, 0)
	if c := s.controls[1]; c == nil || c.selection == nil || c.selection.Text() != "var"+long+"return" {
		t.Fatal("lost literal code")
	}
}

func TestTableAndListLayout(t *testing.T) {
	s, g := inlineContext(400)
	row := &Node{Tag: "tr", Children: []*Node{{Tag: "th", Text: "Name"}, {Tag: "th", Text: "Size"}}}
	ApplyStyles(row, "th{height:30px}", nil, 400)
	if d := s.children(g, row, s.theme.Fg, 0); d.Size != image.Pt(400, 30) {
		t.Fatal(d)
	}
	row.Tag = "ul"
	row.Children[0].Tag = "li"
	row.Children[1].Tag = "li"
	ApplyStyles(row, "li{height:30px}", nil, 400)
	if d := s.children(g, row, s.theme.Fg, 0); d.Size != image.Pt(400, 60) {
		t.Fatal(d)
	}
}

func TestInlineFallback(t *testing.T) {
	s, g := inlineContext(140)
	n := &Node{ID: 1, Tag: "p", Children: []*Node{{Tag: "#text", Text: "before"}, {Tag: "strong", Text: "after"}}}
	for _, display := range []string{"flex", "inline-flex", "grid"} {
		n.Style = map[string]string{"display": display}
		if _, ok := s.inline(g, n, s.theme.Fg, 0); ok {
			t.Fatal(display)
		}
	}
	n.Style = nil
	for _, c := range []*Node{
		{Tag: "button"}, {Tag: "a"}, {Tag: "input"}, {Tag: "div"}, {Tag: "span", Events: map[string]bool{"click": true}},
		{Tag: "span", Style: map[string]string{"position": "absolute"}}, {Tag: "span", Style: map[string]string{"display": "block"}},
		{Tag: "strong", Text: strings.Repeat("a", 8193)}, {Tag: "em", Text: strings.Repeat("a\n", 260)},
	} {
		n.Children[1] = c
		if _, ok := s.inline(g, n, s.theme.Fg, 0); ok {
			t.Fatal(c.Tag)
		}
	}
	if len(s.controls) > 0 {
		t.Fatal("fallback left controls")
	}
}

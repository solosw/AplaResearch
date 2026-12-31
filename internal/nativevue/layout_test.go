package nativevue

import (
	"image"
	"image/color"
	"slices"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

type viewFixture struct {
	view   View
	router input.Router
	ops    op.Ops
	theme  *material.Theme
	events []Event
}

func (f *viewFixture) draw(root *Node) {
	if f.theme == nil {
		f.theme = material.NewTheme()
		f.theme.TextSize = 14
	}
	f.ops.Reset()
	g := layout.Context{Ops: &f.ops, Source: f.router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 320))}
	f.view.Layout(g, f.theme, root, func(e Event) { f.events = append(f.events, e) })
	f.router.Frame(&f.ops)
}
func (f *viewFixture) click(root *Node, x, y float32) {
	pos := f32.Pt(x, y)
	f.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	f.draw(root)
	f.draw(root)
}
func TestNativeButtons(t *testing.T) {
	var f viewFixture
	button := &Node{ID: 3, Tag: "button", Attr: map[string]string{"aria-label": "Add port"}, Children: []*Node{{ID: 4, Tag: "svg"}}}
	root := &Node{ID: 1, Tag: "header", Style: map[string]string{"display": "flex", "justify-content": "space-between"}, Children: []*Node{{ID: 2, Tag: "span", Text: "Ports"}, button}}
	if got := controlText(button); got != "Add port" {
		t.Fatal(got)
	}
	f.draw(root)
	f.click(root, 370, 12)
	if !slices.Equal(f.events, []Event{{ID: 3, Type: "click"}}) {
		t.Fatal(f.events)
	}
	button.Attr["disabled"] = ""
	f.draw(root)
	f.click(root, 370, 12)
	if len(f.events) != 1 {
		t.Fatal(f.events)
	}
	button.Style = map[string]string{"display": "none"}
	f.draw(root)
	if len(f.view.controls) != 0 {
		t.Fatal("hidden control retained")
	}
}
func TestPasswordInput(t *testing.T) {
	var f viewFixture
	field := &Node{ID: 1, Tag: "input", Attr: map[string]string{"type": "password", "value": "example"}}
	f.draw(field)
	editor := f.view.controls[1].edit
	if editor.Mask == 0 || editor.InputHint != key.HintPassword {
		t.Fatal("missing password mask or keyboard hint")
	}
	field.Attr["type"] = "text"
	f.draw(field)
	if editor.Mask != 0 || editor.InputHint != key.HintAny {
		t.Fatal("password mode retained on a regular text field")
	}
}

func TestNativeInput(t *testing.T) {
	var f viewFixture
	n := &Node{Tag: "input", ID: 2, Attr: map[string]string{"value": "800", "focused": ""}, Events: map[string]bool{"change": true}}
	f.draw(n)
	f.draw(n)
	f.draw(n)
	c := f.view.controls[2]
	if c == nil || !c.focused {
		t.Fatal("expected autofocus")
	}
	f.router.Queue(key.EditEvent{Text: "0", Range: key.Range{Start: 3, End: 3}})
	f.draw(n)
	n = &Node{Tag: "input", ID: 2, Edit: 1, Attr: map[string]string{"value": "8000", "focused": ""}, Events: n.Events}
	f.draw(n)
	f.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	f.draw(n)
	want := []Event{{ID: 2, Edit: 1, Type: "input", Value: "8000"}, {ID: 2, Type: "change", Value: "8000"}, {ID: 2, Type: "keydown", Value: "8000", Key: "Enter"}}
	if !slices.Equal(f.events, want) || f.view.controls[2] != c {
		t.Fatalf("input %v", f.events)
	}
	n.Attr["value"] = ""
	f.draw(n)
	f.draw(n)
	if c.edit.Text() != "" || len(f.events) != 3 {
		t.Fatal("programmatic clear", f.events)
	}
	f.draw(nil)
	if f.view.controls != nil {
		t.Fatal("editor retained after unmount")
	}
}
func TestPendingEdits(t *testing.T) {
	var f viewFixture
	n := &Node{Tag: "input", ID: 7, Attr: map[string]string{"focused": ""}}
	for range 3 {
		f.draw(n)
	}
	for i, ch := range "abc" {
		if i == 2 {
			n.Edit = 1
			n.Attr["value"] = "a"
			f.draw(n)
		}
		f.router.Queue(key.EditEvent{Text: string(ch), Range: key.Range{Start: i, End: i}})
		f.draw(n)
	}
	if text := f.view.controls[7].edit.Text(); text != "abc" {
		t.Fatal(text)
	}
	n.Edit = 3
	n.Attr["value"] = ""
	f.draw(n)
	if text := f.view.controls[7].edit.Text(); text != "" {
		t.Fatal("submit did not clear", text)
	}
}

func TestNativeTextarea(t *testing.T) {
	var f viewFixture
	n := &Node{ID: 1, Tag: "textarea", Attr: map[string]string{"placeholder": "type a message"}}
	f.draw(n)
	f.click(n, 18, 14)
	f.router.Queue(key.EditEvent{Text: "hello\nworld"})
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 1, Edit: 1, Type: "input", Value: "hello\nworld"}}) {
		t.Fatal(f.events)
	}
}
func TestNativeChoice(t *testing.T) {
	var f viewFixture
	n := &Node{Tag: "input", ID: 1, Attr: map[string]string{"type": "checkbox"}}
	f.draw(n)
	f.click(n, 8, 8)
	sel := &Node{Tag: "select", ID: 2, Attr: map[string]string{"value": "a"}, Children: []*Node{{Tag: "option", ID: 3, Text: "server one", Attr: map[string]string{"value": "a"}}, {Tag: "option", ID: 4, Text: "server two", Attr: map[string]string{"value": "b"}}}}
	f.draw(sel)
	f.click(sel, 22, 12)
	f.click(sel, 22, 66)
	if !slices.Equal(f.events, []Event{{ID: 1, Type: "change", Checked: true}, {ID: 2, Type: "change", Value: "b"}}) || f.view.open != nil {
		t.Fatal(f.events)
	}
}
func viewRows(count int) *Node {
	root := &Node{ID: 1, Tag: "div", Children: make([]*Node, count)}
	for i := range root.Children {
		root.Children[i] = &Node{Tag: "button", ID: i + 2, Text: "visible row"}
	}
	return root
}
func TestNativeVirtualScroll(t *testing.T) {
	var f viewFixture
	root := viewRows(10000)
	f.draw(root)
	if len(f.view.controls) < 2 || len(f.view.controls) > 24 {
		t.Fatal(len(f.view.controls))
	}
	f.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(22, 91), Scroll: f32.Pt(0, 600)})
	f.draw(root)
	f.draw(root)
	if f.view.lists[1].Position.First < 1 || len(f.view.controls) > 24 {
		t.Fatal(f.view.lists[1].Position, len(f.view.controls))
	}
}
func TestNativeFollowShortContent(t *testing.T) {
	var f viewFixture
	root := viewRows(2)
	root.Attr = map[string]string{"data-scroll-to-end": ""}
	root.Style = map[string]string{"overflow-y": "auto", "height": "100vh"}
	f.draw(root)
	f.click(root, 14, 12)
	if !slices.Equal(f.events, []Event{{ID: 2, Type: "click"}}) {
		t.Fatal("first item must stay at the top", f.events)
	}
	root.Children = viewRows(120).Children
	f.draw(root)
	if f.view.controls[121] == nil || f.view.controls[2] != nil {
		t.Fatal("growing list did not follow the last row")
	}
}

func TestShortOutputDoesNotCoverToolbar(t *testing.T) {
	var f viewFixture
	rows := viewRows(1)
	rows.Attr = map[string]string{"data-scroll-to-end": ""}
	rows.Style = map[string]string{"overflow-y": "auto", "flex": "1"}
	root := &Node{ID: 10, Tag: "main", Style: map[string]string{"display": "flex", "flex-direction": "column", "height": "100vh"}, Children: []*Node{{ID: 11, Tag: "button", Text: "Stop"}, rows}}
	f.draw(root)
	f.click(root, 14, 12)
	if !slices.Equal(f.events, []Event{{ID: 11, Type: "click"}}) {
		t.Fatal(f.events)
	}
}

func TestNativeFollowOutput(t *testing.T) {
	var f viewFixture
	root := viewRows(120)
	root.Attr = map[string]string{"data-scroll-to-end": ""}
	root.Style = map[string]string{"overflow-y": "auto"}
	f.draw(root)
	if f.view.controls[121] == nil || f.view.controls[2] != nil {
		t.Fatal("expected last row")
	}
	root.Children = append(root.Children, &Node{ID: 122, Tag: "button", Text: "latest"})
	f.draw(root)
	if f.view.controls[122] == nil {
		t.Fatal("failed to follow append")
	}
	f.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(10, 42), Scroll: f32.Pt(0, -400)})
	f.draw(root)
	f.draw(root)
	root.Children = append(root.Children, &Node{ID: 123, Tag: "button", Text: "more"})
	f.draw(root)
	if f.view.controls[123] != nil {
		t.Fatal("followed output while reading scrollback")
	}
}
func TestNativeEditorFocus(t *testing.T) {
	var f viewFixture
	n := &Node{ID: 2, Tag: "input", Attr: map[string]string{"focused": "", "value": "address"}, Events: map[string]bool{"focus": true, "blur": true}}
	f.draw(n)
	f.draw(n)
	delete(n.Attr, "focused")
	f.draw(n)
	f.draw(n)
	if !slices.Equal(f.events, []Event{{ID: 2, Type: "focus", Value: "address"}, {ID: 2, Type: "blur", Value: "address"}}) {
		t.Fatal(f.events)
	}
}
func TestNativePinnedComposer(t *testing.T) {
	var f viewFixture
	rows := viewRows(1000)
	rows.Style = map[string]string{"overflow-y": "auto", "flex": "1"}
	input := &Node{ID: 1005, Tag: "textarea", Events: map[string]bool{"keydown": true}}
	root := &Node{ID: 0, Tag: "main", Style: map[string]string{"display": "flex", "flex-direction": "column", "height": "100vh"}, Children: []*Node{{ID: 1004, Tag: "header", Text: "Chat"}, rows, input}}
	f.draw(root)
	f.click(root, 10, 280)
	if c := f.view.controls[input.ID]; c == nil || !c.focused {
		t.Fatal("composer not reachable below flexed scroll area")
	}
	f.router.Queue(key.EditEvent{Text: "hello"})
	f.draw(root)
	f.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	f.draw(root)
	if !slices.Equal(f.events, []Event{{ID: 1005, Edit: 1, Type: "input", Value: "hello"}, {ID: 1005, Type: "keydown", Value: "hello", Key: "Enter"}}) {
		t.Fatal(f.events)
	}
}
func TestNativeFormGrid(t *testing.T) {
	var f viewFixture
	root := &Node{ID: 1, Tag: "div", Style: map[string]string{"display": "grid", "grid-template-columns": "minmax(0,1fr) minmax(0,1fr) auto", "gap": "7px"}, Children: []*Node{{ID: 2, Tag: "input"}, {ID: 3, Tag: "input"}, {ID: 4, Tag: "button", Text: "Go"}}}
	f.draw(root)
	f.click(root, 22, 12)
	f.router.Queue(key.EditEvent{Text: "1080"})
	f.draw(root)
	f.click(root, 235, 12)
	f.router.Queue(key.EditEvent{Text: "9000"})
	f.draw(root)
	f.click(root, 390, 12)
	if !slices.Equal(f.events, []Event{{ID: 2, Edit: 1, Type: "input", Value: "1080"}, {ID: 3, Edit: 1, Type: "input", Value: "9000"}, {ID: 4, Type: "click"}}) {
		t.Fatal(f.events)
	}
}
func (f *viewFixture) bounds(label string) image.Rectangle {
	for _, n := range f.router.AppendSemantics(nil) {
		if n.Desc.Label == label {
			return n.Desc.Bounds
		}
	}
	return image.Rectangle{}
}

func TestFixedAndFlexibleTracks(t *testing.T) {
	var f viewFixture
	root := &Node{ID: 1, Tag: "div", Children: []*Node{
		{ID: 2, Tag: "button", Text: "name"}, {ID: 3, Tag: "button", Text: "status"},
	}}
	ApplyStyles(root, "div {display:grid; grid-template-columns: 112px minmax(0,1fr); gap:8px}", nil, 400)
	f.draw(root)
	left, right := f.bounds("name"), f.bounds("status")
	if left.Dx() != 112 || right.Min.X != 120 || right.Max.X != 400 {
		t.Fatal(left, right)
	}
}

func TestPopupDoesNotMoveComposer(t *testing.T) {
	var f viewFixture
	input := &Node{ID: 2, Tag: "textarea", Attr: map[string]string{"placeholder": "message"}}
	root := &Node{ID: 1, Tag: "div", Children: []*Node{input}}
	css := "div { position:relative; margin-top:120px } button { position:absolute; bottom:100%; right:0; width:fit-content }"
	ApplyStyles(root, css, nil, 400)
	f.draw(root)
	before := f.bounds("message")
	root.Children = append(root.Children, &Node{ID: 3, Tag: "button", Text: "popup"})
	ApplyStyles(root, css, nil, 400)
	f.draw(root)
	after, popup := f.bounds("message"), f.bounds("popup")
	if before.Empty() || before != after || popup.Empty() || popup.Max.X != 400 || popup.Dx() > 140 || popup.Max.Y != 120 {
		t.Fatal(before, after, popup)
	}
	p := popup.Min.Add(popup.Max).Div(2)
	f.click(root, float32(p.X), float32(p.Y))
	if !slices.Equal(f.events, []Event{{ID: 3, Type: "click"}}) {
		t.Fatal(f.events)
	}
}

func TestPopupPercentageHeight(t *testing.T) {
	var f viewFixture
	root := &Node{ID: 1, Tag: "div", Children: []*Node{{ID: 2, Tag: "button", Text: "popup"}}}
	ApplyStyles(root, "div{height:160px;padding:10px}button{position:absolute;top:0;right:0;height:150px;max-height:50%}", nil, 400)
	f.draw(root)
	if got := f.bounds("popup"); got.Dy() != 80 || got.Min.Y != 0 || got.Max.X != 400 {
		t.Fatal(got)
	}
}

func TestPlaceholderThemeAndHeight(t *testing.T) {
	n := &Node{Tag: "textarea"}
	css := "textarea {color:white} input::placeholder, textarea::placeholder {color:var(--hint);opacity:.5; display:none} @media (max-height: 320px) { textarea {min-height:24px} }"
	parseStyles(css, 400, 320).apply(n, nil, map[string]string{"--hint": "#abcdef"})
	if n.Style["color"] != "white" || n.Style["opacity"] != "" || notDisplayed(n) || n.Style["min-height"] != "24px" {
		t.Fatal(n.Style)
	}
	if got := placeholderColor(n.Style, color.NRGBA{}); got != (color.NRGBA{R: 171, G: 205, B: 239, A: 127}) {
		t.Fatal(got)
	}
}

func TestNativeStyles(t *testing.T) {
	for _, s := range []string{"#ff0055", "#f05", "#ff0055ff", "rgb(255,0,85)"} {
		if uiColor(s, color.NRGBA{}) != (color.NRGBA{R: 255, B: 85, A: 255}) {
			t.Fatal(s)
		}
	}
	if cssDP(".5rem", 0) != 7 || cssDP("auto", 12) != 12 || cssDP("NaN", 1) != 1 {
		t.Fatal("length")
	}
}
func BenchmarkNativeVisibleRows(b *testing.B) {
	var f viewFixture
	root := viewRows(100000)
	f.draw(root)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		f.draw(root)
	}
}

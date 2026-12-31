package nativevue

import (
	"image"
	"image/color"
	"net/url"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func TestSVGPaths(t *testing.T) {
	for data, want := range map[string]f32.Point{
		"m6 8 2 2-2 2m4 0h4":               f32.Pt(14, 12),
		"M1 2c0 1 2 3 4 5s2 2 3 4 2 3 4 5": f32.Pt(12, 16),
		"M1 2S3 4 5 6L9 10s3 4 5 6":        f32.Pt(14, 16),
		"M12 19V5 M5 12l7-7 7 7":           f32.Pt(19, 12),
		"M3 12a9 9 0 1 1 3 6.7":            f32.Pt(6, 18.7),
		"M5 12h.2m6.8 0h.2m6.8 0h.2":       f32.Pt(19.2, 12),
		"M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM2 12h20M12 2c-5.5 4-5.5 16 0 20 5.5-4 5.5-16 0-20Z": f32.Pt(12, 2),
		"M9 5h8q3 0 3 3v11q0 3-3 3H9q-3 0-3-3V8q0-3 3-3ZM3 17V6q0-4 4-4h8":                             f32.Pt(15, 2),
	} {
		var p clip.Path
		p.Begin(new(op.Ops))
		budget := 256
		ok := svgPath(&p, data, &budget)
		p.End()
		if !ok || p.Pos().Sub(want).Mul(100).Round() != (image.Point{}) {
			t.Errorf("%s: %v, %v", data, ok, p.Pos())
		}
	}
}

func TestSVGAddressIcon(t *testing.T) {
	s := scene{View: new(View), theme: material.NewTheme(), rem: 20}
	g := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Constraints{Max: image.Pt(800, 800)}}
	ellipse := &Node{Tag: "ellipse", Attr: map[string]string{"cx": "12", "cy": "12", "rx": "4", "ry": "9"}}
	icon := &Node{Tag: "svg", Attr: map[string]string{"viewBox": "0 0 24 24"}, Children: []*Node{ellipse}}
	ApplyStyles(icon, "svg {width:1rem;height:1rem;margin-bottom:6px;stroke:currentColor;fill:none;opacity:.75}", nil, 400)
	if d, ok := s.svg(g, icon, color.NRGBA{A: 255}); !ok || d.Size != image.Pt(40, 52) {
		t.Fatalf("ellipse with margin: %v %v", d.Size, ok)
	}
	icon.Style["width"] = "500px"
	if d, ok := s.svg(g, icon, color.NRGBA{A: 255}); !ok || d.Size.X != 512 {
		t.Fatal("unbounded width", d.Size)
	}
	ellipse.Attr["rx"] = "0"
	if _, ok := s.svg(g, icon, color.NRGBA{A: 255}); ok {
		t.Fatal("zero radius ellipse")
	}
}

func TestSVGMenuShortcut(t *testing.T) {
	var f viewFixture
	button := &Node{Tag: "button", ID: 1, Children: []*Node{
		{Tag: "svg", ID: 2, Attr: map[string]string{"viewBox": "0 0 24 24"}, Children: []*Node{{Tag: "path", ID: 3, Attr: map[string]string{"d": "M3 4h18v16H3z"}}}},
		{Tag: "#text", ID: 4, Text: "File"},
		{Tag: "span", ID: 5, Text: "@"},
	}}
	ApplyStyles(button, "button {display:flex;width:100%;gap:10px;justify-content:flex-start;padding:0} svg {width:16px;height:16px} span {margin-left:auto}", nil, 400)
	f.draw(button)
	if shortcut := f.bounds("@"); shortcut.Empty() || shortcut.Min.X < 370 || shortcut.Min.X >= 400 {
		t.Fatal("shortcut should keep its auto margin", shortcut)
	}
}

func TestSVGMask(t *testing.T) {
	wrap := func(svg string) string {
		return `url("data:image/svg+xml,` + url.PathEscape(svg) + `") center / contain no-repeat`
	}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16">`
	const outline = `<path fill="none" stroke="black" stroke-linejoin="round" d="M3 1.5h6l4 4v9H3zM9 1.5v4h4"/>`
	const filled = `<path d="M1 2c0 1 2 3 4 5s2 2 3 4z"/>`
	for _, body := range []string{outline, filled} {
		st := map[string]string{"mask": wrap(svg + body + "</svg>"), "background-color": "#f08", "color": "#aaa"}
		icon := maskIcon(st)
		if icon == nil || icon.Tag != "svg" || icon.Style["color"] != "#f08" || st["color"] != "#aaa" || len(icon.Children) != 1 {
			t.Fatal(icon, st)
		}
		path := icon.Children[0].Attr
		if body == outline && (path["fill"] != "none" || path["stroke"] != "currentColor") || body == filled && path["fill"] != "currentColor" {
			t.Fatal(path)
		}
	}
	button := &Node{Tag: "button", Attr: map[string]string{"class": "file"}}
	ApplyStyles(button, "button{margin-bottom:12px}.file{margin:0}.file::before{content:'';mask:"+wrap(svg+filled+"</svg>")+";background-color:#f08}", nil, 400)
	if button.before == nil || button.before.Style["color"] != "#f08" || button.Style["margin-bottom"] != "" {
		t.Fatal(button.before, button.Style)
	}
	ApplyStyles(button, "", nil, 400)
	if button.before != nil {
		t.Fatal("stale mask")
	}
	for _, mask := range []string{
		"url(file:///test)", "url(data:image/svg+xml,%zz)", "url(data:image/png,ABC)",
		wrap(svg + filled + "</svg><svg/>"), wrap(svg + outline + filled + "</svg>"),
		wrap(svg + `<path onload="x" d="M2 3h2"/></svg>`), wrap(svg + `<use href="#item"/></svg>`),
		wrap(svg + `<path d="M0 0` + strings.Repeat("h1", 256) + `"/></svg>`),
		wrap(strings.Repeat("a", 4097)), wrap(`<svg viewBox="0 0 0 16">` + filled + "</svg>"),
	} {
		if icon := maskIcon(map[string]string{"mask": mask}); icon != nil {
			t.Fatalf("invalid mask accepted: %.64q", mask)
		}
	}
}

func TestSVGButtons(t *testing.T) {
	s := scene{View: new(View), theme: material.NewTheme()}
	g := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Constraints{Max: image.Pt(400, 100)}}
	fg := color.NRGBA{127, 82, 15, 255}
	path := &Node{Tag: "path", Attr: map[string]string{"d": "M12 3v18M3 12h18"}}
	icon := &Node{Tag: "svg", Attr: map[string]string{"viewBox": "0 0 24 24", "class": "icon"}, Children: []*Node{path}}
	n := &Node{ID: 1, Tag: "button", Attr: map[string]string{"aria-label": "Add"}, Children: []*Node{icon}}
	ApplyStyles(n, ".icon {width: 15px;height: 15px;stroke:currentColor;stroke-width:1.7;fill:none}", nil, 400)
	if got := svgColor("currentColor", fg, .5); got != (color.NRGBA{127, 82, 15, 128}) {
		t.Fatal(got)
	}
	if d, ok := s.svgButton(g, n, fg, 0); !ok || d.Size != image.Pt(30, 30) {
		t.Fatalf("icon only %v, %v", ok, d)
	}
	n.Children = append(n.Children, &Node{Tag: "#text", Text: "Add"})
	if d, ok := s.svgButton(g, n, fg, 0); !ok || d.Size.X <= 38 {
		t.Fatalf("icon with label %v, %v", ok, d)
	}
	n.Children = n.Children[:1]
	for _, invalid := range []string{"", "L2 2", "M0 0x3 2", "M0 0a3 4 1 1 1 1 1", "M0 0L999999 0", "M0 0Z3", "M1 2" + strings.Repeat("h1", 257)} {
		path.Attr["d"] = invalid
		if _, ok := s.svgButton(g, n, fg, 0); ok || controlText(n) != "Add" {
			t.Fatalf("missing fallback for %.40q", invalid)
		}
	}
}

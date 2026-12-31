package nativevue

import (
	"cmp"
	"encoding/xml"
	"io"
	"maps"
	"net/url"
	"strings"

	"gioui.org/op"
	"gioui.org/op/clip"
)

// maskIcon accepts only local, percent-encoded monochrome path masks. The
// optional CSS position and repeat suffix never reaches the SVG decoder.
func maskIcon(st map[string]string) *Node {
	mask := cmp.Or(st["mask"], st["-webkit-mask"])
	if len(mask) > 8192 || !strings.HasPrefix(mask, "url(") {
		return nil
	}
	raw, _, ok := strings.Cut(mask[4:], ")")
	if !ok {
		return nil
	}
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && (raw[0] == '\'' || raw[0] == '"') && raw[len(raw)-1] == raw[0] {
		raw = raw[1 : len(raw)-1]
	}
	data, ok := strings.CutPrefix(raw, "data:image/svg+xml,")
	if !ok {
		return nil
	}
	source, err := url.PathUnescape(data)
	if err != nil || len(source) > 4096 {
		return nil
	}
	// Require exactly one path. Reject references, scripts, nested markup,
	// directives and non-geometry attributes rather than passing them on.
	dec := xml.NewDecoder(strings.NewReader(strings.TrimSpace(source)))
	var box, d, fill, stroke string
	for _, tag := range []string{"svg", "path"} {
		tok, err := dec.Token()
		start, ok := tok.(xml.StartElement)
		if err != nil || !ok || start.Name.Local != tag || start.Name.Space != "" && start.Name.Space != "http://www.w3.org/2000/svg" {
			return nil
		}
		for _, a := range start.Attr {
			if a.Name.Space != "" {
				return nil
			}
			switch tag + "." + a.Name.Local {
			case "svg.xmlns", "path.stroke-linejoin":
			case "svg.viewBox":
				box = a.Value
			case "path.d":
				d = a.Value
			case "path.fill":
				fill = a.Value
			case "path.stroke":
				stroke = a.Value
			default:
				return nil
			}
		}
	}
	for range 2 {
		tok, err := dec.Token()
		if _, ok := tok.(xml.EndElement); !ok || err != nil {
			return nil
		}
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	if b := svgViewBox(box); b[2] < 1 || b[3] < 1 {
		return nil
	}
	path := &Node{Tag: "path", Attr: map[string]string{"d": d, "fill": "currentColor"}}
	if fill == "none" && stroke == "black" {
		path.Attr["fill"], path.Attr["stroke"] = "none", "currentColor"
	} else if fill != "" && fill != "black" || stroke != "" {
		return nil
	}
	var p clip.Path
	p.Begin(new(op.Ops))
	budget := 256
	ok = svgPath(&p, d, &budget)
	p.End()
	if !ok {
		return nil
	}
	style := maps.Clone(st)
	style["color"] = cmp.Or(st["background-color"], st["color"])
	return &Node{Tag: "svg", Attr: map[string]string{"viewBox": box}, Style: style, Children: []*Node{path}}
}

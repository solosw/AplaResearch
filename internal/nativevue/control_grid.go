package nativevue

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/go-text/typesetting/segmenter"
)

// The plugin tree is also the source for subsequent theme changes. Resolve
// colors on a private snapshot, in the scope of this grid's CSS variables.
func prepareGrids(sheet *cssSheet, n *Node, path []*Node) error {
	path = append(path, n)
	if n.Grid == nil {
		for _, child := range n.Children {
			if err := prepareGrids(sheet, child, path); err != nil {
				return err
			}
		}
		return nil
	}
	g := *n.Grid
	if g.Cols < 2 || g.Cols > 320 || g.Rows < 1 || g.Rows > 140 || len(g.Lines) > g.Rows {
		return errFrame
	}
	if g.Cursor != nil {
		c := *g.Cursor
		if c.X < 0 || c.X >= g.Cols || c.Y < 0 || c.Y >= g.Rows {
			return errFrame
		}
		switch c.Shape {
		case "", "block", "bar", "underline":
		default:
			return errFrame
		}
		g.Cursor = &c
	}
	lookup := func(name string, _ int) string {
		if strings.HasPrefix(name, "--") {
			for i := len(path) - 1; i >= 0; i-- {
				if value, ok := path[i].Style[name]; ok {
					return value
				}
			}
		}
		return ""
	}
	colors := make(map[string]string)
	resolve := func(raw string) string {
		if !strings.Contains(raw, "var(") {
			return raw
		}
		if value, ok := colors[raw]; ok {
			return value
		}
		value := sheet.resolve(raw, lookup, 0)
		colors[raw] = value
		return value
	}
	var seg segmenter.Segmenter
	g.Lines = slices.Clone(g.Lines)
	for y, line := range g.Lines {
		if len(line) > g.Cols {
			return errFrame
		}
		g.Lines[y] = slices.Clone(line)
		cells := 0
		for x, r := range line {
			if r.Width < 0 || r.Width > 2 || r.Text == "" || len(r.FG) > 256 || len(r.BG) > 256 || !utf8.ValidString(r.Text) || strings.ContainsAny(r.Text, "\r\n\t\x00") {
				return errFrame
			}
			if r.Width != 1 {
				if len(r.Text) > 128 {
					return errFrame
				}
				if _, size := utf8.DecodeRuneInString(r.Text); size < len(r.Text) {
					seg.InitWithString(r.Text)
					it := seg.GraphemeIterator()
					if !it.Next() || it.Next() {
						return errFrame
					}
				}
			}
			cells += gridWidth(r)
			if cells > g.Cols {
				return errFrame
			}
			r.FG, r.BG = resolve(r.FG), resolve(r.BG)
			g.Lines[y][x] = r
		}
	}
	n.Grid = &g
	return nil
}

package main

import (
	"encoding/json"
	"fmt"
	"image/color"
	"strings"
	"unicode/utf8"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/solosw/AplaResearch/sdk/gopage"
)

// Only numeric palette entries can generate styles. PTY text and links
// never become CSS, markup or control attributes.
func ansiColor(value int) string {
	if value >= 1<<24 {
		return fmt.Sprintf("#%06x", value&0xffffff)
	}
	index := value - 1
	if index < 16 {
		names := [...]string{"Black", "Red", "Green", "Yellow", "Blue", "Magenta", "Cyan", "White"}
		fallback := [...]string{
			"#252525", "var(--ansiRed,#b62e3d)", "var(--ansiGreen,#067450)", "var(--ansiYellow,#916600)",
			"var(--ansiBlue,#215fb2)", "var(--ansiMagenta,#9347a6)", "var(--ansiCyan,#077585)", "#d4d4d4",
			"#808080", "#f14c4c", "#23d18b", "#f5f543", "#3b8eea", "#d670d6", "#29b8db", "#ffffff",
		}
		name := names[index%8]
		if index >= 8 {
			name = "Bright" + name
		}
		return "var(--vscode-terminal-ansi" + name + "," + fallback[index] + ")"
	}
	if index < 232 {
		levels := [...]int{0, 95, 135, 175, 215, 255}
		i := index - 16
		return fmt.Sprintf("#%02x%02x%02x", levels[i/36], levels[i/6%6], levels[i%6])
	}
	return fmt.Sprintf("#%06x", (8+(index-232)*10)*0x010101)
}

var palette = func() (colors [256]string) {
	for i := range colors {
		colors[i] = ansiColor(i + 1)
	}
	return
}()

func gridColor(v *cvt.Emulator, c color.Color) string {
	switch val := c.(type) {
	case nil:
		return ""
	case ansi.BasicColor:
		c = v.IndexedColor(int(val))
	case ansi.IndexedColor:
		c = v.IndexedColor(int(val))
	}
	if i, ok := c.(ansi.IndexedColor); ok {
		return palette[i]
	}
	r, g, b, _ := c.RGBA()
	return ansiColor(1<<24 | int(r>>8)<<16 | int(g>>8)<<8 | int(b>>8))
}

func gridStyle(v *cvt.Emulator, s uv.Style) gopage.Run {
	r := gopage.Run{
		FG: gridColor(v, s.Fg), BG: gridColor(v, s.Bg),
		Bold: s.Attrs&uv.AttrBold != 0, Italic: s.Attrs&uv.AttrItalic != 0,
		Underline: s.Underline != uv.UnderlineNone, Strike: s.Attrs&uv.AttrStrikethrough != 0,
	}
	if s.Attrs&uv.AttrReverse != 0 {
		r.FG, r.BG = r.BG, r.FG
		if r.FG == "" {
			r.FG = "var(--canvas)"
		}
		if r.BG == "" {
			r.BG = "var(--text)"
		}
	}
	return r
}

// Adjacent single-cell runes share a string and a style. Combining clusters
// and wide glyphs each need a separate run to retain their cell boundaries.
type gridLine struct {
	runs  []gopage.Run
	text  strings.Builder
	style gopage.Run
}

func (l *gridLine) add(style gopage.Run, text string) {
	if style.Width != 1 || style != l.style {
		l.flush()
		if style.Width != 1 {
			style.Text = text
			l.runs = append(l.runs, style)
			return
		}
		l.style = style
	}
	l.text.WriteString(text)
}

func (l *gridLine) flush() {
	if l.text.Len() != 0 {
		r := l.style
		r.Text = l.text.String()
		l.runs = append(l.runs, r)
		l.text.Reset()
	}
}

func snapshot(v *cvt.Emulator, mouse bool) *gopage.Grid {
	g := &gopage.Grid{Cols: min(v.Width(), 320), Rows: min(v.Height(), 140), Mouse: mouse}
	g.Lines = make([][]gopage.Run, g.Rows)
	offset := v.ScrollOffset()
	pos := v.CursorPosition()
	if !v.CursorHidden() && pos.X >= 0 && pos.X < g.Cols && pos.Y+offset >= 0 && pos.Y+offset < g.Rows {
		shape := "block"
		switch style, _ := v.CursorStyle(); style {
		case cvt.CursorBar:
			shape = "bar"
		case cvt.CursorUnderline:
			shape = "underline"
		}
		g.Cursor = &gopage.Cursor{X: pos.X, Y: pos.Y + offset, Shape: shape}
	}
	for y := range g.Lines {
		row := y - offset
		var line gridLine
		spaces := 0
		for x := 0; x < g.Cols; x++ {
			var cell *uv.Cell
			if row < 0 {
				cell = v.ScrollbackCellAt(x, v.ScrollbackLen()+row)
			} else {
				cell = v.CellAt(x, row)
			}
			// Delay unpainted blanks so empty rows and right margins cost nothing.
			if cell == nil || cell.Width == 0 || (cell.Content == " " || cell.Content == "") && cell.Style.IsZero() {
				spaces++
				continue
			}
			if spaces != 0 {
				line.add(gopage.Run{Width: 1}, strings.Repeat(" ", spaces))
				spaces = 0
			}
			r := gridStyle(v, cell.Style)
			r.Width = cell.Width
			text := cell.Content
			if r.Width < 1 || r.Width > 2 || x+r.Width > g.Cols {
				r.Width, text = 1, "�"
			}
			x += r.Width - 1
			if cell.Style.Attrs&uv.AttrConceal != 0 || text == "" {
				text = strings.Repeat(" ", r.Width)
				r.Width = 1
			} else if len(text) >= 128 || !utf8.ValidString(text) {
				text = "�"
			} else if _, n := utf8.DecodeRuneInString(text); r.Width == 1 && n < len(text) {
				r.Width = 0
			}
			line.add(r, text)
		}
		line.flush()
		g.Lines[y] = line.runs
	}
	return g
}

// Drop styles first. If necessary keep just the base rune of each cluster.
// At 320 columns, a row then has at most 213 runs (alternating double and
// single widths), with at most six JSON bytes per rune and 15 per run.
func compactGrid(g *gopage.Grid) {
	for pass := range 2 {
		for y, runs := range g.Lines {
			var line gridLine
			for _, r := range runs {
				if pass == 1 && r.Width != 1 {
					_, n := utf8.DecodeRuneInString(r.Text)
					r.Text = r.Text[:n]
					r.Width = max(1, r.Width)
				}
				line.add(gopage.Run{Width: r.Width}, r.Text)
			}
			line.flush()
			g.Lines[y] = line.runs
		}
		if pass == 0 {
			if raw, _ := json.Marshal(g); len(raw) <= 700<<10 {
				return
			}
		}
	}
}

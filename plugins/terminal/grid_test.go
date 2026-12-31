package main

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/solosw/AplaResearch/sdk/gopage"
)

func gridEmulator(t *testing.T, w, h int) *cvt.Emulator {
	t.Helper()
	v := cvt.NewEmulator(w, h)
	go io.Copy(io.Discard, v)
	t.Cleanup(func() { v.Close() })
	return v
}

func TestGridUnicodeAndStyles(t *testing.T) {
	v := gridEmulator(t, 32, 3)
	v.WriteString("ab中e\u0301!\x1b[1;3;4;9;31;48;2;1;2;3mXY\x1b[0;7mR\x1b[0;8mhidden\x1b[0m>\x1b[6 q")
	g := snapshot(v, true)
	if !g.Mouse || g.Cols != 32 || g.Rows != 3 || g.Cursor == nil || *g.Cursor != (gopage.Cursor{X: 16, Y: 0, Shape: "bar"}) {
		t.Fatalf("bad viewport: %+v cursor=%+v", g, g.Cursor)
	}
	row := g.Lines[0]
	if len(row) < 6 || row[0].Text != "ab" || row[0].Width != 1 || row[1].Text != "中" || row[1].Width != 2 || row[2].Text != "e\u0301" || row[2].Width != 0 || row[3].Text != "!" {
		t.Fatalf("graphemes: %+v", row)
	}
	if r := row[4]; r.Text != "XY" || !r.Bold || !r.Italic || !r.Underline || !r.Strike || !strings.Contains(r.FG, "ansiRed") || r.BG != "#010203" {
		t.Fatalf("style: %+v", r)
	}
	if r := row[5]; r.FG != "var(--canvas)" || r.BG != "var(--text)" {
		t.Fatalf("reverse: %+v", r)
	}
	var text string
	for _, r := range row {
		text += r.Text
	}
	if text != "ab中e\u0301!XYR      >" {
		t.Fatalf("conceal: %q", text)
	}
	v.WriteString("\x1b[?25l\r\n\x1b[38;5;196mA\x1b[38;5;245mB\x1b[7;33;44mC")
	g = snapshot(v, false)
	if g.Mouse || g.Cursor != nil {
		t.Fatalf("hidden cursor: %+v", g.Cursor)
	}
	if r := g.Lines[1]; len(r) != 3 || r[0].FG != "#ff0000" || r[1].FG != "#8a8a8a" || !strings.Contains(r[2].FG, "ansiBlue") || !strings.Contains(r[2].BG, "ansiYellow") {
		t.Fatalf("palette: %+v", r)
	}
}

func TestGridViewport(t *testing.T) {
	v := gridEmulator(t, 12, 3)
	v.WriteString("one\r\ntwo\r\nthree\r\nfour\x1b[4 q")
	v.SetScrollOffset(1)
	g := snapshot(v, false)
	if g.Cursor != nil || len(g.Lines) != 3 {
		t.Fatalf("offscreen cursor: %+v", g)
	}
	for y, want := range []string{"one", "two", "three"} {
		if r := g.Lines[y]; len(r) != 1 || r[0].Text != want {
			t.Fatalf("row %d: %+v", y, r)
		}
	}
	v.WriteString("\x1b[1;2H")
	if cur := snapshot(v, false).Cursor; cur == nil || *cur != (gopage.Cursor{X: 1, Y: 1, Shape: "underline"}) {
		t.Fatalf("offset cursor: %+v", cur)
	}
	v.WriteString("\x1b[?1049h\x1b[Halternate")
	if r := snapshot(v, false).Lines[0]; len(r) != 1 || r[0].Text != "alternate" {
		t.Fatalf("alt screen: %+v", r)
	}
	v.WriteString("\x1b[?1049l")
	if r := snapshot(v, false).Lines[2]; len(r) != 1 || r[0].Text != "four" {
		t.Fatalf("restored screen: %+v", r)
	}
	v.Resize(20, 6)
	if g := snapshot(v, false); g.Cols != 20 || g.Rows != 6 || len(g.Lines) != 6 {
		t.Fatalf("resized: %+v", g)
	}
}

func TestGridBoundedClusters(t *testing.T) {
	v := gridEmulator(t, 8, 1)
	v.SetCell(1, 0, &uv.Cell{Content: "E" + strings.Repeat("\u0301", 1000), Width: 1})
	v.SetCell(3, 0, &uv.Cell{Content: "中" + strings.Repeat("\u0301", 1000), Width: 2})
	v.SetCell(5, 0, &uv.Cell{Content: "F", Width: 1})
	r := snapshot(v, false).Lines[0]
	if len(r) != 3 || r[0].Text != " � " || r[1].Width != 2 || r[1].Text != "�" || r[2].Text != "F" {
		t.Fatalf("cluster limit: %+v", r)
	}
}

func TestGridDimensions(t *testing.T) {
	v := gridEmulator(t, 321, 141)
	v.SetCell(319, 139, &uv.Cell{Content: "中", Width: 2})
	g := snapshot(v, false)
	if g.Cols != 320 || g.Rows != 140 || len(g.Lines) != 140 || len(g.Lines[139]) != 1 || utf8.RuneCountInString(g.Lines[139][0].Text) != 320 {
		t.Fatalf("viewport exceeds panel limits: %d×%d", g.Cols, g.Rows)
	}
}

func TestCompactGridRetainsClusters(t *testing.T) {
	v := gridEmulator(t, 13, 1)
	v.WriteString("a\x1b[31mb\x1b[42mc\x1b[0me\u0301中")
	g := snapshot(v, false)
	compactGrid(g)
	r := g.Lines[0]
	if len(r) != 3 || r[0] != (gopage.Run{Text: "abc", Width: 1}) || r[1] != (gopage.Run{Text: "e\u0301"}) || r[2] != (gopage.Run{Text: "中", Width: 2}) {
		t.Fatalf("unexpected compacted row: %+v", r)
	}
}

func TestCompactGrid(t *testing.T) {
	g := &gopage.Grid{Cols: 320, Rows: 140, Lines: make([][]gopage.Run, 140)}
	for y := range g.Lines {
		for x := 0; x < 320; {
			r := gopage.Run{Text: "&", Width: 1, Bold: true, FG: palette[x%16]}
			switch x % 3 {
			case 0:
				r.Text = "<" + strings.Repeat("\u0301", 62)
				r.Width = 2
			case 2:
				if y%2 != 0 {
					r.Text = ">" + strings.Repeat("\u0301", 62)
					r.Width = 0
				}
			}
			x += max(1, r.Width)
			g.Lines[y] = append(g.Lines[y], r)
		}
	}
	compactGrid(g)
	b, err := json.Marshal(g)
	if err != nil || len(b) > 700<<10 {
		t.Fatalf("encoded size %d: %v", len(b), err)
	}
	for y, row := range g.Lines {
		x := 0
		for _, r := range row {
			if r.Bold || r.FG != "" || r.Width == 2 && x%3 != 0 {
				t.Fatalf("row %d col %d: %+v", y, x, r)
			}
			if r.Width == 1 {
				x += utf8.RuneCountInString(r.Text)
			} else {
				x += max(1, r.Width)
			}
		}
		if x != g.Cols {
			t.Fatalf("row %d changed width: %d", y, x)
		}
	}
}

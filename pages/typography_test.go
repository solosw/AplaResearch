package pages

import (
	"bytes"
	"image"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/font/gofont/goregular"
)

func TestTypographyFamilies(t *testing.T) {
	d := &Desktop{Theme: material.NewTheme()}
	names := d.fontFamilies()
	t.Logf("available families: %v", names)
	if !slices.IsSorted(names) || slices.Contains(names, "") || !slices.Contains(names, "Go Mono") || len(slices.Compact(names)) != len(names) {
		t.Fatal("invalid family choices")
	}
	set := desktopFonts()
	d.Theme.Shaper = set.newShaper()
	if d.Theme.Shaper == set.newShaper() {
		t.Fatal("windows share a shaper")
	}
	d.prefs.FontFamily = "Go Mono"
	d.applyTypography(C{})
	if !strings.HasPrefix(string(d.Theme.Face), "Go Mono") {
		t.Fatalf("selected family = %q", d.Theme.Face)
	}
	if set.fallback != "" {
		glyph := func(face font.Typeface, weight font.Weight, s string) text.GlyphID {
			t.Helper()
			d.Theme.Shaper.LayoutString(text.Parameters{Font: font.Font{Typeface: face, Weight: weight}, PxPerEm: 14 << 6, MaxWidth: 200}, s)
			g, ok := d.Theme.Shaper.NextGlyph()
			if !ok {
				t.Fatalf("missing glyph for %q", s)
			}
			return g.ID
		}
		normal := glyph(d.Theme.Face, font.Normal, "中")
		if normal != glyph(set.fallback, font.Normal, "中") || normal == glyph(d.Theme.Face, font.Normal, "文") {
			t.Fatalf("Chinese fallback failed for %q", d.Theme.Face)
		}
		for _, face := range set.faces {
			if face.Font.Typeface == set.fallback && face.Font.Weight == font.Bold && normal == glyph(d.Theme.Face, font.Bold, "中") {
				t.Fatalf("missing bold variant for %q", set.fallback)
			}
		}
	}
	for _, name := range []string{"uninstalled family", ""} {
		d.prefs.FontFamily = name
		d.applyTypography(C{})
		if d.Theme.Face != "" {
			t.Fatalf("%q did not restore default", name)
		}
	}
}

func TestTypographyOptionalFamily(t *testing.T) {
	set := desktopFonts()
	if slices.Contains(set.families, "Hiragino Sans GB") && set.fallback != "Hiragino Sans GB" {
		t.Fatalf("unexpected CJK fallback %q", set.fallback)
	}
	for _, f := range set.faces {
		name := string(f.Font.Typeface)
		if set.optional[name] != nil || (set.fallback == "Hiragino Sans GB" && strings.HasPrefix(name, "Heiti ")) {
			t.Fatalf("preloaded optional family %q", name)
		}
	}
	if set.optional["Times"] == nil {
		t.Skip("Times is unavailable as an optional family")
	}
	d := &Desktop{Theme: material.NewTheme()}
	d.Theme.Shaper = set.newShaper()
	base := d.Theme.Shaper
	glyph := func() text.GlyphID {
		t.Helper()
		d.Theme.Shaper.LayoutString(text.Parameters{Font: d.textFont(font.Font{}), PxPerEm: 14 << 6, MaxWidth: 100}, "A")
		g, ok := d.Theme.Shaper.NextGlyph()
		if !ok {
			t.Fatal("missing Latin glyph")
		}
		return g.ID
	}
	original := glyph()
	d.prefs.FontFamily = "Times"
	d.syncFont()
	selected := d.Theme.Shaper
	if selected == base || glyph() == original {
		t.Fatal("selecting Times did not load the family")
	}
	d.syncFont()
	if d.Theme.Shaper != selected {
		t.Fatal("rebuilt the shaper without a font change")
	}
	d.prefs.FontFamily = ""
	d.syncFont()
	if d.Theme.Shaper == selected || glyph() != original || d.extraFont != "" {
		t.Fatal("reset did not drop the optional family")
	}
}

func TestTypographyDetachHints(t *testing.T) {
	loader, err := ot.NewLoader(bytes.NewReader(goregular.TTF))
	if err != nil {
		t.Fatal(err)
	}
	ft, err := gtfont.NewFont(loader)
	if err != nil {
		t.Fatal(err)
	}
	if !detachFontHints(ft) {
		t.Fatal("check go-text glyf layout after dependency update")
	}
	glyphs := reflect.ValueOf(ft).Elem().FieldByName("glyf")
	for i := 0; i < glyphs.Len(); i++ {
		data := glyphs.Index(i).FieldByName("Data")
		if !data.IsNil() && !data.Elem().FieldByName("Instructions").IsNil() {
			t.Fatalf("glyph %d still retains its source table", i)
		}
	}
}

func TestTypographyHeitiWindows(t *testing.T) {
	paths := desktopFonts().optional["Heiti SC"]
	if len(paths) == 0 {
		t.Skip("system Heiti unavailable")
	}
	var a, b desktopFontSet
	for _, path := range paths {
		a.readFile(path, "Heiti SC")
		b.readFile(path, "Heiti SC")
	}
	if len(a.faces) != 2 || len(b.faces) != 2 || a.faces[0].Font.Weight == a.faces[1].Font.Weight {
		t.Fatal("expected regular and bold Heiti")
	}
	for i := range a.faces {
		first, second := a.faces[i].Face.Face(), b.faces[i].Face.Face()
		if first == second || first.Font != second.Font {
			t.Fatal("windows should share only immutable font data")
		}
		for _, ch := range "Aé中體龘" {
			id, found := first.NominalGlyph(ch)
			outline, ok := first.GlyphDataOutline(id)
			if !found || !ok || len(outline.Segments) == 0 || first.HorizontalAdvance(id) <= 0 {
				t.Fatalf("missing glyph %q in %v", ch, a.faces[i].Font)
			}
		}
	}
}

func TestTypographyStyle(t *testing.T) {
	d := &Desktop{Theme: material.NewTheme()}
	d.Theme.Face = "Go"
	for _, tc := range []struct {
		style  string
		weight font.Weight
		slant  font.Style
	}{
		{"", font.Normal, font.Regular},
		{"bold", font.Bold, font.Regular},
		{"italic", font.Normal, font.Italic},
		{"bold-italic", font.Bold, font.Italic},
	} {
		d.prefs.FontStyle = tc.style
		if got := d.textFont(font.Font{}); got.Typeface != d.Theme.Face || got.Weight != tc.weight || got.Style != tc.slant {
			t.Errorf("%q produced %+v", tc.style, got)
		}
		heading := font.Font{Typeface: "Go Mono", Weight: font.Black, Style: font.Italic}
		if got := d.textFont(heading); got != heading {
			t.Errorf("%q changed heading to %+v", tc.style, got)
		}
	}
}

func TestTypographyScale(t *testing.T) {
	d := &Desktop{Theme: material.NewTheme(), colors: defaultPalette()}
	d.Theme.Shaper = desktopFonts().newShaper()
	g := C{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2.5}, Constraints: layout.Exact(image.Pt(800, 400))}
	if got := d.applyTypography(g); got.Metric != g.Metric {
		t.Fatalf("default scale changed: %v", got.Metric)
	}
	ed := newCodeEditor(d, "main.go", "package main")
	v := ed.TextView()
	v.Layout(g, d.Theme.Shaper)
	height := v.GetLineHeight()
	d.prefs.FontFamily, d.prefs.FontSize, d.prefs.FontStyle = "Go", 22, "bold"
	large := d.applyTypography(g)
	if large.Sp(14) != 55 || large.Dp(14) != 28 || d.applyTypography(g).Metric != large.Metric {
		t.Fatalf("unexpected frame scale: %v", large.Metric)
	}
	v.Layout(large, d.Theme.Shaper)
	if !strings.Contains(string(v.Font.Typeface), "Go Mono") || v.GetLineHeight() <= height {
		t.Fatalf("editor font = %+v, line height %v to %v", v.Font, height, v.GetLineHeight())
	}
	d.prefs.FontSize = 12
	if got := d.applyTypography(C{}).Sp(14); got != 12 {
		t.Fatalf("zero metric: got %d", got)
	}
}

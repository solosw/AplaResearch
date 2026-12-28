package pages

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
)

// A parsed font is immutable. Each Gio shaper needs its own face caches.
type systemFont struct{ *gtfont.Font }

func (f systemFont) Face() *gtfont.Face { return gtfont.NewFace(f.Font) }

type desktopFontSet struct {
	faces    []font.FontFace
	families []string
	fallback font.Typeface
	optional map[string][]string
}

// Read the collection directory first. Parsing all the glyphs in a TTC can
// expand the same outline table several times for different regional faces.
func (s *desktopFontSet) readFile(path, selected string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	loaders, err := ot.NewLoaders(f)
	if err != nil {
		return
	}
	var buf []byte
	for _, ld := range loaders {
		var desc gtfont.Description
		desc, buf = gtfont.Describe(ld, buf)
		family := desc.Family
		if family == "" || family[0] == '.' {
			continue
		}
		if selected != "" {
			if family != selected {
				continue
			}
		} else if s.fallback != "" && family != string(s.fallback) && family != "Menlo" && family != "Consolas" && family != "Segoe UI" {
			if !slices.Contains(s.optional[family], path) {
				s.optional[family] = append(s.optional[family], path)
			}
			continue
		}
		ft, err := gtfont.NewFont(ld)
		if err != nil {
			continue
		}
		meta := opentype.DescriptionToFont(desc)
		if filepath.Base(path) == "STHeiti Medium.ttc" {
			meta.Weight = font.Bold
		}
		s.faces = append(s.faces, font.FontFace{Font: meta, Face: systemFont{ft}})
		if s.fallback == "" {
			if _, ok := ft.NominalGlyph('中'); ok {
				s.fallback = meta.Typeface
			}
		}
	}
}

var desktopFonts = sync.OnceValue(func() desktopFontSet {
	var dir string
	var files []string
	switch runtime.GOOS {
	case "darwin":
		dir = "/System/Library/Fonts"
		// Hiragino uses compact CFF outlines. Keep both Heiti variants in
		// the picker without retaining their large TrueType tables at startup.
		files = []string{"Hiragino Sans GB.ttc", "STHeiti Light.ttc", "STHeiti Medium.ttc", "HelveticaNeue.ttc", "Times.ttc", "Menlo.ttc"}
	case "windows":
		dir = filepath.Join(os.Getenv("SystemRoot"), "Fonts")
		files = []string{
			"segoeui.ttf", "segoeuib.ttf", "segoeuii.ttf", "segoeuiz.ttf",
			"msyh.ttc", "msyhbd.ttc", "simsun.ttc", "simhei.ttf", "msjh.ttc", "msjhbd.ttc",
			"times.ttf", "timesbd.ttf", "timesi.ttf", "timesbi.ttf",
			"consola.ttf", "consolab.ttf", "consolai.ttf", "consolaz.ttf",
		}
	}
	set := desktopFontSet{optional: make(map[string][]string)}
	if runtime.GOOS == "darwin" {
		set.faces = append(set.faces, gofont.Collection()...)
	}
	for _, name := range files {
		set.readFile(filepath.Join(dir, name), "")
	}
	if runtime.GOOS != "darwin" {
		set.faces = append(set.faces, gofont.Collection()...)
	}
	for _, face := range set.faces {
		set.families = append(set.families, string(face.Font.Typeface))
	}
	for name := range set.optional {
		set.families = append(set.families, name)
	}
	slices.Sort(set.families)
	set.families = slices.Compact(set.families)
	return set
})

func (s desktopFontSet) newShaper() *text.Shaper {
	collection := text.WithCollection(s.faces)
	if s.fallback == "" {
		return text.NewShaper(collection)
	}
	return text.NewShaper(text.NoSystemFonts(), collection)
}

func (d *Desktop) fontFamilies() []string {
	return slices.Clone(desktopFonts().families)
}

func (s desktopFontSet) typeface(family string) font.Typeface {
	if family == "" || !slices.Contains(s.families, family) {
		return ""
	}
	face := font.Typeface(family)
	if s.fallback != "" && face != s.fallback {
		face += ", " + s.fallback
	}
	return face
}

func (d *Desktop) syncFont() {
	set := desktopFonts()
	family := d.prefs.FontFamily
	if set.optional[family] == nil {
		family = ""
	}
	if d.Theme.Shaper == nil || d.extraFont != family {
		// Keep the selected family local to this window. Switching away
		// releases it and preserves the indices of all editor fonts.
		set.faces = slices.Clip(set.faces)
		for _, path := range set.optional[family] {
			set.readFile(path, family)
		}
		d.Theme.Shaper = set.newShaper()
		d.extraFont = family
	}
	d.Theme.Face = set.typeface(d.prefs.FontFamily)
}

func (d *Desktop) applyTypography(g C) C {
	d.syncFont()
	// Scale the frame copy so explicit sp sizes and gvcode follow the same
	// preference, without changing dp geometry or overriding system scaling.
	if g.Metric.PxPerSp == 0 {
		g.Metric.PxPerSp = 1
	}
	g.Metric.PxPerSp *= float32(d.prefs.fontSize()) / defaultFontSize
	return g
}

func (d *Desktop) textFont(base font.Font) font.Font {
	if base.Typeface == "" {
		base.Typeface = d.Theme.Face
	}
	style := d.prefs.FontStyle
	if style == "bold" || style == "bold-italic" {
		base.Weight = max(base.Weight, font.Bold)
	}
	if style == "italic" || style == "bold-italic" {
		base.Style = font.Italic
	}
	return base
}

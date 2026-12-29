package pages

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"unsafe"
	"weak"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/text"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

// A parsed font is immutable. Each Gio shaper needs its own face caches.
type systemFont struct{ *gtfont.Font }

func (f systemFont) Face() *gtfont.Face { return gtfont.NewFace(f.Font) }

// go-text v0.3.5 keeps even zero-length instruction slices backed by the
// entire glyf table. Gio draws unhinted paths from the decoded points. Detach
// the bytecode before publishing the font, never after a face can see it.
func detachFontHints(ft *gtfont.Font) bool {
	// There is no public accessor. Only use the exact slice type we know,
	// without relying on field offsets or the layout of the rest of Font.
	field := reflect.ValueOf(ft).Elem().FieldByName("glyf")
	if !field.IsValid() || field.Type() != reflect.TypeFor[tables.Glyf]() || field.Len() == 0 {
		return false
	}
	glyphs := unsafe.Slice((*tables.Glyph)(field.UnsafePointer()), field.Len())
	for i := range glyphs {
		switch data := glyphs[i].Data.(type) {
		case tables.SimpleGlyph:
			data.Instructions = nil
			glyphs[i].Data = data
		case tables.CompositeGlyph:
			data.Instructions = nil
			glyphs[i].Data = data
		}
	}
	return true
}

// The two regional faces in each Heiti collection have different cmaps.
// Share only identical faces while another window still uses them.
var heitiFonts = struct {
	sync.Mutex
	faces map[[2]string]weak.Pointer[gtfont.Font]
}{faces: make(map[[2]string]weak.Pointer[gtfont.Font])}

func loadHeiti(ld *ot.Loader, path, family string) (*gtfont.Font, error) {
	heitiFonts.Lock()
	defer heitiFonts.Unlock()
	key := [2]string{path, family}
	if ft := heitiFonts.faces[key].Value(); ft != nil {
		return ft, nil
	}
	ft, err := gtfont.NewFont(ld)
	if err != nil {
		return nil, err
	}
	if detachFontHints(ft) {
		// Return the 51 MiB scratch table before loading the next weight.
		debug.FreeOSMemory()
	}
	heitiFonts.faces[key] = weak.Make(ft)
	return ft, nil
}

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
		var ft *gtfont.Font
		name := filepath.Base(path)
		if name == "STHeiti Light.ttc" || name == "STHeiti Medium.ttc" {
			ft, err = loadHeiti(ld, path, family)
		} else {
			ft, err = gtfont.NewFont(ld)
		}
		if err != nil {
			continue
		}
		meta := opentype.DescriptionToFont(desc)
		if name == "STHeiti Medium.ttc" {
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
		// Append to a window-local collection so editor font indices stay stable.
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

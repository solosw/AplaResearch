package pages

import (
	"image"
	"strings"
	"testing"

	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
	gvwidget "github.com/oligo/gvcode/widget"
)

func codeFindEditor(src string) *gvcode.Editor {
	theme := material.NewTheme()
	theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	ed := gvwidget.NewEditor(theme)
	ed.SetText(src)
	// gvcode resolves carets and edit ranges through its shaped glyph positions.
	ed.TextView().Layout(C{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(500, 200))}, theme.Shaper)
	return ed
}

func TestCodeFindNavigation(t *testing.T) {
	ed := codeFindEditor("中🌍a. A. aX")
	ed.SetCaret(4, 2)
	var f codeFind
	f.start(C{}, ed, "find")
	f.refresh(ed)
	if len(f.hits) != 2 || f.query.Text() != "a." {
		t.Fatalf("selection / literal search: %q %v", f.query.Text(), f.hits)
	}
	for _, tc := range []struct{ step, start, end int }{{1, 5, 7}, {1, 2, 4}, {-1, 5, 7}} {
		f.move(ed, tc.step)
		if a, b := ed.Selection(); a != tc.start || b != tc.end {
			t.Fatalf("step %d: got (%d,%d)", tc.step, a, b)
		}
	}
	f.sensitive = true
	f.refresh(ed)
	if len(f.hits) != 1 {
		t.Fatal(f.hits)
	}
	f.regex = true
	f.refresh(ed)
	if len(f.hits) != 2 {
		t.Fatal(f.hits)
	}
	ed.SetText("中🌍A. A. AX")
	f.refresh(ed)
	if len(f.hits) != 0 {
		t.Fatal("stale matches after a same-size edit")
	}
	f.query.SetText("[")
	f.refresh(ed)
	if f.problem == "" || len(f.hits) != 0 {
		t.Fatal("invalid expression accepted")
	}
	f.query.SetText("")
	f.refresh(ed)
	if f.problem != "" || len(f.hits) != 0 {
		t.Fatal("empty pattern should clear matches and error")
	}
}

func TestCodeFindCombiningRune(t *testing.T) {
	ed := codeFindEditor("e\u0301 e\u0301")
	var f codeFind
	f.query.SetText("\u0301")
	f.refresh(ed)
	f.move(ed, 0)
	f.move(ed, 1)
	f.replace(ed, false, func() {})
	if got := ed.Text(); got != "e\u0301 e" {
		t.Fatalf("replaced wrong rune: %q", got)
	}
}

func TestCodeFindReplace(t *testing.T) {
	for _, tc := range []struct {
		name, src, query, replacement, want string
		regex, all                          bool
	}{
		{"literal", "甲🌍a. a.", "a.", "$1", "甲🌍$1 a.", false, false},
		{"remove", "前甲🌍甲🌍后", "甲🌍", "", "前后", false, true},
		{"single capture", "前甲🌍 后甲🌍", "(甲)(🌍)", "$2$1", "前🌍甲 后甲🌍", true, false},
		{"captures", "首甲1\r\n甲22尾", "(?P<word>甲)([0-9]+)", "$$${word}:$2", "首$甲:1\r\n$甲:22尾", true, true},
		{"line starts", "甲\n乙", "^", ">", ">甲\n>乙", true, true},
		{"empty file", "", "^$", "首", "首", true, true},
		{"unchanged", "首甲乙", "(甲)", "$1", "首甲乙", true, true},
		{"no matches", "甲乙", "丙", "丁", "甲乙", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ed := codeFindEditor(tc.src)
			f := codeFind{regex: tc.regex}
			f.query.SetText(tc.query)
			f.replacement.SetText(tc.replacement)
			calls := 0
			f.replace(ed, tc.all, func() {
				calls++
				if got := ed.PrepareForSave(ed.Text()); got != tc.want {
					t.Errorf("callback saw %q, want %q", got, tc.want)
				}
			})
			if got := ed.PrepareForSave(ed.Text()); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.want == tc.src {
				if calls != 0 {
					t.Fatal("unchanged text marked dirty")
				}
				return
			}
			if calls != 1 {
				t.Fatalf("changed called %d times", calls)
			}
			if _, ok := ed.TextView().Undo(); !ok || ed.PrepareForSave(ed.Text()) != tc.src {
				t.Fatalf("one undo produced %q", ed.Text())
			}
		})
	}
}

func TestCodeFindProtectEdits(t *testing.T) {
	ed := codeFindEditor("一a二a三")
	f := codeFind{}
	f.query.SetText("a")
	f.replacement.SetText("新")
	ed.WithOptions(gvcode.ReadOnlyMode(true))
	fail := func() { t.Fatal("unexpected change") }
	f.replace(ed, false, fail)
	f.replace(ed, true, fail)
	if ed.Text() != "一a二a三" {
		t.Fatal(ed.Text())
	}
	ed.WithOptions(gvcode.ReadOnlyMode(false))
	ed.SetCaret(4, 3)
	f.replace(ed, false, func() {})
	if ed.Text() != "一a二新三" || ed.SelectedText() != "a" {
		t.Fatalf("current match / wrap: %q (%q)", ed.Text(), ed.SelectedText())
	}
	for _, tc := range []struct{ text, query, sub string }{
		{strings.Repeat("a", 50001), "a", "b"},
		{strings.Repeat("a", codeFindBytes+1), "a+", "b"},
		{"a", strings.Repeat("a", codeFindQuery+1), "b"},
		{"a", "a", strings.Repeat("b", codeFindReplacement+1)},
		{strings.Repeat("a", 2048), "a", strings.Repeat("$2", 1024)},
		{strings.Repeat("a", 1024), "a", strings.Repeat("b", 1024)},
		{strings.Repeat("a", 1024), "(a+)", strings.Repeat("$1", 1024)},
	} {
		// Rejected edits should never need glyph layout for these large inputs.
		ed.TextView().SetText(tc.text)
		f.regex = true
		f.query.SetText(tc.query)
		f.replacement.SetText(tc.sub)
		f.replace(ed, true, fail)
		if ed.Text() != tc.text || f.message == "" && f.problem == "" {
			t.Fatal("expected rejection without partial edits")
		}
	}
}

func TestCodeFindOffset(t *testing.T) {
	for input, want := range map[string]int{"1": 0, "2:2": 4, " 2:99 ": 5, "3": 6, "4": 7, "5": -1, "0": -1, "1:0": -1, "2:": -1, "1:2:3": -1, "x": -1, "": -1} {
		got, ok := codeFindOffset("甲🌍\n中文\n\n", input)
		if ok != (want >= 0) || ok && got != want {
			t.Errorf("%q: (%d,%v), want %d", input, got, ok, want)
		}
	}
}

func TestCodeFindKeyboardAndLayout(t *testing.T) {
	d := &Desktop{Theme: material.NewTheme(), colors: defaultPalette(), buttons: make(map[string]*widget.Clickable), invalidate: func() {}}
	d.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	ed := gvwidget.NewEditor(d.Theme)
	ed.SetText("甲a\n乙a")
	var router input.Router
	var ops op.Ops
	var f codeFind
	width, calls := 260, 0
	frame := func() int {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(width, 400)}}
		h := 0
		if f.mode != "" {
			dims := f.draw(g, d, ed, "tab1:", func() { calls++ })
			if dims.Size.X > width || dims.Size.Y > 150 {
				t.Fatalf("%s at %d: %v", f.mode, width, dims.Size)
			}
			h = dims.Size.Y
		}
		g.Constraints = layout.Exact(image.Pt(width, 200))
		ed.Layout(g, d.Theme.Shaper)
		router.Frame(&ops)
		return h
	}
	press := func(name key.Name) { router.Queue(key.Event{Name: name, State: key.Press}); frame(); frame() }
	f.start(C{Source: router.Source()}, ed, "replace")
	f.query.SetText("乙")
	narrow := frame()
	if a, b := ed.Selection(); a != 3 || b != 4 {
		t.Fatalf("first frame selection (%d,%d)", a, b)
	}
	ed.SetCaret(0, 0)
	frame()
	if !router.Source().Focused(&f.query) {
		t.Fatal("query not focused")
	}
	router.Queue(key.EditEvent{Range: key.Range{End: 1}, Text: "a"})
	frame()
	frame()
	if a, b := ed.Selection(); a != 1 || b != 2 {
		t.Fatalf("first selection (%d,%d)", a, b)
	}
	press(key.NameReturn)
	if a, b := ed.Selection(); a != 4 || b != 5 {
		t.Fatalf("next selection (%d,%d)", a, b)
	}
	width = 700
	if wide := frame(); wide >= narrow || wide == 0 {
		t.Fatalf("narrow %d, wide %d", narrow, wide)
	}
	router.Source().Execute(key.FocusCmd{Tag: &f.replacement})
	frame()
	router.Queue(key.EditEvent{Text: "新"})
	frame()
	press(key.NameEnter)
	if calls != 1 || ed.Text() != "甲a\n乙新" {
		t.Fatalf("replace: %q, changes %d", ed.Text(), calls)
	}
	press(key.NameEscape)
	if f.mode != "" || !router.Source().Focused(ed) {
		t.Fatal("Escape did not restore editor focus")
	}
	width = 260
	f.start(C{Source: router.Source()}, ed, "goto")
	frame()
	frame()
	router.Queue(key.EditEvent{Text: "2:2"})
	frame()
	press(key.NameReturn)
	if a, b := ed.Selection(); a != 4 || b != 4 || f.mode != "" || calls != 1 {
		t.Fatalf("goto (%d,%d), mode %q, changes %d", a, b, f.mode, calls)
	}
	f.start(C{Source: router.Source()}, ed, "find")
	frame()
	d.button("tab1:find:mode").Click()
	frame()
	frame()
	if f.mode != "replace" {
		t.Fatal("replace controls not opened")
	}
	d.button("tab1:find:all").Click()
	frame()
	if calls != 2 || ed.Text() != "甲新\n乙新" {
		t.Fatalf("replace all: %q, changes %d", ed.Text(), calls)
	}
	for id := range d.buttons {
		if !strings.HasPrefix(id, "tab1:") {
			t.Fatalf("unscoped action %q", id)
		}
	}
}

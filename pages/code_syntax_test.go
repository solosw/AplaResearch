package pages

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/font/gofont"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
)

func TestCodeSyntaxLanguages(t *testing.T) {
	for _, tc := range []struct{ name, language, src string }{
		{"src/main.go", "Go", "package main"},
		{"分析.PY", "Python", "def 处理(): return 42"},
		{"view.tsx", "TypeScript", "const x = 'hello'"},
		{"config.json", "JSON", `{"中文": true}`},
		{`C:\work\Dockerfile`, "Docker", "FROM alpine"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			t.Parallel()
			if got := codeLanguage(tc.name); got != tc.language {
				t.Errorf("codeLanguage(%q) = %q, want %q", tc.name, got, tc.language)
			}
			if len(tokenizeCode(tc.name, tc.src)) == 0 {
				t.Errorf("no tokens for %q", tc.name)
			}
		})
	}
}

func TestCodeSyntaxOffsets(t *testing.T) {
	const src = "// 中文🌍\r\nvar 名 = \"测试\"\r\nconst 值 = 123"
	lf := gvcode.StripLineEnding(src)
	tokens := tokenizeCode("main.go", src)
	if !slices.Equal(tokens, tokenizeCode("main.go", lf)) {
		t.Fatal("CRLF and editor offsets differ")
	}
	runes := []rune(lf)
	end := 0
	want := map[string]string{"var": "keyword", "const": "keyword", "123": "number"}
	for _, tok := range tokens {
		if tok.Start < end || tok.End <= tok.Start || tok.End > len(runes) {
			t.Fatalf("invalid token %+v after offset %d", tok, end)
		}
		end = tok.End
		word := string(runes[tok.Start:tok.End])
		if want[word] == string(tok.Scope) {
			delete(want, word)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing %v in %+v", want, tokens)
	}
}

func TestCodeSyntaxFallback(t *testing.T) {
	if got := codeLanguage("notes.unknown_ext"); got != "Plain Text" {
		t.Fatalf("unexpected fallback %q", got)
	}
	for name, src := range map[string]string{
		"readme.txt": "func main()", "x.unknown_ext": "package main", "empty.py": "",
		"big.go": "package main\n" + strings.Repeat(" ", 1<<20),
	} {
		if got := tokenizeCode(name, src); len(got) != 0 {
			t.Errorf("%s got %d tokens", name, len(got))
		}
	}
}

func TestCodeEditorThemeAndIndent(t *testing.T) {
	d := &Desktop{Theme: material.NewTheme(), colors: defaultPalette()}
	const src = "if ok:\r\n  print('好')\r\n"
	ed := newCodeEditor(d, "test.py", src)
	if ed.Text() != gvcode.StripLineEnding(src) || ed.PrepareForSave(ed.Text()) != src {
		t.Fatal("CRLF roundtrip failed")
	}
	if v := ed.TextView(); !v.SoftTab || v.TabWidth != 2 || !strings.Contains(string(v.Font.Typeface), "Go Mono") {
		t.Fatalf("unexpected options %v %d %q", v.SoftTab, v.TabWidth, v.Font.Typeface)
	}
	if fallback := desktopFonts().fallback; fallback != "" && !strings.Contains(string(ed.TextView().Font.Typeface), string(fallback)) {
		t.Fatalf("missing CJK fallback %q in editor", fallback)
	}
	d.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	g := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(700, 400))}
	ed.TextView().Layout(g, d.Theme.Shaper)
	ed.SetCaret(3, 3)
	if a, b := ed.Selection(); a != 3 || b != 3 {
		t.Fatalf("caret before theme change = %d:%d", a, b)
	}
	d.colors = basePalette("vs-dark")
	d.appearance.colors = themeColors{"editorLineNumber.foreground": rgb(0xabc123)}
	styleCodeEditor(d, ed)
	ed.SetSyntaxTokens(tokenizeCode("test.py", ed.Text())...)
	ed.Layout(g, d.Theme.Shaper)
	if c := ed.ColorPalette(); c.Foreground.NRGBA() != d.colors.Text || c.Background.NRGBA() != d.colors.Surface || c.LineNumberColor.NRGBA() != rgb(0xabc123) {
		t.Fatal("theme not applied")
	}
	if a, b := ed.Selection(); a != 3 || b != 3 || ed.PrepareForSave(ed.Text()) != src {
		t.Fatal("theme changed document state")
	}
	if v := newCodeEditor(d, "new.py", "").TextView(); !v.SoftTab || v.TabWidth != 4 {
		t.Fatal("new Python file should indent with spaces")
	}
}

func TestCodeEditorKeyboard(t *testing.T) {
	manual := key.Event{Name: key.NameSpace, Modifiers: key.ModCtrl, State: key.Press}
	tab := key.Event{Name: key.NameTab, State: key.Press}
	enter := key.Event{Name: key.NameReturn, State: key.Press}
	backspace := key.Event{Name: key.NameDeleteBackward, State: key.Press}
	for _, tc := range []struct {
		before, typed string
		keys          []event.Event
		want          string
	}{
		{"package 示例\n", "fu", []event.Event{tab}, "package 示例\nfunc"},
		{"处理数据 := 1\n处理", "", []event.Event{manual, tab}, "处理数据 := 1\n处理数据"},
		{"\tfu", "", []event.Event{manual, backspace, enter}, "\tf\n\t"},
		{"func main() ", "{", []event.Event{enter}, "func main() {\n\t\n}"},
	} {
		d := &Desktop{Theme: material.NewTheme(), colors: defaultPalette()}
		d.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
		ed := newCodeEditor(d, "demo.go", tc.before)
		var router input.Router
		var ops op.Ops
		var changed string
		frame := func() {
			ops.Reset()
			g := layout.Context{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(700, 400))}
			for {
				evt, ok := ed.Update(g)
				if !ok {
					break
				}
				if _, ok := evt.(gvcode.ChangeEvent); ok {
					changed = ed.Text()
				}
			}
			ed.Layout(g, d.Theme.Shaper)
			router.Frame(&ops)
		}
		frame()
		ed.SetCaret(ed.Len(), ed.Len())
		router.Source().Execute(key.FocusCmd{Tag: ed})
		frame()
		if ed.GutterWidth() <= 0 {
			t.Fatal("no line numbers")
		}
		for _, r := range tc.typed {
			pos := ed.Len()
			router.Queue(key.EditEvent{Range: key.Range{Start: pos, End: pos}, Text: string(r)})
			frame()
		}
		frame()
		for _, k := range tc.keys {
			router.Queue(k)
			frame()
			frame()
		}
		if changed != tc.want {
			t.Errorf("last change reported %q, want %q", changed, tc.want)
		}
		if got := ed.Text(); got != tc.want {
			t.Errorf("editing %q + %q produced %q, want %q", tc.before, tc.typed, got, tc.want)
		}
	}
}

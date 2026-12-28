package pages

import (
	"image/color"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/key"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/addons/completion"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/syntax"
	"github.com/oligo/gvcode/widget"
)

const largeDocument = 16 << 10

func newCodeEditor(d *Desktop, name, text string) *gvcode.Editor {
	ed := widget.NewEditor(d.Theme)
	v := ed.TextView()
	if len(text) < largeDocument {
		ed.SetText(text)
	} else {
		// gvcode.SetText places the caret immediately, laying out every rune
		// with fake glyphs before the viewport exists. Seed only the original
		// line ending and defer shaping the real text to the first frame.
		ed.SetText(string(gvcode.DetectLineEnding(text)))
		indent, _, size := gvcode.GuessIndentation(text)
		v.SoftTab, v.TabWidth = indent == gvcode.Spaces, size
		v.SetText(gvcode.StripLineEnding(text))
	}
	lang := codeLanguage(name)
	if !v.SoftTab && !strings.HasPrefix(text, "\t") && !strings.Contains(text, "\n\t") {
		switch lang {
		case "JSON", "YAML", "JavaScript", "TypeScript", "HTML", "CSS", "Ruby":
			v.SoftTab, v.TabWidth = true, 2
		case "Python", "Java", "C", "C++", "C#", "Rust", "Kotlin", "Swift":
			v.SoftTab, v.TabWidth = true, 4
		}
	}
	if !v.SoftTab || v.TabWidth > 8 {
		v.TabWidth = 4
	}

	cm := &codeCompletor{keywords: codeKeywords[lang]}
	cm.Editor = ed
	popup := completion.NewCompletionPopup(ed, cm)
	popup.Theme = d.Theme
	cm.AddCompletor(cm, popup)
	// gvcode provides auto-pairing and IndentOnBreak for normal keyboard input.
	face := font.Typeface("Go Mono, Menlo, Consolas, monospace")
	if fallback := desktopFonts().fallback; fallback != "" {
		face += ", " + fallback
	}
	ed.WithOptions(gvcode.WithDefaultGutters(), gvcode.WithGutterGap(12),
		gvcode.WithFont(font.Font{Typeface: face}),
		gvcode.WithTextSize(14), gvcode.WithAutoCompletion(cm))
	styleCodeEditor(d, ed)
	return ed
}

// WithColorScheme clears gvcode's styled tokens. Reapply the current snapshot after a theme change.
func styleCodeEditor(d *Desktop, ed *gvcode.Editor) {
	p := d.colors
	bg := d.color("editor.background", p.Surface)
	var scheme syntax.ColorScheme
	scheme.Background = gvcolor.MakeColor(bg)
	scheme.Foreground = gvcolor.MakeColor(d.color("editor.foreground", p.Text))
	dark := 299*int(bg.R)+587*int(bg.G)+114*int(bg.B) < 128000
	// gvcode also paints SelectColor over the glyphs of every matching word.
	// Tint with the accent by default and keep theme overrides translucent.
	selection := d.color("editor.selectionBackground", d.color("selection.background", p.Accent))
	if dark {
		selection.A = min(selection.A, 0x18)
	} else {
		selection.A = min(selection.A, 0x30)
	}
	scheme.SelectColor = gvcolor.MakeColor(selection)
	scheme.LineNumberColor = gvcolor.MakeColor(d.color("editorLineNumber.foreground", p.Muted))
	scheme.LineColor = gvcolor.MakeColor(d.color("editor.lineHighlightBackground", p.Panel))
	shade := func(light, night uint32) color.NRGBA {
		if dark {
			return rgb(night)
		}
		return rgb(light)
	}
	add := func(scope syntax.StyleScope, c color.NRGBA) {
		scheme.AddStyle(scope, 0, gvcolor.MakeColor(c), gvcolor.Color{})
	}
	add("keyword", shade(0x803692, 0xd5a1f5))
	add("function", shade(0x225fa8, 0x82c5ff))
	add("type", p.Accent)
	add("string", shade(0x267241, 0xa6d995))
	add("number", shade(0xa24c13, 0xffbd88))
	add("comment", p.Muted)
	add("deleted", p.Danger)
	ed.WithOptions(gvcode.WithColorScheme(scheme))
}

func codeLexer(name string) chroma.Lexer {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	lexer := lexers.Match(base)
	if lower := strings.ToLower(base); lexer == nil && lower != base {
		lexer = lexers.Match(lower)
	}
	if lexer != nil && lexer.Config().Name == "plaintext" {
		return nil
	}
	return lexer
}

func codeLanguage(name string) string {
	if lexer := codeLexer(name); lexer != nil {
		return lexer.Config().Name
	}
	return "Plain Text"
}

// Token positions are half-open rune ranges in the editor's LF buffer.
func tokenizeCode(name, text string) []syntax.Token {
	if len(text) == 0 || len(text) > 256<<10 {
		return nil
	}
	lexer := codeLexer(name)
	if lexer == nil {
		return nil
	}
	text = gvcode.StripLineEnding(text)
	next, err := lexer.Tokenise(nil, text)
	if err != nil {
		return nil
	}
	var tokens []syntax.Token
	pos, size := 0, utf8.RuneCountInString(text)
	for tok := next(); tok != chroma.EOF && pos < size; tok = next() {
		end := min(size, pos+utf8.RuneCountInString(tok.Value))
		if scope := codeScope(tok.Type); scope != "" && end > pos {
			tokens = append(tokens, syntax.Token{Start: pos, End: end, Scope: scope})
		}
		pos = end
	}
	return tokens
}

func codeScope(t chroma.TokenType) syntax.StyleScope {
	switch t {
	case chroma.KeywordType, chroma.NameClass, chroma.NameNamespace, chroma.NameDecorator, chroma.NameAttribute, chroma.NameProperty:
		return "type"
	case chroma.KeywordConstant, chroma.NameConstant, chroma.LiteralDate:
		return "number"
	case chroma.NameTag, chroma.OperatorWord, chroma.CommentPreproc, chroma.GenericHeading, chroma.GenericSubheading:
		return "keyword"
	case chroma.GenericInserted:
		return "string"
	case chroma.GenericDeleted:
		return "deleted"
	}
	switch t.SubCategory() {
	case chroma.NameFunction, chroma.NameBuiltin:
		return "function"
	case chroma.LiteralString:
		return "string"
	case chroma.LiteralNumber:
		return "number"
	}
	switch t.Category() {
	case chroma.Keyword:
		return "keyword"
	case chroma.Comment:
		return "comment"
	}
	return ""
}

const jsKeywords = "async await break case catch class const continue debugger default delete do else export extends false finally for from function if import in instanceof let new null of return static super switch this throw true try typeof undefined var void while yield"

var codeKeywords = map[string]string{
	"Go":         "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var true false nil append cap close copy delete len make new panic recover string int bool error",
	"Python":     "False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda match case nonlocal not or pass raise return try while with yield print range self",
	"JavaScript": jsKeywords,
	"TypeScript": jsKeywords + " abstract any as boolean declare enum implements interface keyof namespace never number private protected public readonly string type unknown",
	"Rust":       "as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self static struct super trait true type unsafe use where while",
	"Java":       "abstract boolean break byte case catch char class const continue default do double else enum extends false final finally float for if implements import instanceof int interface long native new null package private protected public return short static super switch synchronized this throw throws true try void while",
	"C":          "auto break case char const continue default do double else enum extern float for if int long return short signed sizeof static struct switch typedef union unsigned void while",
	"C++":        "auto bool break case catch char class const constexpr continue default delete do double else enum false float for if int long namespace new nullptr private protected public return sizeof static struct switch template this throw true try typedef typename using virtual void while",
	"Bash":       "case do done elif else esac export fi for function if in local return then until while",
	"SQL":        "SELECT FROM WHERE INSERT INTO UPDATE DELETE CREATE TABLE VALUES GROUP BY ORDER HAVING JOIN ON LIMIT DISTINCT AS AND OR NOT NULL",
	"JSON":       "false null true",
	"YAML":       "false null true",
}

// The default policy starts at the last keystroke and ignores the prefix for manual completion.
type codeCompletor struct {
	completion.DefaultCompletion
	keywords string
}

func (c *codeCompletor) OnText(ctx gvcode.CompletionContext) {
	// gvcode only extends the replacement range. Discard it on deletion or caret movement.
	if ctx.Input == "" {
		c.Cancel()
		return
	}
	c.DefaultCompletion.OnText(ctx)
}

func (c *codeCompletor) Trigger() gvcode.Trigger {
	tr := gvcode.Trigger{Policy: c}
	tr.KeyBinding.Name, tr.KeyBinding.Modifiers = key.NameSpace, key.ModCtrl
	return tr
}

func codeWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func (c *codeCompletor) PrefixRange(_ gvcode.Trigger, _ gvcode.CompletionTriggerKind, ctx gvcode.CompletionContext) gvcode.EditRange {
	start := ctx.Position
	for start.Column > 0 && ctx.Position.Runes-start.Runes < 64 {
		r, err := c.Editor.TextView().ReadRuneAt(start.Runes - 1)
		if err != nil || !codeWordRune(r) {
			break
		}
		start.Column--
		start.Runes--
	}
	return gvcode.EditRange{Start: start, End: ctx.Position}
}

func (c *codeCompletor) CanStart(tr gvcode.Trigger, ctx gvcode.CompletionContext) bool {
	r, n := utf8.DecodeRuneInString(ctx.Input)
	if n != len(ctx.Input) || !codeWordRune(r) {
		return false
	}
	start := c.PrefixRange(tr, gvcode.CharTrigger, ctx).Start
	return ctx.Position.Runes-start.Runes == 2
}

func (*codeCompletor) ShouldCancel(_ gvcode.Trigger, _ gvcode.CompletionTriggerKind, _ string, _ gvcode.CompletionContext, prefix string) bool {
	return utf8.RuneCountInString(prefix) > 64 || strings.IndexFunc(prefix, func(r rune) bool { return !codeWordRune(r) }) >= 0
}

func (c *codeCompletor) Suggest(ctx gvcode.CompletionContext) []gvcode.CompletionCandidate {
	if c.Editor.SelectionLen() != 0 {
		return nil
	}
	if r, err := c.Editor.TextView().ReadRuneAt(ctx.Position.Runes); err == nil && codeWordRune(r) {
		return nil
	}
	var candidates []gvcode.CompletionCandidate
	seen := make(map[string]bool)
	add := func(word, kind string) {
		if seen[word] {
			return
		}
		seen[word] = true
		candidates = append(candidates, gvcode.CompletionCandidate{Label: word, Kind: kind, TextEdit: gvcode.TextEdit{NewText: word}})
	}
	for _, word := range strings.Fields(c.keywords) {
		add(word, "keyword")
	}
	// Suggest runs on the UI thread. Bound the scan and the list retained by the popup.
	if c.Editor.Len() <= 64<<10 {
		for word := range strings.FieldsFuncSeq(c.Editor.Text(), func(r rune) bool { return !codeWordRune(r) }) {
			first, n := utf8.DecodeRuneInString(word)
			if n < len(word) && !unicode.IsDigit(first) && utf8.RuneCountInString(word) <= 64 {
				add(word, "text")
			}
			if len(candidates) >= 1024 {
				break
			}
		}
	}
	return candidates
}

func (*codeCompletor) FilterAndRank(pattern string, candidates []gvcode.CompletionCandidate) []gvcode.CompletionCandidate {
	prefix := strings.ToLower(pattern)
	var matches []gvcode.CompletionCandidate
	for _, item := range candidates {
		if item.Label != pattern && strings.HasPrefix(strings.ToLower(item.Label), prefix) {
			matches = append(matches, item)
			if len(matches) == 32 {
				break
			}
		}
	}
	return matches
}

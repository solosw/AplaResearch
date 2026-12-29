package pages

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/op"
	"gioui.org/widget"
	"github.com/oligo/gvcode"
)

const (
	codeFindBytes       = 512 << 10 // Bound the editor’s search and replacement buffers.
	codeFindQuery       = 1024
	codeFindReplacement = 4096
)

type codeFind struct {
	mode                         string
	query, replacement, position widget.Editor
	sensitive, regex, focus      bool
	message                      string

	// Reuse the read buffer without consuming the editor's Changed flag.
	buf           []byte
	text, pattern string
	re            *regexp.Regexp
	hits          []codeHit
	problem       string
	active        int
	selection     gvcode.TextRange
}

type codeHit struct {
	gvcode.TextRange       // rune offsets for gvcode
	groups           []int // byte offsets for regexp.ExpandString
}

func (f *codeFind) start(g C, ed *gvcode.Editor, mode string) {
	opening := f.mode != "find" && f.mode != "replace"
	f.mode, f.focus, f.message = mode, true, ""
	// Allow one extra rune so an oversized paste never silently becomes a valid edit.
	f.query.SingleLine, f.query.Submit, f.query.MaxLen = true, true, codeFindQuery+1
	f.replacement.SingleLine, f.replacement.Submit, f.replacement.MaxLen = true, true, codeFindReplacement+1
	f.position.SingleLine, f.position.Submit, f.position.MaxLen = true, true, 40
	if mode == "goto" {
		f.position.SetText("")
	} else {
		if n := ed.SelectionLen(); opening && n > 0 && n <= codeFindQuery {
			if s := ed.SelectedText(); !strings.ContainsAny(s, "\r\n") {
				if f.regex {
					s = regexp.QuoteMeta(s)
				}
				f.query.SetText(s)
			}
		}
		f.query.SetCaret(f.query.Len(), 0)
	}
	g.Execute(op.InvalidateCmd{})
}

func (f *codeFind) refresh(ed *gvcode.Editor) {
	pattern := f.query.Text()
	if pattern != "" {
		if !f.regex {
			pattern = regexp.QuoteMeta(pattern)
		} else {
			pattern = "(?m)" + pattern
		}
		if !f.sensitive {
			pattern = "(?i)" + pattern
		}
	}
	src := ed.TextView().Source()
	size := src.Size()
	if pattern == "" || size > codeFindBytes || f.query.Len() > codeFindQuery {
		f.text, f.pattern, f.hits, f.problem, f.re = "", "", nil, "", nil
		if size > codeFindBytes {
			f.problem = "tooLarge"
		} else if f.query.Len() > codeFindQuery {
			f.problem = "queryTooLong"
		}
		return
	}
	if cap(f.buf) < size {
		f.buf = make([]byte, size)
	}
	f.buf = f.buf[:size]
	src.ReadAt(f.buf, 0)
	if pattern == f.pattern && string(f.buf) == f.text {
		return
	}
	f.text, f.pattern, f.hits, f.problem, f.message = string(f.buf), pattern, nil, "", ""
	f.active = -1
	re, err := regexp.Compile(pattern)
	if err != nil {
		f.problem = "invalidRegex"
		return
	}
	f.re = re
	// Bound both the number of matches and the total number of capture pairs.
	limit := min(50000, (1<<18)/(re.NumSubexp()+1))
	matches := re.FindAllStringSubmatchIndex(f.text, limit+1)
	if len(matches) > limit {
		f.problem = "tooManyMatches"
		return
	}
	f.hits = make([]codeHit, len(matches))
	var b, r int
	for i, m := range matches {
		start := r + utf8.RuneCountInString(f.text[b:m[0]])
		r = start + utf8.RuneCountInString(f.text[m[0]:m[1]])
		b = m[1]
		f.hits[i] = codeHit{gvcode.TextRange{Start: start, End: r}, m}
	}
}

// locate returns the first hit at or past the selection, and whether it is selected.
func (f *codeFind) locate(ed *gvcode.Editor) (int, bool) {
	a, b := ed.Selection()
	if a > b {
		a, b = b, a
	}
	// SetCaret snaps to grapheme boundaries, even when a regex matches
	// a single combining rune within the cluster.
	if f.active >= 0 && f.active < len(f.hits) && a == f.selection.Start && b == f.selection.End {
		return f.active, true
	}
	i := sort.Search(len(f.hits), func(i int) bool { return f.hits[i].Start >= a })
	return i, i < len(f.hits) && f.hits[i].Start == a && f.hits[i].End == b
}

func (f *codeFind) move(ed *gvcode.Editor, step int) {
	n := len(f.hits)
	if n == 0 {
		return
	}
	i, selected := f.locate(ed)
	if step < 0 || selected {
		i += step
	}
	f.active = (i + n) % n
	hit := f.hits[f.active]
	ed.SetCaret(hit.Start, hit.End)
	f.selection.Start, f.selection.End = ed.Selection()
}

// Each part expands at most one capture. An unbounded ExpandString call can
// otherwise duplicate the entire document once per $0 before we check its size.
var codeFindParts = regexp.MustCompile(`[$][$]|[$][^$]*|[^$]+`)

func (f *codeFind) replace(ed *gvcode.Editor, all bool, changed func()) {
	if ed.ReadOnly() {
		return
	}
	f.refresh(ed)
	if len(f.hits) == 0 {
		return
	}
	if f.replacement.Len() > codeFindReplacement {
		f.message = "replacementTooLong"
		return
	}
	hits := f.hits
	if !all {
		i, _ := f.locate(ed)
		i %= len(hits)
		hits = hits[i : i+1]
	}
	first, last := hits[0], hits[len(hits)-1]
	before, after := f.text[:first.groups[0]], f.text[last.groups[1]:]
	limit := codeFindBytes - len(before) - len(after)
	template := f.replacement.Text()
	var parts []string
	if f.regex {
		parts = codeFindParts.FindAllString(template, codeFindReplacement)
		// Empty or missing captures can cost work without growing the output.
		if len(parts)*len(hits) > 1<<20 {
			f.message = "tooManyGroups"
			return
		}
	}
	var out []byte
	pos := len(before)
	for _, h := range hits {
		out = append(out, f.text[pos:h.groups[0]]...)
		if !f.regex {
			out = append(out, template...)
		} else {
			for _, part := range parts {
				out = f.re.ExpandString(out, part, f.text, h.groups)
				if len(out) > limit {
					break
				}
			}
		}
		if len(out) > limit {
			f.message = "resultTooLarge"
			return
		}
		pos = h.groups[1]
	}
	result := string(out)
	if ed.DetectedLineEnding() == gvcode.CRLF && len(out)+strings.Count(before, "\n")+strings.Count(result, "\n")+strings.Count(after, "\n") > limit {
		f.message = "resultTooLarge"
		return
	}
	f.message = ""
	if result == f.text[len(before):pos] {
		if !all {
			f.move(ed, 0)
			f.move(ed, 1)
		}
		return
	}
	// A single range preserves undo and line endings, including for empty edits.
	ed.ReplaceAll([]gvcode.TextRange{{Start: first.Start, End: last.End}}, result)
	changed()
	f.refresh(ed)
	if !all {
		next := first.Start + utf8.RuneCountInString(result)
		if first.Start == first.End && next < ed.Len() {
			next++
		}
		ed.SetCaret(next, next)
		f.move(ed, 0)
	}
}

func codeFindOffset(text, input string) (int, bool) {
	line, column, hasCol := strings.Cut(strings.TrimSpace(input), ":")
	n, err := strconv.Atoi(line)
	if err != nil || n < 1 {
		return 0, false
	}
	col := 1
	if hasCol {
		col, err = strconv.Atoi(column)
		if err != nil || col < 1 {
			return 0, false
		}
	}
	var off int
	for n > 1 {
		head, tail, ok := strings.Cut(text, "\n")
		if !ok {
			return 0, false
		}
		off += utf8.RuneCountInString(head) + 1
		text = tail
		n--
	}
	head, _, _ := strings.Cut(text, "\n")
	return off + min(col-1, utf8.RuneCountInString(head)), true
}

func (f *codeFind) draw(g C, d *Desktop, ed *gvcode.Editor, prefix string, changed func()) D {
	// gvcode's pre-layout positions are placeholders. The bar can be drawn
	// before the editor on the first frame of a newly opened document.
	if v := ed.TextView(); v.Params().PxPerEm == 0 {
		v.Layout(g, d.Theme.Shaper)
	}
	prefix += "find:"
	closeBar := func() {
		f.mode = ""
		f.buf, f.hits, f.text, f.pattern, f.re = nil, nil, "", "", nil
		g.Execute(key.FocusCmd{Tag: ed})
		g.Execute(op.InvalidateCmd{})
	}
	if ev, ok := g.Event(
		key.Filter{Name: key.NameEscape, Focus: ed},
		key.Filter{Name: key.NameEscape, Focus: &f.query},
		key.Filter{Name: key.NameEscape, Focus: &f.replacement},
		key.Filter{Name: key.NameEscape, Focus: &f.position},
	); ok && ev.(key.Event).State == key.Press {
		closeBar()
		return D{}
	}
	input := func(e *widget.Editor) bool {
		submit := false
		for ev, ok := e.Update(g); ok; ev, ok = e.Update(g) {
			switch ev.(type) {
			case widget.ChangeEvent:
				f.message = ""
			case widget.SubmitEvent:
				submit = true
			}
		}
		return submit
	}
	closeButton := fixed(d.action(prefix+"close", "×", false, true, closeBar))
	var content W
	focus := &f.query
	if f.mode == "goto" {
		focus = &f.position
		jump := func() {
			if ed.TextView().Source().Size() > codeFindBytes {
				f.message = "tooLarge"
				return
			}
			offset, ok := codeFindOffset(ed.Text(), f.position.Text())
			if !ok {
				f.message = "invalidPosition"
				return
			}
			ed.SetCaret(offset, offset)
			closeBar()
		}
		if input(focus) {
			jump()
			if f.mode == "" {
				return D{}
			}
		}
		content = row(4, grow(d.field(focus, d.tr("行:列", "Line:col"))), fixed(d.action(prefix+"go", d.tr("跳转", "Go"), true, true, jump)), closeButton)
	} else {
		submit := input(&f.query)
		replacing := f.mode == "replace"
		f.replacement.ReadOnly = ed.ReadOnly()
		replace := replacing && input(&f.replacement)
		old := f.pattern
		f.refresh(ed)
		if f.focus || old != f.pattern {
			f.move(ed, 0)
		} else if submit {
			f.move(ed, 1)
		}
		if replace {
			f.replace(ed, false, changed)
		}
		enabled := len(f.hits) > 0
		current := 0
		if i, ok := f.locate(ed); ok {
			current = i + 1
		}
		count := strconv.Itoa(current) + "/" + strconv.Itoa(len(f.hits))
		toggle := func(flag *bool) func() {
			return func() {
				*flag = !*flag
				f.refresh(ed)
				f.move(ed, 0)
			}
		}
		label := d.tr("替换", "Replace")
		if replacing {
			label = d.tr("收起", "Hide")
		}
		if ed.ReadOnly() {
			label = d.tr("只读", "Read only")
		}
		controls := row(4,
			fixed(d.action(prefix+"case", "Aa", f.sensitive, true, toggle(&f.sensitive))),
			fixed(d.action(prefix+"regex", ".*", f.regex, true, toggle(&f.regex))),
			grow(d.singleLine(count, d.colors.Muted)),
			fixed(d.action(prefix+"mode", label, false, !ed.ReadOnly(), func() {
				if replacing {
					f.mode = "find"
				} else {
					f.mode = "replace"
				}
			})),
		)
		search := row(4, grow(d.field(&f.query, d.tr("查找", "Find"))),
			fixed(d.action(prefix+"prev", "↑", false, enabled, func() { f.move(ed, -1) })),
			fixed(d.action(prefix+"next", "↓", false, enabled, func() { f.move(ed, 1) })), closeButton)
		content = col(4, fixed(search), fixed(controls))
		if g.Constraints.Max.X >= g.Dp(500) {
			content = row(6, grow(search), grow(controls))
		}
		if replacing && !ed.ReadOnly() {
			replaceRow := row(4, grow(d.field(&f.replacement, d.tr("替换为", "Replace with"))),
				fixed(d.action(prefix+"replace", d.tr("替换", "Replace"), false, enabled, func() { f.replace(ed, false, changed) })),
				fixed(d.action(prefix+"all", d.tr("全部", "All"), false, enabled, func() { f.replace(ed, true, changed) })))
			content = col(4, fixed(content), fixed(replaceRow))
		}
	}
	message := f.message
	if f.mode != "goto" && f.problem != "" {
		message = f.problem
	}
	switch message {
	case "tooLarge":
		message = d.tr("文本超过 512 KiB", "Text exceeds 512 KiB")
	case "queryTooLong":
		message = d.tr("查找内容过长", "Search text too long")
	case "invalidRegex":
		message = d.tr("正则表达式无效", "Invalid regular expression")
	case "tooManyMatches":
		message = d.tr("匹配过多，请缩小范围", "Too many matches. Narrow your search.")
	case "replacementTooLong":
		message = d.tr("替换内容过长", "Replacement too long")
	case "tooManyGroups":
		message = d.tr("替换分组过多，请缩小范围", "Too many groups. Narrow your search.")
	case "resultTooLarge":
		message = d.tr("替换结果超过 512 KiB", "Result exceeds 512 KiB")
	case "invalidPosition":
		message = d.tr("请输入有效行号或行:列", "Enter a valid line or line:column")
	}
	if message != "" {
		content = col(3, fixed(content), fixed(d.singleLine(message, d.colors.Danger)))
	}
	dims := box(d.colors.Panel, 6, inset(4, 4, content))(g)
	if f.focus {
		g.Execute(key.FocusCmd{Tag: focus})
		f.focus = false
	}
	return dims
}

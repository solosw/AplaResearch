package pages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"image"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/textstyle/syntax"
)

// A page belongs to the session that registered it, including while a different
// workspace is visible. Only the layout goroutine mutates documents or Gio state.
type codePage struct {
	d                      *Desktop
	page                   *pluginPage
	root, prefix, message  string
	filePrefKey            string
	tree                   fileTree
	tabs                   widget.List
	tabWidth               int
	editMenu               contextMenu
	docs                   []*codeDocument
	active, discard        *codeDocument
	busy, mutating, hidden bool
	completed              chan func()
	markdown               *markdownPreview
	dropped                []string
}

type codeDocument struct {
	name, language, saved, revision string
	previewAnchor                   string
	ed                              *gvcode.Editor
	dirty, focus, wrap, preview     bool
	edited                          bool
	restore                         *editorPosition
	saveAt                          time.Time
	saving                          chan func()
	saveError                       string
	closeAfterSave                  bool
	defaultWrap                     bool
	line, column                    int
	find                            codeFind
	horizontal                      widget.Scrollbar
	showHorizontal                  bool
	scrollRemainder                 float32
	theme                           themeChoice
	overrides                       string
	highlight                       chan []syntax.Token
	pending                         bool
}

func newCodePage(d *Desktop, page *pluginPage, id string) *codePage {
	p := &codePage{d: d, page: page, root: page.session.path, prefix: "code:" + id + ":", completed: make(chan func(), 1)}
	if e := findUI(page.session.ui, id); e.pinnedEditor() {
		p.filePrefKey = e.prefKey()
	}
	p.tabs.Axis, p.tabs.ScrollAnyAxis = layout.Horizontal, true
	return p
}

// Hidden tabs and workspaces also need their pending writes completed.
func (d *Desktop) codePages(yield func(*codePage) bool) {
	for _, w := range d.sessions {
		for _, e := range w.ui {
			if e.page != nil && e.page.editor != nil && !yield(e.page.editor) {
				return
			}
		}
	}
}

func (p *codePage) onDrag(e DragEvent) bool {
	if p.discard != nil || p.page.closing {
		return false
	}
	if e.Phase == "drop" {
		before := len(p.dropped)
		for _, item := range e.Items {
			if item.Kind == "file" {
				p.dropped = append(p.dropped, item.Path)
			}
		}
		if len(p.dropped) == before {
			p.d.notify(p.d.tr("请拖入文件以打开编辑器", "Drop files to open them in the editor"), false)
		}
	}
	return true
}

func (d *Desktop) pollCodePages(g C) {
	for p := range d.codePages {
		select {
		case complete := <-p.completed:
			complete()
		default:
		}
		p.pollMarkdown(g)
		for !p.busy && len(p.dropped) > 0 {
			p.openFile(p.dropped[0], 0, 0)
			p.dropped = p.dropped[1:]
		}
		// A save can close its own tab.
		for _, doc := range slices.Backward(p.docs) {
			select {
			case complete := <-doc.saving:
				complete()
			default:
			}
			if doc.saving != nil || doc.saveAt.IsZero() || d.sessionChanging(p.page.session) {
				continue
			}
			if g.Now.Before(doc.saveAt) {
				g.Execute(op.InvalidateCmd{At: doc.saveAt})
			} else {
				p.saveDocument(doc)
			}
		}
	}
}

func (p *codePage) request(method string, params, result any, done func()) bool {
	if p.busy {
		return false
	}
	p.busy, p.message = true, ""
	p.mutating = method == "delete" || method == "rename" || method == "paste"
	return p.call(method, params, result, p.completed, func(problem string) {
		p.busy, p.mutating, p.message = false, false, problem
		if problem == "" {
			done()
		}
	})
}

// Tree operations and each document have independent completion queues. A slow
// remote save should not block opening another file or editing another tab.
func (p *codePage) call(method string, params, result any, completed chan func(), done func(string)) bool {
	w := p.page.session
	if p.root == "" || p.d.sessionChanging(w) || w.ctx.Err() != nil {
		done(p.d.tr("工作区暂不可用", "Workspace unavailable"))
		return false
	}
	ctx := w.bind(w.ctx)
	owner := p.page.owner
	changed := p.d.tr("编辑器提供者已更改，请重新打开页面", "Editor provider changed. Reopen this page.")
	if !w.currentUISource(ctx, owner) {
		done(changed)
		return false
	}
	version := (*w.uiSources.Load())[owner].Version
	w.calls.Add(1)
	go func() {
		defer w.calls.Add(-1)
		err := w.client.CallVersion(ctx, owner, version, owner+"."+method, params, result)
		completed <- func() {
			switch {
			case err != nil:
				done(err.Error())
			case !w.currentUISource(ctx, owner):
				done(changed)
			default:
				done("")
			}
		}
		p.d.invalidate()
	}()
	return true
}

func (p *codePage) activePath() string {
	if p.active != nil {
		return p.active.name
	}
	return ""
}

type editorPosition struct {
	start, end int
	scroll     image.Point
}

// gvcode holds positions and glyphs for the entire file. Only discard the
// view of a never-edited document: even saved edits can have undo history.
func (p *codePage) suspendEditor() {
	doc := p.active
	if doc == nil || doc.edited || doc.restore != nil || doc.dirty || doc.saving != nil || len(doc.saved) < largeDocument || doc.ed.Text() != doc.saved {
		return
	}
	start, end := doc.ed.Selection()
	doc.restore = &editorPosition{start, end, doc.ed.TextView().ScrollOff()}
	doc.ed = newCodeEditor(p.d, doc.name, doc.ed.PrepareForSave(doc.saved))
	doc.ed.WithOptions(gvcode.WrapLine(doc.wrap))
	doc.pending = true
}

func (p *codePage) selectDoc(doc *codeDocument, line, column int) {
	p.editMenu.close()
	if p.active != doc {
		p.suspendEditor()
	}
	if p.active != doc || line > 0 {
		p.closePreview()
	}
	if line > 0 {
		doc.preview = false
	}
	p.active, p.discard = doc, nil
	doc.focus, doc.line, doc.column = true, line, column
	p.tabs.ScrollTo(slices.Index(p.docs, doc))
	p.d.invalidate()
}

func (p *codePage) openFile(name string, line, column int) {
	p.openFileAt(name, line, column, false, nil)
}

func (p *codePage) openTreeFile(name string) {
	p.openFileAt(name, 0, 0, true, nil)
}

func (p *codePage) openFileAt(name string, line, column int, external bool, prepare func(*codeDocument) bool) {
	if !treePath(name) || p.busy {
		return
	}
	for _, doc := range p.docs {
		if doc.name == name {
			if prepare == nil || prepare(doc) {
				p.selectDoc(doc, line, column)
			}
			return
		}
	}
	var file struct {
		Text, Revision string
		External       bool
	}
	params := map[string]any{"path": name}
	if external {
		params["externalFallback"] = true
	}
	p.request("read", params, &file, func() {
		if external && file.External {
			p.openExternal(name)
			return
		}
		if file.Revision == "" || len(file.Text) > 512<<10 || strings.ContainsRune(file.Text, 0) {
			p.message = p.d.tr("插件返回的文件内容或版本无效", "Invalid file contents or version from plugin")
			return
		}
		ed := newCodeEditor(p.d, name, file.Text)
		doc := &codeDocument{
			name: name, language: codeLanguage(name), ed: ed, saved: ed.Text(), revision: file.Revision,
			pending: true, wrap: ed.TextView().WrapLine, theme: p.d.appearance.active, overrides: p.d.appearance.activeOverrides,
		}
		if prepare != nil && !prepare(doc) {
			return
		}
		p.applyFilePreferences(doc)
		p.docs = append(p.docs, doc)
		p.selectDoc(doc, line, column)
	})
}

func (doc *codeDocument) changed() {
	doc.edited = true
	doc.dirty = doc.saving != nil || doc.ed.Text() != doc.saved
	doc.pending, doc.closeAfterSave = true, false
	doc.saveAt = time.Time{}
	if doc.dirty {
		doc.saveAt = time.Now().Add(600 * time.Millisecond)
	} else {
		doc.saveError = ""
	}
}

func (p *codePage) save() {
	if doc := p.active; doc != nil {
		p.message = ""
		if p.discard == doc {
			doc.closeAfterSave = true
		}
		p.saveDocument(doc)
	}
}

// Never mark edits (including an undo to the previous saved text) made during
// an outstanding write as saved. The next write must use the new revision.
func (p *codePage) saveDocument(doc *codeDocument) {
	if doc.saving != nil {
		if !doc.saveAt.IsZero() {
			doc.saveAt = time.Now()
		}
		return
	}
	doc.saveAt = time.Time{}
	text := doc.ed.Text()
	if text == doc.saved {
		doc.dirty, doc.saveError = false, ""
		return
	}
	var result struct{ Revision string }
	finish := func(problem string) {
		doc.saving = nil
		if problem == "" && result.Revision == "" {
			problem = p.d.tr("保存未返回版本，请核对磁盘内容", "Save returned no version. Check the file on disk.")
		}
		if problem == "" {
			doc.saved, doc.revision = text, result.Revision
			p.tree.changedAt = time.Now()
		}
		doc.dirty = doc.ed.Text() != doc.saved
		if !doc.dirty {
			doc.saveAt, doc.saveError = time.Time{}, ""
			if doc.closeAfterSave {
				p.removeDoc(doc)
			}
		} else if problem != "" {
			doc.saveError = problem
			if doc.closeAfterSave {
				doc.closeAfterSave, p.discard = false, doc
			}
		}
	}
	data := doc.ed.PrepareForSave(text)
	if len(data) > 512<<10 {
		finish(p.d.tr("文件超过 512 KiB，无法保存", "File exceeds 512 KiB. Cannot save."))
		return
	}
	doc.saving = make(chan func(), 1)
	p.call("write", map[string]string{"path": doc.name, "text": data, "revision": doc.revision}, &result, doc.saving, finish)
}

// The window no longer receives frames after DestroyEvent. Flush pending edits
// before cancelling the sessions, with a shared deadline for offline hosts.
func (d *Desktop) flushCodePages() {
	deadline := time.After(3 * time.Second)
	for p := range d.codePages {
		for _, doc := range p.docs {
			if doc.saving == nil && !doc.saveAt.IsZero() {
				p.saveDocument(doc)
			}
		}
	}
	for p := range d.codePages {
		for _, doc := range slices.Backward(p.docs) {
			for doc.saving != nil {
				select {
				case complete := <-doc.saving:
					complete()
					if !doc.saveAt.IsZero() {
						p.saveDocument(doc)
					}
				case <-deadline:
					return
				}
			}
		}
	}
}

func (p *codePage) preventClose() bool {
	for _, doc := range p.docs {
		if doc.saving != nil || !doc.saveAt.IsZero() {
			p.saveDocument(doc)
			return true
		}
		if doc.ed.Text() != doc.saved {
			doc.dirty = true
			p.selectDoc(doc, 0, 0)
			p.discard = doc
			return true
		}
	}
	return p.busy
}

func (w *workspaceSession) hasPendingFiles(owner string) bool {
	for _, e := range w.ui {
		if e.page != nil && e.page.editor != nil && (owner == "" || owner == e.owner) && e.page.editor.preventClose() {
			return true
		}
	}
	return false
}

func (p *codePage) removeDoc(doc *codeDocument) {
	i := slices.Index(p.docs, doc)
	p.docs = slices.Delete(p.docs, i, i+1)
	if p.discard == doc {
		p.discard = nil
	}
	if p.active == doc {
		p.editMenu.close()
		p.closePreview()
		p.active = nil
		if len(p.docs) > 0 {
			p.selectDoc(p.docs[min(i, len(p.docs)-1)], 0, 0)
		}
	} else if p.active != nil {
		p.tabs.ScrollTo(slices.Index(p.docs, p.active))
	}
}

func underFile(name, dir string) bool { return name == dir || strings.HasPrefix(name, dir+"/") }
func (p *codePage) canChange(name string) bool {
	for _, doc := range p.docs {
		if underFile(doc.name, name) && (doc.saving != nil || doc.ed.Text() != doc.saved) {
			p.message = p.d.tr("请先保存或关闭 ", "Save or close ") + doc.name
			return false
		}
	}
	return true
}
func (p *codePage) deleted(name string) {
	for i := len(p.docs) - 1; i >= 0; i-- {
		doc := p.docs[i]
		if underFile(doc.name, name) {
			p.removeDoc(doc)
		}
	}
}
func (p *codePage) renamed(from, to string) {
	for _, doc := range p.docs {
		if underFile(doc.name, from) {
			doc.name = to + strings.TrimPrefix(doc.name, from)
			if doc.preview {
				if p.active == doc {
					p.closePreview()
				}
				doc.preview = markdownFile(doc.name)
			}
			if lang := codeLanguage(doc.name); lang != doc.language {
				doc.language = lang
				doc.ed = newCodeEditor(p.d, doc.name, doc.ed.PrepareForSave(doc.saved))
				doc.ed.WithOptions(gvcode.WrapLine(doc.wrap))
				doc.pending = true
			}
		}
	}
}

func (doc *codeDocument) highlightCode(d *Desktop) {
	if doc.theme != d.appearance.active || doc.overrides != d.appearance.activeOverrides {
		styleCodeEditor(d, doc.ed)
		doc.theme, doc.overrides = d.appearance.active, d.appearance.activeOverrides
		doc.pending = true
	}
	if doc.highlight != nil {
		select {
		case tokens := <-doc.highlight:
			doc.highlight = nil
			if !doc.pending {
				doc.ed.SetSyntaxTokens(tokens...)
			}
		default:
			return
		}
	}
	if !doc.pending {
		return
	}
	doc.pending = false
	name, text := doc.name, doc.ed.Text()
	ch := make(chan []syntax.Token, 1)
	doc.highlight = ch
	go func() { ch <- tokenizeCode(name, text); d.invalidate() }()
}

func (p *codePage) format() {
	doc := p.active
	if doc == nil || p.mutating {
		return
	}
	text := doc.ed.Text()
	var result []byte
	var err error
	switch doc.language {
	case "Go":
		result, err = format.Source([]byte(text))
	case "JSON":
		var out bytes.Buffer
		err = json.Indent(&out, []byte(text), "", "  ")
		result = out.Bytes()
	default:
		return
	}
	if err != nil {
		p.message = err.Error()
		return
	}
	if len(result) > 512<<10 {
		p.message = p.d.tr("格式化结果超过 512 KiB", "Formatted text exceeds 512 KiB")
		return
	}
	if string(result) != text {
		doc.ed.ReplaceAll([]gvcode.TextRange{{Start: 0, End: doc.ed.Len()}}, string(result))
		doc.changed()
	}
	p.message = ""
}

func (doc *codeDocument) toggleWrap() {
	doc.wrap = !doc.wrap
	doc.ed.WithOptions(gvcode.WrapLine(doc.wrap))
}

// Operate on complete logical lines, independent of wrapping and UTF-8 byte lengths.
func (doc *codeDocument) editLines(k key.Event) {
	ed := doc.ed
	text := []rune(ed.Text())
	a, b := ed.Selection()
	start, end := min(a, b), max(a, b)
	if start < end && text[end-1] == '\n' {
		end--
	}
	for start > 0 && text[start-1] != '\n' {
		start--
	}
	for end < len(text) && text[end] != '\n' {
		end++
	}
	block := string(text[start:end])
	next, selected := block, start
	switch {
	case k.Name == "/":
		prefix := "//"
		switch doc.language {
		case "Python", "YAML", "Bash", "Shell", "Ruby", "TOML", "Docker", "Makefile", "PowerShell":
			prefix = "#"
		case "SQL", "Lua", "Haskell":
			prefix = "--"
		case "Go", "Java", "JavaScript", "TypeScript", "C", "C++", "C#", "Rust", "Kotlin", "Swift", "PHP", "Dart":
		default:
			return
		}
		lines := strings.Split(block, "\n")
		uncomment := true
		for _, s := range lines {
			if s = strings.TrimSpace(s); s != "" && !strings.HasPrefix(s, prefix) {
				uncomment = false
				break
			}
		}
		for i, s := range lines {
			body := strings.TrimLeft(s, " \t")
			if body == "" {
				continue
			}
			indent := s[:len(s)-len(body)]
			if uncomment {
				lines[i] = indent + strings.TrimPrefix(strings.TrimPrefix(body, prefix), " ")
			} else {
				lines[i] = indent + prefix + " " + body
			}
		}
		block = strings.Join(lines, "\n")
		next = block
	case k.Modifiers.Contain(key.ModShift):
		next = block + "\n" + block
		if k.Name == key.NameDownArrow {
			selected = end + 1
		}
	case k.Name == key.NameUpArrow:
		if start == 0 {
			return
		}
		prev := start - 1
		for prev > 0 && text[prev-1] != '\n' {
			prev--
		}
		next = block + "\n" + string(text[prev:start-1])
		start, selected = prev, prev
	default:
		if end == len(text) {
			return
		}
		tail := end + 1
		for tail < len(text) && text[tail] != '\n' {
			tail++
		}
		next = string(text[end+1:tail]) + "\n" + block
		selected += tail - end
		end = tail
	}
	if len(next) > 512<<10 || next == string(text[start:end]) {
		return
	}
	ed.ReplaceAll([]gvcode.TextRange{{Start: start, End: end}}, next)
	ed.SetCaret(selected+utf8.RuneCountInString(block), selected)
	ed.TextView().ScrollToCaret()
	doc.changed()
}

func (p *codePage) keys(g C, doc *codeDocument) {
	ed := doc.ed
	for {
		ev, ok := g.Event(
			key.Filter{Focus: ed, Name: "S", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "F", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Focus: ed, Name: "H", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "G", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: "F", Required: key.ModAlt | key.ModShift},
			key.Filter{Focus: ed, Name: "Z", Required: key.ModAlt},
			key.Filter{Focus: ed, Name: "/", Required: key.ModShortcut},
			key.Filter{Focus: ed, Name: key.NameUpArrow, Required: key.ModAlt, Optional: key.ModShift},
			key.Filter{Focus: ed, Name: key.NameDownArrow, Required: key.ModAlt, Optional: key.ModShift},
		)
		if !ok {
			return
		}
		k, ok := ev.(key.Event)
		if !ok || k.State != key.Press {
			continue
		}
		switch k.Name {
		case "S":
			p.save()
		case "F":
			if k.Modifiers.Contain(key.ModAlt) {
				p.format()
			} else if k.Modifiers.Contain(key.ModShift) {
				p.hidden = false
				p.tree.startSearch(g)
			} else {
				doc.find.start(g, ed, "find")
			}
		case "Z":
			doc.toggleWrap()
		case "/", key.NameUpArrow, key.NameDownArrow:
			if !ed.ReadOnly() {
				doc.editLines(k)
			}
		case "G":
			doc.find.start(g, ed, "goto")
		case "H":
			doc.find.start(g, ed, "replace")
		}
	}
}

func (doc *codeDocument) updateEditor(g C) {
	for {
		ev, ok := doc.ed.Update(g)
		if !ok {
			break
		}
		if _, ok := ev.(gvcode.ChangeEvent); ok {
			doc.changed()
			g.Execute(op.InvalidateCmd{})
		}
	}
}

func (p *codePage) editor(g C) D {
	d, doc := p.d, p.active
	if doc == nil {
		// The close button can remove the last document during this frame.
		return D{Size: g.Constraints.Max}
	}
	ed := doc.ed
	if g.Constraints.Max.X < g.Dp(65) || g.Constraints.Max.Y < g.Dp(24) {
		return D{Size: g.Constraints.Max}
	}
	if doc.preview {
		doc.focus = false
		return p.drawMarkdown(g, doc)
	}
	if ed.ReadOnly() != p.mutating {
		ed.WithOptions(gvcode.ReadOnlyMode(p.mutating))
	}
	position := doc.restore
	if position != nil || doc.focus && len(doc.saved) >= largeDocument {
		v := ed.TextView()
		v.Layout(g, d.Theme.Shaper)
		if position != nil {
			v.SetCaret(position.start, position.end)
			doc.restore = nil
		}
	}
	if doc.focus {
		g.Execute(key.FocusCmd{Tag: ed})
		doc.focus = false
		if doc.line > 0 {
			ed.TextView().Layout(g, d.Theme.Shaper)
			if pos, ok := codeFindOffset(ed.Text(), fmt.Sprintf("%d:%d", doc.line, max(doc.column, 1))); ok {
				ed.SetCaret(pos, pos)
				ed.TextView().ScrollToCaret()
			}
		}
	}
	p.keys(g, doc)
	doc.updateEditor(g)
	doc.highlightCode(d)
	// gvcode 0.8.2 resets the caret's half-width to 1dp on every Update.
	// Input has already been consumed above. Suppress just its drawing pass
	// and draw a steady 1dp insertion line on the leading edge of the glyph.
	caret := g.Enabled() && g.Focused(ed) && ed.Mode() == gvcode.ModeNormal
	if caret {
		ed.WithOptions(gvcode.ReadOnlyMode(true))
	}
	bar := material.Scrollbar(d.Theme, &doc.horizontal)
	bar.Track.MajorPadding = 0
	bar.Indicator.MajorMinLen = 0 // Account for the minimum thumb length in both drawing and dragging.
	bar.Indicator.Color = d.color("scrollbarSlider.background", d.colors.Muted)
	bar.Indicator.HoverColor = d.color("scrollbarSlider.hoverBackground", d.colors.Text)
	height := g.Dp(bar.Width())
	reserved := doc.showHorizontal
	if reserved {
		g.Constraints.Max.Y -= height
		g.Constraints.Min.Y = min(g.Constraints.Min.Y, g.Constraints.Max.Y)
	}
	dims := ed.Layout(g, d.Theme.Shaper)
	// SetText scrolls to the caret on its first frame. Restore a viewport
	// scrolled away from the selection only after that initial adjustment.
	if position != nil && doc.line == 0 {
		v := ed.TextView()
		delta := position.scroll.Sub(v.ScrollOff())
		v.ScrollRel(delta.X, delta.Y)
		g.Execute(op.InvalidateCmd{})
	}
	if caret {
		ed.WithOptions(gvcode.ReadOnlyMode(false))
		if ed.SelectionLen() == 0 {
			pos, asc, desc := ed.TextView().CaretInfo()
			gutter, width := ed.GutterWidth(), max(1, g.Dp(1))
			if pos.X >= 0 && pos.X <= dims.Size.X-gutter {
				x := gutter + max(0, pos.X-width)
				r := image.Rect(x, pos.Y-asc, x+width, pos.Y+desc).Intersect(image.Rectangle{Max: dims.Size})
				if !r.Empty() {
					paint.FillShape(g.Ops, d.color("editorCursor.foreground", d.color("editor.foreground", d.colors.Text)), clip.Rect(r).Op())
				}
			}
		}
	}
	doc.horizontalScroll(g, bar, dims.Size)
	p.editorActions(g, doc)
	if reserved {
		dims.Size.Y += height
	}
	if p.discard == doc && (!doc.dirty || !doc.saveAt.IsZero()) {
		p.discard = nil
	}
	if doc.saving == nil && !doc.saveAt.IsZero() {
		g.Execute(op.InvalidateCmd{At: doc.saveAt})
	}
	return dims
}

// Use the measured text viewport, excluding the gutter. Reserve room on the
// next frame so the editor only has to lay out the text once.
func (doc *codeDocument) horizontalScroll(g C, bar material.ScrollbarStyle, size image.Point) {
	v := doc.ed.TextView()
	width, limit := v.Viewport().Dx(), v.ScrollBounds().Max.X
	show := !v.WrapLine && limit > 0 && width > g.Dp(8)
	if doc.showHorizontal != show {
		doc.showHorizontal = show
		doc.scrollRemainder = 0
		g.Execute(op.InvalidateCmd{})
		return
	}
	if !show {
		return
	}
	// gvcode 0.8.2 only handles horizontal wheel events with Shift. Consume
	// just the X component so trackpads work and Y still reaches the editor.
	area := clip.Rect{Max: size}.Push(g.Ops)
	pass := pointer.PassOp{}.Push(g.Ops)
	event.Op(g.Ops, &doc.horizontal)
	pass.Pop()
	area.Pop()
	for {
		x := v.ScrollOff().X
		raw, ok := g.Event(pointer.Filter{Target: &doc.horizontal, Kinds: pointer.Scroll, ScrollX: pointer.ScrollRange{Min: -x, Max: limit - x}})
		if !ok {
			break
		}
		doc.scrollRemainder += raw.(pointer.Event).Scroll.X
		dx := int(doc.scrollRemainder)
		doc.scrollRemainder -= float32(dx)
		v.ScrollRel(dx, 0)
		g.Execute(op.InvalidateCmd{})
	}
	thumb := float32(width) / float32(width+limit)
	thumb = max(thumb, min(.5, float32(g.Dp(24))/float32(width)))
	start := (1 - thumb) * float32(v.ScrollOff().X) / float32(limit)
	defer op.Offset(image.Pt(doc.ed.GutterWidth(), size.Y)).Push(g.Ops).Pop()
	g.Constraints = layout.Exact(image.Pt(width, g.Dp(bar.Width())))
	bar.Layout(g, layout.Horizontal, start, start+thumb)
	if delta := doc.horizontal.ScrollDistance(); delta != 0 {
		v.ScrollRel(int(math.Round(float64(delta/(1-thumb))*float64(limit))), 0)
		g.Execute(op.InvalidateCmd{})
	}
}

// Keep the tree and document tabs on the same baseline.
func fileHeader(g C, content W) D {
	h := min(g.Constraints.Max.Y, max(g.Dp(32), g.Sp(19)+g.Dp(10)))
	g.Constraints.Min.Y, g.Constraints.Max.Y = h, h
	return content(g)
}

func (p *codePage) tools(g C) D {
	d := p.d
	return fileHeader(g, func(g C) D {
		menu := d.fileMenuButton(p.prefix+"edit:menu", d.tr("编辑器菜单", "Editor menu"), true, p.editMenu.visible, func() {
			p.tree.menu.close()
			p.editMenu.openAt(g, image.Pt(g.Constraints.Max.X, 0))
		})
		parts := []layout.FlexChild{grow(p.tabBar)}
		if doc := p.active; doc != nil && markdownFile(doc.name) {
			parts = append(parts, fixed(p.markdownButton(doc)))
		}
		if p.active == nil || !p.active.preview {
			parts = append(parts, fixed(inset(3, 2, menu)))
		}
		return row(2, parts...)(g)
	})
}

func (p *codePage) draw(g C) D {
	d := p.d
	if p.active != nil && p.hidden {
		p.tree.menu.close()
	}
	if p.root == "" {
		return layout.Center.Layout(g, d.sub(d.tr("暂无工作区", "No workspace")))
	}
	body := func(g C) D {
		if p.active == nil {
			p.hidden = false
			return p.tree.draw(g, d, p)
		}
		p.applyFilePreferences(p.active)
		pane := func(g C) D {
			parts := []layout.FlexChild{fixed(p.tools), fixed(d.rule)}
			if doc := p.active; doc != nil && !doc.preview && doc.find.mode != "" {
				parts = append(parts, fixed(func(g C) D { return doc.find.draw(g, d, doc.ed, p.prefix, doc.changed) }))
			}
			parts = append(parts, grow(p.editor))
			return col(0, parts...)(g)
		}
		if p.hidden {
			return pane(g)
		}
		if g.Constraints.Max.X < g.Dp(350) {
			if p.active.focus {
				p.hidden = true
				return pane(g)
			}
			p.editMenu.close()
			return p.tree.draw(g, d, p)
		}
		tree := func(g C) D {
			width := max(g.Dp(155), min(g.Sp(260), g.Constraints.Max.X*30/100))
			g.Constraints.Min.X, g.Constraints.Max.X = width, width
			return p.tree.draw(g, d, p)
		}
		divider := func(g C) D {
			g.Constraints.Min = image.Pt(1, g.Constraints.Max.Y)
			fill(g, d.color("sideBar.border", d.colors.Border), 0)
			return D{Size: g.Constraints.Min}
		}
		return row(0, fixed(tree), fixed(divider), grow(pane))(g)
	}
	var parts []layout.FlexChild
	if doc := p.discard; doc != nil && doc.saving == nil {
		parts = append(parts, fixed(d.sub(d.tr("未保存：", "Unsaved: ")+doc.name)), fixed(row(4,
			fixed(d.action(p.prefix+"keep", d.tr("继续编辑", "Keep editing"), false, !p.busy, func() { p.selectDoc(doc, 0, 0) })),
			fixed(d.action(p.prefix+"discard", d.tr("放弃修改", "Discard"), false, !p.busy, func() { p.removeDoc(doc) })),
		)))
	}
	status := func(g C) D {
		text := p.message
		if p.busy {
			text = d.tr("处理中…", "Working…")
		} else if doc := p.active; doc != nil && doc.saving != nil {
			return d.singleLine(d.tr("保存中… ", "Saving… ")+doc.name, d.colors.Muted)(g)
		} else if doc != nil && doc.saveError != "" {
			return d.singleLine(d.tr("未保存 · ", "Not saved · ")+doc.saveError, d.colors.Danger)(g)
		} else if text == "" && doc != nil {
			line, column := doc.ed.CaretPos()
			ending := "LF"
			if doc.ed.DetectedLineEnding() == gvcode.CRLF {
				ending = "CRLF"
			}
			fg := d.color("statusBar.foreground", d.colors.Muted)
			location := fmt.Sprintf("%d:%d", line+1, column+1)
			if g.Constraints.Max.X >= g.Sp(220) {
				location += "    " + doc.language + "    " + ending
			}
			if doc.preview {
				location = d.tr("Markdown 预览", "Markdown preview")
			}
			return row(12, grow(d.treeLabel(doc.name, fg, false)), fixed(d.treeLabel(location, fg, false)))(g)
		}
		return d.singleLine(text, d.color("statusBar.foreground", d.colors.Text))(g)
	}
	parts = append(parts, grow(body))
	if p.busy || p.message != "" || p.active != nil {
		parts = append(parts, fixed(d.rule), fixed(box(d.color("statusBar.background", d.colors.Surface), 0, inset(10, 4, status))))
	}
	return col(0, parts...)(g)
}

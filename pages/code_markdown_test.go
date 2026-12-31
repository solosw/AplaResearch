package pages

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

func TestMarkdownContent(t *testing.T) {
	for _, name := range []string{"README.md", "notes.MARKDOWN", "doc/foo.Md", "a.mdown", "a.mkd", "a.mkdn"} {
		if !markdownFile(name) {
			t.Errorf("no preview for %s", name)
		}
	}
	for _, name := range []string{"README", "md/foo.txt", "a.md.go", "a.html", "a.mdx"} {
		if markdownFile(name) {
			t.Errorf("unexpected preview for %s", name)
		}
	}
	m := parseMarkdown("docs/index.md", `# 说明

**强调** and ~~old~~

> quote

- [x] done

| A | B |
|---|---|
| 1 | 2 |

~~~go
x < y
~~~

[label](javascript:alert) ![alt](https://invalid.invalid/pic)

<https://example.org> [file](file:///secret)

[another](../main.go) [Heading](#说明) [bad](../../out) [encoded](javascript&#58;alert)

[example](https://example.org/a?x=1&amp;y=2) <user@example.org>

<script>alert(1)</script>

<img src="https://invalid.invalid" onerror="alert(2)">
`)
	var links []markdownTarget
	var body strings.Builder
	for _, block := range m.blocks {
		for _, run := range block.runs {
			body.WriteString(run.text)
			if run.link != nil {
				links = append(links, run.link.target)
			}
		}
	}
	want := []markdownTarget{{web: "https://example.org"}, {file: "main.go"}, {file: "docs/index.md", anchor: "说明"}, {web: "https://example.org/a?x=1&y=2"}}
	if !slices.Equal(links, want) {
		t.Fatalf("links %+v", links)
	}
	b := m.blocks
	if b[0].heading != 1 || !b[1].runs[0].bold || !b[1].runs[2].strike || !b[2].quote || b[3].indent != 1 || len(b[4].table) != 2 || b[4].table[1][0][0].text != "1" || !b[5].pre {
		t.Fatal("lost formatting", b)
	}
	for _, want := range []string{"说明", "强调", "old", "quote", "☑", "x < y", "label", "alt", "https://example.org"} {
		if !strings.Contains(body.String(), want) {
			t.Errorf("missing %q in %s", want, body.String())
		}
	}
	for _, bad := range []string{"<script", "<img", "javascript:", "file:///", "invalid.invalid", "onerror="} {
		if strings.Contains(body.String(), bad) {
			t.Errorf("unsafe %q in %s", bad, body.String())
		}
	}
}

func waitMarkdown(t *testing.T, m *markdownPreview) {
	t.Helper()
	if m == nil {
		t.Fatal("missing preview")
	}
	if m.content != nil {
		return
	}
	select {
	case m.content = <-m.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("missing parsed Markdown")
	}
}

func TestResolveMarkdownLink(t *testing.T) {
	for raw, want := range map[string]markdownTarget{
		"../lib/file%20name.go":             {file: "lib/file name.go"},
		"./%E6%96%87.md#%E8%AF%B4%E6%98%8E": {file: "docs/文.md", anchor: "说明"},
		"#标题":                               {file: "docs/index.md", anchor: "标题"},
		"http://example.org/":               {web: "http://example.org/"},
	} {
		if got, ok := resolveMarkdownLink("docs/index.md", raw); !ok || got != want {
			t.Errorf("%q: %+v %v", raw, got, ok)
		}
	}
	for _, raw := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "data:text/html,hi", "//example.org/a", "https://user:password@example.org/", "https:foo", "mailto:x@y", "../../evil", "%2e%2E/%2e%2e/evil", "%2Fetc/passwd", "C%3A/absolute", "%5C%5Cbad.txt", "a%00.md", "a%0a.md", "broken%"} {
		if got, ok := resolveMarkdownLink("docs/index.md", raw); ok {
			t.Errorf("accepted %q: %+v", raw, got)
		}
	}
}

func TestMarkdownPreview(t *testing.T) {
	p := codeTabsFixture("readme.md", "main.go")
	defer p.page.close()
	p.hidden = true
	doc := p.active
	doc.ed.SetText("# 草稿")
	doc.changed()
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(680, 400))}
		panel := clip.Rect{Max: g.Constraints.Max}.Push(g.Ops)
		p.draw(g)
		panel.Pop()
		router.Frame(&ops)
	}
	click := func() {
		t.Helper()
		button := p.d.buttons["layout:"+p.prefix+"markdown"]
		if button == nil {
			t.Fatal("missing preview toggle")
		}
		button.Click()
		frame()
		frame()
	}
	frame()
	if p.page.server != nil || p.markdown != nil {
		t.Fatal("unexpected preview")
	}
	original, saveAt := doc.ed, doc.saveAt
	click()
	m := p.markdown
	waitMarkdown(t, m)
	frame()
	if !doc.preview || p.page.server != nil || m.content.blocks[0].runs[0].text != "草稿" {
		t.Fatal("missing native draft preview")
	}
	click()
	if doc.preview || p.markdown != nil || m.bound.Err() == nil || doc.ed != original || !doc.dirty || !doc.saveAt.Equal(saveAt) || doc.ed.Text() != "# 草稿" {
		t.Fatal("preview changed editor state or failed to close")
	}
	click()
	p.selectDoc(p.docs[1], 0, 0)
	if p.active.preview || p.markdown != nil || !doc.preview {
		t.Fatal("preview leaked across documents")
	}
	p.selectDoc(doc, 0, 0)
	frame()
	if !doc.preview || p.markdown == nil || m == p.markdown {
		t.Fatal("returning to the document did not recreate its private preview")
	}
	p.selectDoc(doc, 1, 2)
	if doc.preview || p.markdown != nil || !doc.focus {
		t.Fatal("search result did not return to source")
	}
}

func markdownFixture(t *testing.T) *codePage {
	p := codeTabsFixture("docs/readme.md", "chapter.md", "main.go")
	w := p.page.session
	p.page.owner, p.page.editor = "files", p
	w.ctx = t.Context()
	w.uiSources.Store(&uiSources{"files": {Version: "1"}})
	w.ui = []*uiEntry{{region: UITab, key: "rpc:editor", owner: "files", page: p.page}}
	p.d.sessions = []*workspaceSession{w}
	p.d.active, p.d.tool = w, w.ui[0].key
	p.active.preview = true
	t.Cleanup(p.closePreview)
	return p
}

func TestMarkdownPreviewJump(t *testing.T) {
	p := markdownFixture(t)
	w := p.page.session
	origin := p.active
	origin.ed.SetText("[chapter](../chapter.md#标题) [code](../main.go)")
	click := func(index int) {
		p.startMarkdown(origin)
		waitMarkdown(t, p.markdown)
		p.markdown.clicked = p.markdown.content.blocks[0].runs[index].link
	}
	click(0)
	p.d.pollCodePages(C{})
	if doc := p.active; doc != p.docs[1] || !doc.preview || doc.previewAnchor != "标题" || p.markdown != nil {
		t.Fatal("failed to select the linked markdown heading")
	}
	p.selectDoc(origin, 0, 0)
	click(2)
	w.uiSources.Store(&uiSources{"files": {Version: "2"}})
	p.d.pollCodePages(C{})
	if p.active != origin {
		t.Fatal("queued click crossed an installation change")
	}
	p.renamed("docs", "manual")
	if p.markdown != nil || !origin.preview {
		t.Fatal("relative links kept old directory after rename")
	}
	click(2)
	p.d.pollCodePages(C{})
	if p.active != p.docs[2] || p.active.preview || p.markdown != nil {
		t.Fatal("failed to open linked source file")
	}
}

func TestMarkdownNativeLinks(t *testing.T) {
	p := markdownFixture(t)
	doc := p.active
	doc.ed.SetText("[Jump](#标题-hello-1) [source](../main.go)\n\n## 标题 Hello\n\n> Quote **bold** and ~~strike~~\n\n- [x] done\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n~~~go\n" + strings.Repeat("var x = 0; ", 40) + "\n~~~\n\n" + strings.Repeat("paragraph\n\n", 40) + "## 标题 Hello\n\n" + strings.Repeat("after\n\n", 20))
	p.startMarkdown(doc)
	m := p.markdown
	waitMarkdown(t, m)
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(490, 350))}
		p.pollMarkdown(g)
		if p.active == doc {
			p.drawMarkdown(g, doc)
		}
		router.Frame(&ops)
	}
	frame()
	frame()
	if p.page.server != nil || m.content.blocks[4].horizontal == nil || m.content.blocks[5].horizontal.Position.Length < 490 {
		t.Fatal("missing native table or horizontal scrolling")
	}
	var pos f32.Point
	for _, node := range router.AppendSemantics(nil) {
		if node.Desc.Label == "Jump" && node.Desc.Bounds.Dx() < 490 {
			r := node.Desc.Bounds
			pos = f32.Pt(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2))
			break
		}
	}
	if pos == (f32.Point{}) {
		t.Fatal("no clickable link")
	}
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	frame()
	frame()
	if m.list.Position.First != m.content.headings["标题-hello-1"] || m.list.Position.First == 0 {
		t.Fatalf("missing duplicate heading jump: %+v %+v", m.list.Position, m.content.headings)
	}
	p.jumpMarkdown(m, "missing")
	if p.message == "" {
		t.Fatal("missing heading not reported")
	}
	p.jumpMarkdown(m, "")
	frame()
	btn := &m.content.blocks[0].runs[2].link.button
	g := C{Source: router.Source(), Ops: &ops}
	g.Execute(key.FocusCmd{Tag: btn})
	frame()
	router.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	frame()
	frame()
	if p.active != p.docs[2] {
		t.Fatal("Enter did not activate focused file link")
	}
}

func TestMarkdownWrapping(t *testing.T) {
	p := markdownFixture(t)
	g := C{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(84, 260))}
	for _, value := range []string{"hello 世界 and more words", "说明\n", "abc\nline two", "{ <script> }", "école", "e\u0301😊"} {
		l := markdownRun{text: value}.label(p.d, 15, false)
		for _, x := range []int{0, 30, 83} {
			ends := markdownBreaks(g, l, x)
			n := 0
			for _, end := range ends {
				if end <= n || end > len(value) || !utf8.ValidString(value[n:end]) {
					t.Fatalf("invalid boundaries for %q: %v", value, ends)
				}
				n = end
			}
			if n != len(value) {
				t.Fatalf("truncated %q at %d", value, n)
			}
		}
	}
}

func TestMarkdownClosingRevokesLink(t *testing.T) {
	p := markdownFixture(t)
	p.active.ed.SetText("[local](../chapter.md) [web](https://example.org)")
	p.startMarkdown(p.active)
	m := p.markdown
	waitMarkdown(t, m)
	if !documentSource(m.bound, p.page.session, p.page.owner) {
		t.Fatal("no initial binding")
	}
	m.clicked = m.content.blocks[0].runs[0].link
	p.closePreview()
	p.pollMarkdown(C{})
	if documentSource(m.bound, p.page.session, p.page.owner) || p.active != m.doc {
		t.Fatal("stale preview can still follow links")
	}
}

func TestReleaseIdleMarkdownPreview(t *testing.T) {
	p := markdownFixture(t)
	doc := p.active
	doc.ed.SetText("# Unsaved")
	doc.changed()
	p.startMarkdown(doc)
	g := C{Ops: new(op.Ops), Now: time.Now()}
	p.d.settings = true
	p.pollMarkdown(g)
	g.Now = g.Now.Add(45 * time.Second)
	p.d.settings = false
	p.pollMarkdown(g)
	p.d.settings = true
	g.Now = g.Now.Add(20 * time.Second)
	p.pollMarkdown(g)
	if p.markdown == nil {
		t.Fatal("discarded recently visible preview")
	}
	g.Now = g.Now.Add(time.Minute)
	p.pollMarkdown(g)
	if p.markdown != nil || !doc.preview || !doc.dirty || doc.ed.Text() != "# Unsaved" {
		t.Fatal("failed to release inactive preview")
	}
}

func TestMarkdownRenameAndClose(t *testing.T) {
	p := codeTabsFixture("notes.md")
	doc := p.active
	doc.preview = true
	p.renamed("notes.md", "notes.txt")
	if doc.preview {
		t.Fatal("preview still active on a text file")
	}
	p.renamed("notes.txt", "notes.markdown")
	doc.preview = true
	var ops op.Ops
	var router input.Router
	g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(640, 360))}
	p.drawMarkdown(g, doc)
	defer p.page.close()
	if p.markdown == nil {
		t.Fatal(p.page.err)
	}
	p.removeDoc(doc)
	if p.markdown != nil || p.active != nil {
		t.Fatal("closing the last document kept the preview alive")
	}
}

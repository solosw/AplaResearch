package pages

import (
	"encoding/json"
	"image"
	"net/http"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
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
	data, err := markdownHTML(`# 说明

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

<script>alert(1)</script>

<img src="https://invalid.invalid" onerror="alert(2)">
`)
	var body string
	if err != nil || json.Unmarshal(data, &body) != nil {
		t.Fatalf("render: %s, %v", data, err)
	}
	for _, want := range []string{"<h1>说明</h1>", "<strong>强调</strong>", "<del>old</del>", "<blockquote>", "checkbox", "<table>", "<pre><code", "x &lt; y", "label", "alt", "https://example.org"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
	for _, unwanted := range []string{"<script", "<img", "href=", "src=", "javascript:", "file:///", "invalid.invalid", "onerror="} {
		if strings.Contains(body, unwanted) {
			t.Errorf("unsafe %q in %s", unwanted, body)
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
	if p.page.server != nil || p.page.view != nil {
		t.Fatal("native editor initialized a WebView before preview")
	}
	original, saveAt := doc.ed, doc.saveAt
	click()
	if !doc.preview || p.page.server == nil || p.page.view == nil {
		t.Fatal("preview failed", p.page.err)
	}
	url := p.page.server.URL()
	call := func(method string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"call", strings.NewReader(`{"method":"`+method+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+req.URL.Host)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var reply struct{ Result string }
		if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, reply.Result
	}
	if code, body := call("markdown.preview"); code != http.StatusOK || !strings.Contains(body, "<h1>草稿</h1>") {
		t.Fatalf("missing unsaved draft: %d %q", code, body)
	}
	if code, _ := call("reader.read"); code != http.StatusForbidden {
		t.Fatal("preview exposed reader.read", code)
	}
	click()
	if doc.preview || p.page.server != nil || p.page.view != nil || doc.ed != original || !doc.dirty || !doc.saveAt.Equal(saveAt) || doc.ed.Text() != "# 草稿" {
		t.Fatal("preview changed editor state or failed to close")
	}
	click()
	p.selectDoc(p.docs[1], 0, 0)
	if p.active.preview || p.page.server != nil || !doc.preview {
		t.Fatal("preview leaked across documents")
	}
	p.selectDoc(doc, 0, 0)
	frame()
	if !doc.preview || p.page.server == nil || p.page.server.URL() == url {
		t.Fatal("returning to the document did not recreate its private preview")
	}
	p.selectDoc(doc, 1, 2)
	if doc.preview || p.page.server != nil || !doc.focus {
		t.Fatal("search result did not return to source")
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
	if p.page.server == nil {
		t.Fatal(p.page.err)
	}
	p.removeDoc(doc)
	if p.page.server != nil || p.active != nil {
		t.Fatal("closing the last document kept the preview alive")
	}
}

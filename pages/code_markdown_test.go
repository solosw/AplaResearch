package pages

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"github.com/solosw/AplaResearch/sdk/vuepage"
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
	links := markdownLinks{document: "docs/index.md"}
	data, err := links.markdownHTML(`# 说明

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
`, "")
	var result struct{ HTML string }
	if err != nil || json.Unmarshal(data, &result) != nil {
		t.Fatalf("render: %s, %v", data, err)
	}
	wantLinks := []markdownTarget{{web: "https://example.org"}, {file: "main.go"}, {web: "https://example.org/a?x=1&y=2"}}
	if !slices.Equal(links.targets, wantLinks) {
		t.Fatalf("links: %+v", links.targets)
	}
	body := result.HTML
	for _, want := range []string{"data-jump='1'", "data-jump='2'", "data-anchor='说明'", "<h1>说明</h1>", "<strong>强调</strong>", "<del>old</del>", "<blockquote>", "checkbox", "<table>", "<pre><code", "x &lt; y", "label", "alt", "https://example.org"} {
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
		var reply struct{ Result struct{ HTML string } }
		if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, reply.Result.HTML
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

func clickMarkdownLink(t *testing.T, p *codePage, body string, want int) {
	t.Helper()
	if p.page.server == nil {
		t.Fatal("missing preview", p.page.err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, p.page.server.URL()+"call", strings.NewReader(`{"method":"markdown.open","params":`+body+"}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://"+req.URL.Host)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("open %s: %d", body, resp.StatusCode)
	}
}

func TestMarkdownPreviewJump(t *testing.T) {
	p := codeTabsFixture("docs/readme.md", "chapter.md", "main.go")
	defer p.page.close()
	w := p.page.session
	p.page.owner, p.page.editor = "files", p
	w.ctx = t.Context()
	w.uiSources.Store(&uiSources{"files": {Version: "1"}})
	w.ui = []*uiEntry{{region: UITab, key: "rpc:editor", owner: "files", page: p.page}}
	p.d.sessions = []*workspaceSession{w}
	p.d.active, p.d.tool = w, w.ui[0].key
	origin := p.active
	origin.preview = true
	origin.ed.SetText("[chapter](../chapter.md#标题) [code](../main.go)")
	p.startMarkdown(origin)
	open := func(body string, want int) {
		t.Helper()
		clickMarkdownLink(t, p, body, want)
	}
	open(`{"url":"https://example.org"}`, http.StatusBadGateway)
	open(`{"index":3}`, http.StatusBadGateway)
	open(`{"index":1}`, http.StatusOK)
	if p.active != origin {
		t.Fatal("HTTP callback changed the layout directly")
	}
	p.d.pollCodePages(C{})
	if doc := p.active; doc != p.docs[1] || !doc.preview || doc.previewAnchor != "标题" || p.page.server != nil {
		t.Fatal("failed to select the linked markdown heading")
	}
	p.selectDoc(origin, 0, 0)
	p.startMarkdown(origin)
	open(`{"index":2}`, http.StatusOK)
	w.uiSources.Store(&uiSources{"files": {Version: "2"}})
	p.d.pollCodePages(C{})
	if p.active != origin {
		t.Fatal("queued click crossed an installation change")
	}
	open(`{"index":2}`, http.StatusBadGateway)
	p.renamed("docs", "manual")
	if p.page.server != nil || !origin.preview {
		t.Fatal("relative links kept the old directory after rename")
	}
	p.startMarkdown(origin)
	open(`{"index":2}`, http.StatusOK)
	p.d.pollCodePages(C{})
	if p.active != p.docs[2] || p.active.preview || p.page.server != nil {
		t.Fatal("failed to open linked source file")
	}
}

func TestMarkdownPreviewBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run the headless browser check")
	}
	links := markdownLinks{document: "readme.md"}
	markup, err := links.markdownHTML("[jump](#标题-hello-1) [go](main.go) <https://example.org> [bad](javascript:alert) ![alt](https://example.org/a.jpg)\n\n## 标题 Hello\n\n"+strings.Repeat("paragraph\n\n", 40)+"## 标题 Hello\n", "")
	if err != nil {
		t.Fatal(err)
	}
	const observe = `const observer = new MutationObserver(() => {
		const h = document.querySelectorAll('article h2'); if (h.length !== 2) return
		observer.disconnect()
		const links = document.querySelectorAll('article [role=link]')
		if (links.length !== 3 || document.querySelector('article [href], article [src], article img')) return apla.call('failed')
		links[0].dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}))
		if (document.activeElement !== h[1] || scrollY <= 0) return apla.call('failed')
		links[1].click()
		const clickWeb = () => {
			if (document.querySelector('.notice')) links[2].click()
			else requestAnimationFrame(clickWeb)
		}
		requestAnimationFrame(clickWeb)
	})
	observer.observe(document.body, { childList:true,subtree:true })
	`
	report := make(chan string, 1)
	server, err := vuepage.Open(observe+markdownModule, []string{"markdown.preview", "markdown.open", "failed"}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if method == "markdown.preview" {
			return markup, nil
		}
		select {
		case report <- method + string(params):
		case <-ctx.Done():
		}
		if string(params) == `{"index":1}` {
			return nil, context.Canceled
		}
		return json.RawMessage("true"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(), "--disable-background-networking", "--disable-component-update", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", server.URL())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process.Signal(os.Interrupt) != nil {
			cancel()
		}
		cmd.Wait()
	}()
	for _, want := range []string{`markdown.open{"index":1}`, `markdown.open{"index":2}`} {
		select {
		case got := <-report:
			if got != want {
				t.Fatalf("unexpected browser result %s, want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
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

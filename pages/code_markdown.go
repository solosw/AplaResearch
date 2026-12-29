package pages

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"html"
	"image"
	"path"
	"strings"
	"sync"

	"gioui.org/op/clip"
	"github.com/solosw/AplaResearch/sdk/vuepage"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

//go:embed code_markdown.js
var markdownModule string

func markdownFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mkdn":
		return true
	}
	return false
}

// Keep Goldmark's default raw HTML suppression. Render only the visible
// children of links and images, never their destinations or titles.
type inertMarkdownLinks struct{}

func (inertMarkdownLinks) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindLink, renderMarkdownLabel)
	reg.Register(ast.KindImage, renderMarkdownLabel)
	reg.Register(ast.KindAutoLink, renderMarkdownLabel)
}

func renderMarkdownLabel(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		_, err := w.WriteString("</span>")
		return ast.WalkContinue, err
	}
	text := "<span class='link'>"
	switch n := node.(type) {
	case *ast.Image:
		text = "<span class='image'>▧ "
	case *ast.AutoLink:
		text += html.EscapeString(string(n.Label(src)))
	}
	_, err := w.WriteString(text)
	return ast.WalkContinue, err
}

var markdownRenderer = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(inertMarkdownLinks{}, 100))),
)

func markdownHTML(source string) (json.RawMessage, error) {
	var markup, data bytes.Buffer
	if err := markdownRenderer.Convert([]byte(source), &markup); err != nil {
		return nil, err
	}
	// The response is JSON data, never part of the JavaScript module. Avoid
	// inflating every tag by escaping its angle brackets in the 1 MiB bridge.
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(markup.String()); err != nil {
		return nil, err
	}
	if data.Len() > 1<<20 {
		return nil, errors.New("Markdown 预览结果超过 1 MiB")
	}
	return data.Bytes(), nil
}

func (p *codePage) markdownButton(doc *codeDocument) W {
	d := p.d
	title := d.tr("预览", "Preview")
	if doc.preview {
		title = d.tr("源码", "Source")
	}
	return d.navButton(p.prefix+"markdown", title, false, inset(7, 4, d.singleLine(title, d.colors.Accent)), func() {
		if p.active != doc {
			return
		}
		p.editMenu.close()
		doc.find.mode = ""
		doc.preview = !doc.preview
		doc.focus, doc.line, doc.column = !doc.preview, 0, 0
		if !doc.preview {
			p.closePreview()
		}
	})
}

// The editor owns at most one web view, even with multiple Markdown tabs.
func (p *codePage) closePreview() {
	if p.page != nil && (p.page.server != nil || p.page.err != nil) {
		p.page.close()
	}
}

func (p *codePage) drawMarkdown(g C, doc *codeDocument) D {
	page := p.page
	if page.server == nil && page.err == nil {
		// Read Gio state here. The HTTP handler can run on any goroutine
		// and must never consult the active tab or call the editor provider.
		// A final input event can share a frame with the Preview click.
		doc.updateEditor(g)
		text := doc.ed.Text()
		render := sync.OnceValues(func() (json.RawMessage, error) { return markdownHTML(text) })
		page.server, page.err = vuepage.Open(markdownModule, []string{"markdown.preview"},
			func(context.Context, string, json.RawMessage) (json.RawMessage, error) { return render() })
		if page.server != nil {
			page.server.SetTheme(p.d.vue.theme)
		}
	}
	// Only the editor rectangle may be covered by the native web view.
	defer clip.Rect(image.Rectangle{Max: g.Constraints.Max}).Push(g.Ops).Pop()
	entry := uiEntry{key: p.prefix + "markdown", region: UITab, UIItem: UIItem{Title: doc.name}}
	return page.drawVue(g, p.d, &entry)
}

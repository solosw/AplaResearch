package pages

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"html"
	"image"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"gioui.org/op/clip"
	"github.com/solosw/AplaResearch/sdk/vuepage"
	"github.com/solosw/AplaResearch/sdk/workdocument"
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

type markdownTarget struct {
	web, file, anchor string
}

func resolveMarkdownLink(document, raw string) (markdownTarget, bool) {
	u, err := url.Parse(raw)
	if err != nil || raw == "" || strings.Contains(raw, "\\") || u.User != nil || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return markdownTarget{}, false
	}
	if (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
		return markdownTarget{web: u.String()}, true
	}
	if u.Scheme != "" || u.Host != "" || u.RawQuery != "" || u.ForceQuery || strings.HasPrefix(raw, "//") ||
		path.IsAbs(u.Path) || strings.ContainsAny(u.Path, "\\:") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return markdownTarget{}, false
	}
	name := document
	if u.Path != "" {
		name = path.Join(path.Dir(document), u.Path)
	}
	return markdownTarget{file: name, anchor: u.Fragment}, treePath(name)
}

// Keep destinations in the immutable preview. A click can only select a link
// present in this draft. No URL is ever assigned to a WebView href or src.
type markdownLinks struct {
	document string
	targets  []markdownTarget
}

func (m *markdownLinks) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindLink, m.renderLink)
	reg.Register(ast.KindImage, m.renderLink)
	reg.Register(ast.KindAutoLink, m.renderLink)
}

func (m *markdownLinks) renderLink(w util.BufWriter, src []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		_, err := w.WriteString("</span>")
		return ast.WalkContinue, err
	}
	var raw, label string
	switch n := node.(type) {
	case *ast.Image:
		_, err := w.WriteString("<span class='image'>▧ ")
		return ast.WalkContinue, err
	case *ast.Link:
		raw = string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(n.Destination))))
	case *ast.AutoLink:
		label = html.EscapeString(string(n.Label(src)))
		if n.AutoLinkType == ast.AutoLinkURL {
			raw = string(n.URL(src))
		}
	}
	attrs := ""
	if target, ok := resolveMarkdownLink(m.document, raw); ok {
		attrs = " title='" + html.EscapeString(raw) + "'"
		if target.file == m.document {
			attrs += " data-anchor='" + html.EscapeString(target.anchor) + "'"
		} else {
			m.targets = append(m.targets, target)
			attrs += " data-jump='" + strconv.Itoa(len(m.targets)) + "'"
		}
	}
	_, err := w.WriteString("<span" + attrs + ">" + label)
	return ast.WalkContinue, err
}

func (m *markdownLinks) markdownHTML(source, anchor string) (json.RawMessage, error) {
	var markup, data bytes.Buffer
	r := goldmark.New(goldmark.WithExtensions(extension.GFM),
		goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(m, 100))))
	if err := r.Convert([]byte(source), &markup); err != nil {
		return nil, err
	}
	// The response is JSON data, never part of the JavaScript module. Avoid
	// inflating every tag by escaping its angle brackets in the 1 MiB bridge.
	enc := json.NewEncoder(&data)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]string{"html": markup.String(), "anchor": anchor}); err != nil {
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
	p.markdownJump = nil
	if p.page != nil && (p.page.server != nil || p.page.err != nil) {
		p.page.close()
	}
}

func (p *codePage) startMarkdown(doc *codeDocument) {
	d, page := p.d, p.page
	w, owner := page.session, page.owner
	bound := w.bind(context.Background())
	links := markdownLinks{document: doc.name}
	text, anchor := doc.ed.Text(), doc.previewAnchor
	doc.previewAnchor = ""
	render := sync.OnceValues(func() (json.RawMessage, error) { return links.markdownHTML(text, anchor) })
	jumps := make(chan func(), 1)
	p.markdownJump = jumps
	// Called only on the layout goroutine, including after asynchronous reads.
	current := func() bool {
		e := d.uiEntry(d.tool)
		return p.markdownJump == jumps && page.server != nil && p.active == doc && doc.preview && doc.name == links.document &&
			e != nil && e.page == page && d.pageVisible(e) && !page.closing && p.discard == nil &&
			page.session == w && page.owner == owner && w.ctx.Err() == nil && w.currentUISource(bound, owner)
	}
	page.server, page.err = vuepage.Open(markdownModule, []string{"markdown.preview", "markdown.open"},
		func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
			markup, err := render()
			if method == "markdown.preview" || err != nil {
				return markup, err
			}
			var req struct{ Index int }
			if json.Unmarshal(raw, &req) != nil || req.Index < 1 || req.Index > len(links.targets) {
				return nil, errors.New("无效的 Markdown 链接")
			}
			client, ctx, release := d.pageCall(ctx, w)
			defer release()
			if client != w.client || !w.currentUISource(bound, owner) || !documentSource(ctx, w, owner) {
				return nil, context.Canceled
			}
			target := links.targets[req.Index-1]
			if target.web != "" {
				if err := workdocument.OpenURL(ctx, owner, target.web, func() bool {
					return w.currentUISource(bound, owner) && documentSource(ctx, w, owner)
				}); err != nil {
					return nil, err
				}
			} else {
				select {
				case jumps <- func() {
					if !current() {
						return
					}
					p.openFileAt(target.file, 0, 0, func(next *codeDocument) bool {
						if !current() {
							return false
						}
						if markdownFile(next.name) {
							next.preview, next.previewAnchor = true, target.anchor
						}
						return true
					})
				}:
					d.invalidate()
				default:
					return nil, errors.New("正在打开文件，请稍后重试")
				}
			}
			return json.RawMessage("true"), nil
		})
	if page.server != nil {
		page.server.SetTheme(d.vue.theme)
	}
}

func (p *codePage) drawMarkdown(g C, doc *codeDocument) D {
	page := p.page
	if page.server == nil && page.err == nil {
		// A final input event can share a frame with the Preview click.
		doc.updateEditor(g)
		p.startMarkdown(doc)
	}
	// Only the editor rectangle may be covered by the native web view.
	defer clip.Rect(image.Rectangle{Max: g.Constraints.Max}).Push(g.Ops).Pop()
	entry := uiEntry{key: p.prefix + "markdown", region: UITab, UIItem: UIItem{Title: doc.name}}
	return page.drawVue(g, p.d, &entry)
}

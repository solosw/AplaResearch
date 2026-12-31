package pages

import (
	"context"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"github.com/solosw/AplaResearch/sdk/workdocument"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	ext "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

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

// Links are created only while parsing this draft. Raw HTML and image
// destinations never become controls or trigger resource requests.
type markdownLink struct {
	target markdownTarget
	button widget.Clickable
}

type markdownRun struct {
	text                       string
	bold, italic, strike, code bool
	link                       *markdownLink
}

type markdownBlock struct {
	heading, indent  int
	quote, rule, pre bool
	runs             []markdownRun
	table            [][][]markdownRun
	align            []ext.Alignment
	horizontal       *widget.List
	selection        *widget.Selectable
}

type markdownContent struct {
	blocks   []markdownBlock
	headings map[string]int
}

func markdownText(s []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(s))))
}

func markdownRuns(document string, src []byte, parent ast.Node) []markdownRun {
	var runs []markdownRun
	var walk func(ast.Node, markdownRun, int)
	walk = func(parent ast.Node, style markdownRun, depth int) {
		if depth > 64 {
			return
		}
		for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
			r := style
			var raw string
			switch n := node.(type) {
			case *ast.Text:
				value := n.Segment.Value(src)
				if r.code || n.IsRaw() {
					r.text = string(value)
				} else {
					r.text = markdownText(value)
				}
				if n.HardLineBreak() {
					r.text += "\n"
				} else if n.SoftLineBreak() {
					r.text += " "
				}
			case *ast.String:
				r.text = string(n.Value)
			case *ast.CodeSpan:
				r.code = true
			case *ast.Emphasis:
				if n.Level == 2 {
					r.bold = true
				} else {
					r.italic = true
				}
			case *ext.Strikethrough:
				r.strike = true
			case *ext.TaskCheckBox:
				if n.IsChecked {
					r.text = "☑ "
				} else {
					r.text = "☐ "
				}
			case *ast.Link:
				raw = markdownText(n.Destination)
			case *ast.AutoLink:
				r.text = string(n.Label(src))
				if n.AutoLinkType == ast.AutoLinkURL {
					raw = string(n.URL(src))
				}
			case *ast.Image:
				r.italic = true
				r.text = "▧ "
			case *ast.RawHTML:
				continue
			}
			if raw != "" {
				if target, ok := resolveMarkdownLink(document, raw); ok {
					r.link = &markdownLink{target: target}
				}
			}
			if r.text != "" {
				runs = append(runs, r)
				r.text = ""
			}
			if node.HasChildren() {
				walk(node, r, depth+1)
			}
		}
	}
	walk(parent, markdownRun{}, 0)
	return runs
}

func parseMarkdown(document, source string) *markdownContent {
	src := []byte(source)
	root := goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser().Parse(text.NewReader(src))
	m := &markdownContent{headings: make(map[string]int)}
	counts := map[string]int{}
	var walk func(ast.Node, int, bool, int)
	walk = func(parent ast.Node, indent int, quote bool, depth int) {
		if depth > 64 {
			return
		}
		for node := parent.FirstChild(); node != nil; node = node.NextSibling() {
			b := markdownBlock{indent: indent, quote: quote}
			switch n := node.(type) {
			case *ast.List:
				number := n.Start
				for li := n.FirstChild(); li != nil; li = li.NextSibling() {
					first := len(m.blocks)
					walk(li, indent+1, quote, depth+1)
					if first < len(m.blocks) {
						prefix := "•  "
						if n.IsOrdered() {
							prefix = strconv.Itoa(number) + ".  "
							number++
						}
						block := &m.blocks[first]
						block.runs = append([]markdownRun{{text: prefix}}, block.runs...)
					}
				}
				continue
			case *ast.Blockquote:
				walk(n, indent, true, depth+1)
				continue
			case *ast.HTMLBlock:
				continue
			case *ast.ThematicBreak:
				b.rule = true
			case *ast.CodeBlock, *ast.FencedCodeBlock:
				b.pre = true
				b.runs = []markdownRun{{text: strings.TrimSuffix(strings.ReplaceAll(string(n.Lines().Value(src)), "\t", "    "), "\n"), code: true}}
			case *ext.Table:
				b.align = n.Alignments
				for row := n.FirstChild(); row != nil; row = row.NextSibling() {
					var cells [][]markdownRun
					for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
						cells = append(cells, markdownRuns(document, src, cell))
					}
					b.table = append(b.table, cells)
				}
			default:
				b.runs = markdownRuns(document, src, node)
				if n, ok := node.(*ast.Heading); ok {
					b.heading = n.Level
					var name strings.Builder
					for _, r := range b.runs {
						name.WriteString(r.text)
					}
					label := strings.TrimSpace(name.String())
					base := strings.Map(func(r rune) rune {
						switch {
						case unicode.IsSpace(r):
							return '-'
						case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_':
							return unicode.ToLower(r)
						}
						return -1
					}, label)
					i := counts[base]
					slug := base
					for {
						if i > 0 {
							slug = base + "-" + strconv.Itoa(i)
						}
						if _, exists := m.headings[slug]; !exists {
							break
						}
						i++
					}
					counts[base] = i + 1
					m.headings[slug] = len(m.blocks)
					if _, exists := m.headings[label]; !exists {
						m.headings[label] = len(m.blocks)
					}
				}
			}
			m.blocks = append(m.blocks, b)
		}
	}
	walk(root, 0, false, 0)
	return m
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

type markdownPreview struct {
	doc       *codeDocument
	document  string
	bound     context.Context
	cancel    context.CancelFunc
	ready     chan *markdownContent
	content   *markdownContent
	list      widget.List
	clicked   *markdownLink
	idleUntil time.Time
}

func (p *codePage) closePreview() {
	if m := p.markdown; m != nil {
		m.cancel()
		p.markdown = nil
	}
}

func (p *codePage) startMarkdown(doc *codeDocument) {
	ctx, cancel := context.WithCancel(p.page.session.bind(context.Background()))
	m := &markdownPreview{bound: ctx, cancel: cancel, document: doc.name, doc: doc, ready: make(chan *markdownContent, 1)}
	p.markdown = m
	m.list.Axis = layout.Vertical
	source := doc.ed.Text()
	go func() {
		m.ready <- parseMarkdown(m.document, source)
		p.d.invalidate()
	}()
}

func (p *codePage) jumpMarkdown(m *markdownPreview, anchor string) {
	index, found := m.content.headings[anchor]
	if anchor == "" {
		index, found = 0, true
	} else if !found {
		index, found = m.content.headings[strings.ToLower(anchor)]
	}
	if !found {
		p.message = p.d.tr("找不到章节 #", "Heading not found: #") + anchor
		return
	}
	p.message = ""
	m.list.ScrollTo(index)
}

func (p *codePage) pollMarkdown(g C) {
	m := p.markdown
	if m == nil {
		return
	}
	d, page := p.d, p.page
	w, owner := page.session, page.owner
	visible := func() bool { e := d.uiEntry(d.tool); return e != nil && e.page == page && d.pageVisible(e) }
	if visible() {
		m.idleUntil = time.Time{}
	} else {
		if m.idleUntil.IsZero() {
			m.idleUntil = g.Now.Add(time.Minute)
		}
		if !g.Now.Before(m.idleUntil) {
			p.closePreview()
			return
		}
		g.Execute(op.InvalidateCmd{At: m.idleUntil})
	}
	if m.clicked == nil {
		return
	}
	target := m.clicked.target
	m.clicked = nil
	current := func() bool {
		return p.markdown == m && p.active == m.doc && m.doc.preview && m.doc.name == m.document && visible() && !page.closing && p.discard == nil && page.session == w && page.owner == owner && documentSource(m.bound, w, owner)
	}
	if p.busy || !current() {
		return
	}
	if target.file == m.document {
		p.jumpMarkdown(m, target.anchor)
		return
	}
	if target.web != "" {
		p.fileAction(func(ctx context.Context) error {
			return workdocument.OpenURL(m.bound, owner, target.web, func() bool {
				return documentSource(m.bound, w, owner) && documentSource(ctx, w, owner)
			})
		}, func(err error) {
			if err != nil && current() {
				p.message = err.Error()
			}
		})
		return
	}
	p.openFileAt(target.file, 0, 0, false, func(next *codeDocument) bool {
		if !current() {
			return false
		}
		if markdownFile(next.name) {
			next.preview, next.previewAnchor = true, target.anchor
		}
		return true
	})
}

package pages

import (
	"image"
	"io"
	"path"
	"runtime"
	"slices"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
)

func (p *codePage) tabCaption(doc *codeDocument) string {
	name := path.Base(doc.name)
	for _, other := range p.docs {
		if other != doc && path.Base(other.name) == name {
			return name + " · " + path.Dir(doc.name)
		}
	}
	return name
}

func (p *codePage) tabBar(g C) D {
	d, width := p.d, g.Constraints.Max.X
	if width != p.tabWidth {
		p.tabWidth = width
		p.tabs.ScrollTo(slices.Index(p.docs, p.active))
	}
	view := d.themedList(&p.tabs)
	view.AnchorStrategy = material.Overlay
	view.Track.MinorPadding, view.Indicator.MinorWidth = 1, 3
	// Changing the document slice or scroll offset during list layout invalidates
	// the remaining indices, including the offscreen rows used for scrolling.
	var activate, closeDoc *codeDocument
	dims := view.Layout(g, len(p.docs), func(g C, i int) D {
		doc := p.docs[i]
		selected := doc == p.active
		fg, bg := d.tabColors(UITab, selected, d.colors.Text)
		n := fileNode{treeEntry: treeEntry{Name: path.Base(doc.name)}}
		icon, tint := n.icon(d, d.colors.Muted)
		caption := p.tabCaption(doc)
		if doc.saveError != "" {
			caption = "! " + caption
		} else if doc.dirty {
			caption = "● " + caption
		}
		label := d.navButton(p.prefix+"tab:"+doc.name, doc.name, selected,
			inset(7, 5, row(5, fixed(glyph(icon, 15, tint)), fixed(d.singleLine(caption, fg)))), func() { activate = doc })
		closeButton := d.navClickable(d.button(p.prefix+"tab-close:"+doc.name), d.tr("关闭 ", "Close ")+doc.name, false, func(hot bool) W {
			icon := inset(4, 4, glyph(closeIcon, 14, fg))
			if hot {
				return box(d.color("toolbar.hoverBackground", d.colors.hover()), 4, icon)
			}
			return icon
		}, func() { closeDoc = doc })
		g.Constraints.Max.X = min(width, g.Dp(260))
		tab := row(0, fixed(func(g C) D {
			g.Constraints.Max.X = max(0, g.Constraints.Max.X-g.Dp(22))
			dims := label(g)
			d.fileDragSource(g, &doc.name, dims.Size, p, doc.name)
			return dims
		}), fixed(func(g C) D {
			if p.busy {
				g = g.Disabled()
			}
			return closeButton(g)
		}))
		dims := box(bg, 0, func(g C) D { return layout.Center.Layout(g, tab) })(g)
		if selected {
			line := image.Rect(0, 0, dims.Size.X, g.Dp(2))
			paint.FillShape(g.Ops, d.color("tab.activeBorderTop", d.colors.Accent), clip.Rect(line).Op())
		}
		return dims
	})
	if closeDoc != nil && !p.busy {
		if closeDoc.saving != nil || !closeDoc.saveAt.IsZero() {
			closeDoc.closeAfterSave = true
			p.saveDocument(closeDoc)
		} else if closeDoc.ed.Text() != closeDoc.saved {
			p.discard = closeDoc
		} else {
			p.removeDoc(closeDoc)
		}
	} else if activate != nil {
		p.selectDoc(activate, 0, 0)
	}
	return dims
}

func (p *codePage) editorActions(g C, doc *codeDocument) {
	m, d, ed := &p.editMenu, p.d, doc.ed
	if pos, ok := secondaryPress(g, m, g.Constraints.Max); ok {
		textPos := pos.Sub(image.Pt(ed.GutterWidth(), 0))
		_, _, offset := ed.TextView().QueryPos(textPos)
		a, b := ed.Selection()
		if a == b || offset < min(a, b) || offset > max(a, b) {
			ed.TextView().MoveCoord(textPos)
			ed.ClearSelection()
		}
		p.tree.menu.close()
		m.openAt(g, pos)
	}
	if !m.visible {
		return
	}
	mod, alt, shift := "Ctrl+", "Alt+", "Shift+"
	if runtime.GOOS == "darwin" {
		mod, alt, shift = "⌘", "⌥", "⇧"
	}
	item := func(id, title, shortcut string, enabled bool, run func()) contextAction {
		a := contextAction{id: p.prefix + "edit:" + id, title: title, shortcut: shortcut, icon: fileActionIcons[id]}
		if enabled {
			a.run = run
		}
		return a
	}
	writable := !ed.ReadOnly()
	wrap := d.tr("自动折行", "Word Wrap")
	if doc.wrap {
		wrap = d.tr("取消自动折行", "Disable Word Wrap")
	}
	tree := d.tr("隐藏文件树", "Hide File Tree")
	if p.hidden {
		tree = d.tr("显示文件树", "Show File Tree")
	}
	items := []contextAction{
		item("save", d.tr("保存", "Save"), mod+"S", !p.busy, p.save),
		{},
		item("cut", d.tr("剪切", "Cut"), mod+"X", writable && ed.Len() > 0, func() { doc.copyText(g, true) }),
		item("copy", d.tr("复制", "Copy"), mod+"C", ed.Len() > 0, func() { doc.copyText(g, false) }),
		item("paste", d.tr("粘贴", "Paste"), mod+"V", writable, func() { g.Execute(clipboard.ReadCmd{Tag: ed}) }),
		item("select", d.tr("全选", "Select All"), mod+"A", ed.Len() > 0, func() { ed.SetCaret(ed.Len(), 0) }),
		{},
		item("find", d.tr("查找", "Find"), mod+"F", true, func() { doc.find.start(g, ed, "find") }),
		item("replace", d.tr("替换", "Replace"), mod+"H", writable, func() { doc.find.start(g, ed, "replace") }),
		item("goto", d.tr("跳转到行", "Go to Line"), mod+"G", true, func() { doc.find.start(g, ed, "goto") }),
		{},
		item("wrap", wrap, alt+"Z", true, doc.toggleWrap),
	}
	if doc.language == "Go" || doc.language == "JSON" {
		items = append(items, item("format", d.tr("格式化文档", "Format Document"), shift+alt+"F", writable, p.format))
	}
	items = append(items, item("tree", tree, "", true, func() { p.hidden = !p.hidden }))
	m.draw(g, d, items)
	if !m.visible && g.Enabled() {
		g.Execute(key.FocusCmd{Tag: ed})
	}
}

// Match gvcode's Ctrl/Cmd+C and X behavior when the selection is empty.
func (doc *codeDocument) copyText(g C, cut bool) {
	ed := doc.ed
	text := ed.SelectedText()
	line := text == ""
	if line {
		data, _, _ := ed.TextView().SelectedLineText(nil)
		text = string(data)
		if text == "" {
			return
		}
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
	}
	if runtime.GOOS == "windows" {
		text = gvcode.ToCRLF(text)
	}
	g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	if cut && !ed.ReadOnly() {
		if line {
			ed.DeleteLine()
		} else {
			ed.Delete(1)
		}
		doc.changed()
	}
}

package pages

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

var folderActionsIcon = navIcon(icons.NavigationMoreHoriz)

// Click targets belong to one list response or registration. A queued click
// cannot follow the same ID into a refreshed list or a different workspace.
type itemMenu struct {
	actions   []itemAction
	more, pin widget.Clickable
	prompt    *itemPrompt
}

type itemPrompt struct {
	action         *itemAction
	editor         widget.Editor
	focus          bool
	confirmation   layout.List
	cancel, submit widget.Clickable
}

func (entry *folderEntry) key(w *workspaceSession) string {
	return "folder-entry:" + entry.owner + ":" + entry.id + ":" + folderKey(w.endpoint, w.path)
}

func (d *Desktop) folderEntryRows(rows []W, w *workspaceSession) []W {
	children := make(map[*folderEntry][]*folderEntry)
	for _, entry := range w.folders.entries {
		if entry.kind == "item" {
			children[entry.parent] = append(children[entry.parent], entry)
		}
	}
	var appendChildren func(*folderEntry, int)
	appendChildren = func(parent *folderEntry, depth int) {
		for _, entry := range children[parent] {
			content := d.folderEntryRow(w, entry, depth, len(children[entry]) > 0)
			rows = d.itemRows(rows, w, entry.sidebarItem(w), content)
			if entry.expanded {
				appendChildren(entry, depth+1)
			}
		}
	}
	appendChildren(nil, 0)
	return rows
}

func (d *Desktop) folderEntryRow(w *workspaceSession, entry *folderEntry, depth int, hasChildren bool) W {
	active := d.eventsFor(w).active.registered == entry
	colors := d.listColors(active, false)
	title := entry.title
	if depth == 0 {
		title += " · " + entry.owner
	}
	icon := collapseIcon
	if entry.expanded {
		icon = downIcon
	}
	key := entry.key(w)
	toggle := func() { entry.expanded = !entry.expanded }
	label := func(c listText) W {
		fg := c.normal
		if active {
			fg = c.accent
		}
		return inset(5, 7, d.singleLine(title, fg))
	}
	left := unit.Dp(19 + 12*min(depth, 5))
	var content W
	if entry.method == "" && !hasChildren {
		delete(d.buttons, "layout:"+key)
		left += 16
		content = label(colors)
	} else if entry.method == "" {
		content = d.navControl(key, d.tr("展开或折叠 ", "Toggle ")+title, entry.expanded, func(hot bool) W {
			c := d.listColors(active, hot)
			group := row(0, fixed(glyph(icon, 16, c.muted)), grow(label(c)))
			if hot {
				return box(d.color("list.hoverBackground", d.colors.hover()), 7, group)
			}
			return group
		}, toggle)
	} else {
		content = d.listButton(key, title, active, label, func() { d.activateFolderEntry(w, entry) })
		if hasChildren {
			fold := d.navButton("toggle:"+key, d.tr("展开或折叠 ", "Toggle ")+title, entry.expanded,
				inset(0, 7, glyph(icon, 16, colors.muted)), toggle)
			content = row(0, fixed(fold), grow(content))
		} else {
			left += 16
		}
		if active {
			content = box(d.color("list.activeSelectionBackground", d.colors.Selection), 6, content)
		}
	}
	return func(g C) D {
		dim := layout.Inset{Left: left, Bottom: 1}.Layout(g, content)
		stroke := d.color("tree.indentGuidesStroke", d.color("sideBar.border", d.colors.Border))
		for i := 0; i <= min(depth, 5); i++ {
			x := g.Dp(unit.Dp(10 + 12*i))
			paint.FillShape(g.Ops, stroke, clip.Rect(image.Rect(x, 0, x+1, dim.Size.Y)).Op())
		}
		return dim
	}
}

func (entry *folderEntry) sidebarItem(w *workspaceSession) sidebarItem {
	return sidebarItem{Plugin: entry.owner, ID: entry.id, Title: entry.title, Folder: w.path, registered: entry, menu: entry.menu}
}

func (d *Desktop) itemActionTitle(item sidebarItem, a *itemAction) string {
	if item.Plugin == "acp" && item.registered == nil {
		switch {
		case a.id == "pin" && a.title == "置顶":
			return d.tr("置顶", "Pin")
		case a.id == "unpin" && a.title == "取消置顶":
			return d.tr("取消置顶", "Unpin")
		case a.id == "rename" && a.title == "重命名":
			return d.tr("重命名", "Rename")
		case a.id == "archive" && a.title == "归档":
			return d.tr("归档", "Archive")
		case a.id == "fork" && a.title == "创建分支":
			return d.tr("创建分支", "Fork Conversation")
		case a.id == "delete" && a.title == "删除":
			return d.tr("删除", "Delete")
		}
	}
	return a.title
}

func (d *Desktop) itemControl(b *widget.Clickable, title string, click func()) W {
	return d.navClickable(b, title, false, func(hot bool) W {
		bg := d.color("menu.background", d.colors.Surface)
		if hot {
			bg = d.color("menu.selectionBackground", d.colors.Selection)
		}
		return box(bg, 6, inset(5, 7, d.singleLine(title, d.listColors(false, hot).normal)))
	}, click)
}

func (d *Desktop) itemForm(w *workspaceSession, item sidebarItem, p *itemPrompt) W {
	return func(g C) D {
		a := p.action
		finish := func(submit bool) {
			if item.menu.prompt != p {
				return
			}
			item.menu.prompt = nil
			if submit {
				d.runItemAction(w, item, a, p.editor.Text())
			}
			d.invalidate()
		}
		title := d.itemActionTitle(item, a)
		fields := []layout.FlexChild{fixed(d.singleLine(title+" · "+d.sidebarItemTitle(item), d.colors.Text))}
		var focus any = &p.cancel
		if a.input != nil {
			focus = &p.editor
			for ev, ok := p.editor.Update(g); ok; ev, ok = p.editor.Update(g) {
				if _, submit := ev.(widget.SubmitEvent); submit && a.confirm == "" {
					finish(true)
				}
			}
			fields = append(fields, fixed(d.field(&p.editor, title)))
		}
		if a.confirm != "" {
			fields = append(fields, fixed(func(c C) D {
				c.Constraints.Max.Y = min(c.Constraints.Max.Y, g.Constraints.Max.Y/3)
				p.confirmation.Axis = layout.Vertical
				return p.confirmation.Layout(c, 1, func(c C, _ int) D { return d.label(a.confirm, 13, d.colors.Text, false)(c) })
			}))
		}
		if ev, ok := g.Event(key.Filter{Focus: &p.editor, Name: key.NameEscape}, key.Filter{Focus: &p.cancel, Name: key.NameEscape}, key.Filter{Focus: &p.submit, Name: key.NameEscape}); ok && ev.(key.Event).State == key.Press {
			finish(false)
		}
		cancel := d.itemControl(&p.cancel, d.tr("取消", "Cancel"), func() { finish(false) })
		submit := d.itemControl(&p.submit, d.tr("确认", "Confirm"), func() { finish(true) })
		fields = append(fields, fixed(row(4, grow(cancel), grow(submit))))
		dims := col(5, fields...)(g)
		if p.focus && item.menu.prompt == p {
			g.Execute(key.FocusCmd{Tag: focus})
			p.focus = false
		}
		return dims
	}
}

func (d *Desktop) activateFolderEntry(w *workspaceSession, entry *folderEntry) {
	if entry.source == nil || entry.method == "" || w.ctx.Err() != nil || d.sessionFor(w.client, w.path) != w || w.folders.find(entry.owner, entry.id) != entry {
		return
	}
	sources := w.uiSources.Load()
	if sources == nil || (*sources)[entry.owner] != entry.source {
		return
	}
	d.focusSession(w)
	if d.active != w {
		return
	}
	item := entry.sidebarItem(w)
	d.runSidebar(item, w.bind(d.events.ctx), entry.method, entry.kind, w.path)
}

package pages

import (
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

var (
	workspaceCopy    = navIcon(icons.ContentContentCopy)
	workspaceAdd     = navIcon(icons.ContentAdd)
	workspaceEdit    = navIcon(icons.EditorModeEdit)
	workspaceArchive = navIcon(icons.ContentArchive)
	workspaceFork    = navIcon(icons.CommunicationCallSplit)
	workspaceDelete  = navIcon(icons.ActionDelete)
	workspacePin     = navIcon(icons.ActionBookmark)
	workspaceUnpin   = navIcon(icons.ActionBookmarkBorder)
)

// The anchor belongs to a particular list response or workspace. Only a row
// that is still visible may supply commands for this frame.
type workspaceMenu struct {
	popup         contextMenu
	trigger       *widget.Clickable
	owner, active *workspaceSession
	index         int
	offset        image.Point
	pointerAt     *image.Point
	actions       []contextAction
	item          *itemMenu
	form          W
}

func (m *workspaceMenu) dismiss(d *Desktop) {
	if m.trigger == nil {
		return
	}
	for _, a := range m.actions {
		if a.id != "" {
			delete(d.buttons, a.id)
		}
	}
	if m.item != nil {
		m.item.prompt = nil
	}
	*m = workspaceMenu{}
}

type workspacePress struct{ trigger *widget.Clickable }

func (d *Desktop) menuRow(w *workspaceSession, trigger *widget.Clickable, title string, item *sidebarItem, content W, actions func(C) []contextAction) W {
	return func(g C) D {
		m := &d.tree.menu
		open := m.trigger == trigger && m.owner == w
		tag := workspacePress{trigger}
		for {
			ev, ok := g.Event(pointer.Filter{Target: tag, Kinds: pointer.Enter | pointer.Leave})
			if !ok {
				break
			}
			if e, ok := ev.(pointer.Event); ok {
				if e.Kind == pointer.Enter {
					d.tree.hovered = trigger
				} else if d.tree.hovered == trigger {
					d.tree.hovered = nil
				}
			}
		}
		active := open || d.tree.hovered == trigger || g.Focused(trigger)
		clicked := false
		more := d.navClickable(trigger, d.tr("更多操作 ", "More actions for ")+title, open, func(hot bool) W {
			tint := d.listColors(false, hot).muted
			if open || hot {
				tint = d.colors.Accent
			}
			if !active && !hot {
				return layout.Spacer{Width: 20, Height: 20}.Layout
			}
			icon := inset(2, 2, glyph(folderActionsIcon, 16, tint))
			if hot || open {
				return box(d.color("toolbar.hoverBackground", d.colors.hover()), 6, icon)
			}
			return icon
		}, func() { clicked = true })
		cells := []layout.FlexChild{grow(content)}
		if item != nil && item.chatRecord() {
			_, stamp, _ := item.chatLabel()
			if active && item.menu != nil {
				for i := range item.menu.actions {
					a := &item.menu.actions[i]
					if (a.id == "pin" || a.id == "unpin") && a.confirm == "" && a.input == nil {
						icon := workspacePin
						if a.id == "pin" {
							icon = workspaceUnpin
						}
						button := d.navClickable(&item.menu.pin, d.itemActionTitle(*item, a), false, func(hot bool) W {
							return inset(3, 3, glyph(icon, 14, d.listColors(false, hot).muted))
						}, func() { d.runItemAction(w, *item, a, "") })
						cells = append(cells, fixed(button))
						break
					}
				}
			} else if !active && stamp != "" && g.Constraints.Max.X > g.Sp(134) {
				more = d.navClickable(trigger, d.tr("更多操作 ", "More actions for ")+title, false, func(bool) W { return inset(5, 1, d.label(stamp, 11, d.colors.Muted, false)) }, func() { clicked = true })
			}
		}
		cells = append(cells, fixed(more))
		line := row(0, cells...)
		if item != nil && item.Active {
			line = box(d.color("list.activeSelectionBackground", d.colors.Selection), 5, line)
			if item.chatRecord() {
				selected := line
				edge := d.color("list.focusOutline", d.color("focusBorder", d.colors.shade(0xe6b25b, d.colors.Accent)))
				line = func(g C) D { return widget.Border{Width: 1, CornerRadius: 5, Color: edge}.Layout(g, selected) }
			}
		} else if active || item == nil && w != nil && w == d.active && !d.tree.expanded[folderKey(w.endpoint, w.path)] {
			line = box(d.color("list.hoverBackground", d.colors.hover()), 5, line)
		}
		var dim D
		if item == nil && w != nil {
			g.Constraints.Min.Y = max(g.Dp(26), g.Sp(23)) + g.Dp(6)
			g.Constraints.Max.Y = g.Constraints.Min.Y
			dim = layout.Inset{Top: 6}.Layout(g, line)
		} else {
			dim = line(g)
		}
		at, right := secondaryPress(g, tag, dim.Size)
		if g.Enabled() && (clicked || right) {
			m.dismiss(d)
			if right || !open {
				if !right {
					at = image.Pt(dim.Size.X, dim.Size.Y+g.Dp(4))
				}
				m.trigger, m.owner, m.active, m.offset = trigger, w, d.active, at
				m.popup.openAt(g, at)
			}
		}
		if m.trigger == trigger && m.owner == w {
			m.index = d.tree.drawing
			if m.popup.visible {
				next := actions(g)
				// A provider may finish loading while the keyboard menu is open.
				if i := m.popup.cursor; i >= 0 && (i >= len(next) || next[i].id != m.actions[i].id) {
					m.popup.cursor = -1
				}
				m.actions = next
			}
		}
		return dim
	}
}

func (m *workspaceMenu) draw(g C, d *Desktop) {
	if m.trigger == nil {
		return
	}
	pos := d.tree.folders.Position
	if !g.Enabled() || d.active != m.active || d.settings || d.tree.closing != nil || m.index < pos.First || m.index >= pos.First+pos.Count || (m.owner != nil && (m.owner.ctx.Err() != nil || d.sessionChanging(m.owner))) {
		m.dismiss(d)
		return
	}
	// Gio measures rows in either direction. Use the final scroll position, not
	// the order of callbacks, to locate the pointer or keyboard button.
	at := m.offset
	at.Y -= pos.Offset
	for _, h := range d.tree.heights[pos.First:m.index] {
		at.Y += h
	}
	width := min(g.Constraints.Max.X, max(g.Dp(184), g.Sp(176))+2*g.Dp(4))
	if m.pointerAt != nil {
		at = *m.pointerAt
	} else {
		at.X -= width - g.Dp(4)
	}
	if m.item != nil {
		m.drawPrompt(g, d, at)
	} else {
		x := max(0, min(at.X-g.Dp(4), g.Constraints.Max.X-width))
		g.Constraints.Max.X = width
		offset := op.Offset(image.Pt(x, 0)).Push(g.Ops)
		m.popup.pos = at.Sub(image.Pt(x, 0))
		if m.pointerAt != nil {
			m.popup.pos.Y += g.Dp(2)
		}
		m.popup.draw(g, d, m.actions)
		offset.Pop()
		m.popup.pos = at
	}
	if m.trigger != nil && !m.popup.visible && (m.item == nil || m.item.prompt == nil) {
		if d.active == m.active && d.tree.closing == nil {
			g.Execute(key.FocusCmd{Tag: m.trigger})
		}
		m.dismiss(d)
	}
}

func (m *workspaceMenu) drawPrompt(g C, d *Desktop, at image.Point) {
	p := m.item.prompt
	if p == nil {
		return
	}
	for {
		ev, ok := g.Event(pointer.Filter{Target: p, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press {
			m.dismiss(d)
			d.invalidate()
			return
		}
	}
	record := op.Record(g.Ops)
	shield := clip.Rect(image.Rect(-1e6, -1e6, 1e6, 1e6)).Push(g.Ops)
	event.Op(g.Ops, p)
	shield.Pop()
	bounds := g.Constraints.Max
	g.Constraints.Min = image.Pt(min(bounds.X, g.Dp(300)), 0)
	g.Constraints.Max.X = g.Constraints.Min.X
	measure := op.Record(g.Ops)
	border := widget.Border{Color: d.color("menu.border", d.colors.Border), Width: 1, CornerRadius: 10}
	dim := border.Layout(g, box(d.color("menu.background", d.colors.Surface), 10, inset(10, 10, m.form)))
	form := measure.Stop()
	at.X = max(0, min(at.X, bounds.X-dim.Size.X))
	at.Y = max(0, min(at.Y, bounds.Y-dim.Size.Y))
	offset := op.Offset(at).Push(g.Ops)
	region := clip.Rect{Max: dim.Size}.Push(g.Ops)
	event.Op(g.Ops, &p.focus)
	form.Add(g.Ops)
	region.Pop()
	offset.Pop()
	op.Defer(g.Ops, record.Stop())
}

func (d *Desktop) copyWorkspacePath(g C, key, dir string) contextAction {
	return contextAction{id: "layout:copy-path:" + key, title: d.tr("复制路径", "Copy Path"), icon: workspaceCopy, run: func() {
		g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(dir))})
	}}
}

func (item sidebarItem) chatRecord() bool {
	return item.registered == nil && item.Folder != "" && item.Plugin == "acp" && item.ID != "" && item.ID != "new" && item.ID != "history"
}

func (m *itemMenu) rename() *itemAction {
	if m != nil {
		for i := range m.actions {
			a := &m.actions[i]
			if a.id == "rename" && a.input != nil {
				return a
			}
		}
	}
	return nil
}

// ACP includes the undecorated title in the rename action. Never strip a
// user-entered date or pin prefix from that title.
func (item sidebarItem) chatLabel() (title, stamp string, pinned bool) {
	title = item.Title
	if a := item.menu.rename(); a != nil {
		title = *a.input
		pinned = slices.ContainsFunc(item.menu.actions, func(a itemAction) bool { return a.id == "unpin" })
		raw := item.Title
		if pinned {
			raw = strings.TrimPrefix(raw, "[置顶] ")
		}
		if date, ok := strings.CutPrefix(raw, title+" · "); ok {
			if _, err := time.Parse("01/02 15:04", date); err == nil {
				stamp = date[:5]
				if date[:5] == time.Now().Format("01/02") {
					stamp = date[6:]
				}
			}
		}
	}
	return
}

func (d *Desktop) startItemPrompt(g C, w *workspaceSession, item sidebarItem, a *itemAction) {
	m := &d.tree.menu
	if m.trigger != &item.menu.more {
		m.dismiss(d)
		m.trigger, m.owner, m.active = &item.menu.more, w, d.active
		m.offset = image.Pt(g.Constraints.Max.X, g.Constraints.Min.Y+g.Dp(4))
	}
	p := &itemPrompt{action: a, focus: true}
	if a.input != nil {
		p.editor.SingleLine, p.editor.Submit = true, true
		p.editor.SetText(*a.input)
		p.editor.SetCaret(p.editor.Len(), 0)
	}
	item.menu.prompt = p
	m.item, m.form = item.menu, d.itemForm(w, item, p)
}

func (item sidebarItem) newChatAction() bool {
	return item.registered == nil && item.Plugin == "acp" && item.ID == "new"
}

func localFolderCommand(dir string) (*exec.Cmd, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !filepath.IsAbs(dir) {
		return nil, os.ErrInvalid
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/open", dir), nil
	case "windows":
		return exec.Command("explorer.exe", dir), nil
	default:
		return exec.Command("xdg-open", dir), nil
	}
}

func (d *Desktop) workspaceActions(g C, w *workspaceSession, key, dir string) []contextAction {
	var actions []contextAction
	var children []sidebarItem
	if w != nil {
		children = d.sessionItems(w)
	} else {
		children = d.folderItems(dir)
	}
	for _, item := range children {
		if item.newChatAction() && !item.Disabled {
			actions = append(actions, contextAction{
				id: "layout:new-chat:" + key, title: d.sidebarItemTitle(item), icon: workspaceAdd,
				pluginIcon: d.pluginIcon(w, item.Plugin),
				run: func() {
					d.tree.expanded[key] = true
					if w != nil {
						d.activateSessionItem(w, item)
					} else {
						d.activateSidebar(item)
					}
				},
			})
			break
		}
	}
	if w != nil {
		for _, entry := range w.folders.entries {
			if entry.kind == "action" {
				actions = append(actions, contextAction{
					id: "layout:" + entry.key(w), title: entry.title + " · " + entry.owner,
					icon: toolIcons["apla.plugins"], pluginIcon: d.pluginIcon(w, entry.owner),
					run: func() { d.activateFolderEntry(w, entry) },
				})
			}
		}
	}
	if len(actions) > 0 {
		actions = append(actions, contextAction{})
	}
	endpoint := d.endpoint
	if w != nil {
		endpoint = w.endpoint
	}
	if endpoint == "本机" && filepath.IsAbs(dir) && !strings.HasPrefix(filepath.ToSlash(dir), "//") {
		title := d.tr("在文件管理器中打开", "Open in File Manager")
		switch runtime.GOOS {
		case "darwin":
			title = d.tr("在访达中打开", "Open in Finder")
		case "windows":
			title = d.tr("在资源管理器中打开", "Open in File Explorer")
		}
		actions = append(actions, contextAction{id: "layout:reveal:" + key, title: title, icon: folderIcon, run: func() {
			cmd, err := localFolderCommand(dir)
			if err == nil {
				err = cmd.Start()
			}
			if err != nil {
				d.notify(d.tr("无法打开文件夹 ", "Could not open folder ")+err.Error(), true)
				return
			}
			go cmd.Wait()
		}})
	}
	fold, icon := d.tr("展开文件夹", "Expand Folder"), collapseIcon
	if d.tree.expanded[key] {
		fold, icon = d.tr("折叠文件夹", "Collapse Folder"), downIcon
	}
	actions = append(actions, contextAction{id: "layout:menu-fold:" + key, title: fold, icon: icon, run: func() { d.tree.expanded[key] = !d.tree.expanded[key] }}, d.copyWorkspacePath(g, key, dir))
	if w != nil {
		refresh := func() {
			state := d.eventsFor(w)
			for _, provider := range state.providers {
				state.refreshItems(w.path, provider)
			}
			d.sessionItems(w)
		}
		closeFolder := func() { d.requestWorkspaceClose(w) }
		if d.busy {
			closeFolder = nil
		}
		actions = append(actions,
			contextAction{id: "layout:refresh:" + key, title: d.tr("刷新子项", "Refresh Items"), icon: refreshIcon, run: refresh},
			contextAction{},
			contextAction{id: "layout:close:" + key, title: d.tr("关闭工作区", "Close Workspace"), icon: closeIcon, danger: true, run: closeFolder},
		)
	}
	return actions
}

func (d *Desktop) itemRows(rows []W, w *workspaceSession, item sidebarItem, content W) []W {
	if item.Disabled || item.Plugin == "" {
		return append(rows, content)
	}
	var more *widget.Clickable
	if item.menu != nil {
		more = &item.menu.more
	} else {
		endpoint := d.endpoint
		if w != nil {
			endpoint = w.endpoint
		}
		id := "layout:child-more:" + strconv.Quote(item.Plugin) + ":" + strconv.Quote(item.ID) + ":" + folderKey(endpoint, item.Folder)
		if item.registered != nil {
			id = "layout:more:" + item.registered.key(w)
		}
		more = d.button(id)
	}
	title := d.sidebarItemTitle(item)
	wrapped := d.menuRow(w, more, title, &item, content, func(g C) []contextAction {
		var items []contextAction
		if !item.chatRecord() && (item.registered == nil || item.registered.method != "") {
			items = append(items, contextAction{id: "layout:menu-open-item", title: d.tr("打开", "Open"), icon: folderIcon, run: func() {
				if item.registered != nil {
					d.activateFolderEntry(w, item.registered)
				} else if w != nil {
					d.activateSessionItem(w, item)
				} else {
					d.activateSidebar(item)
				}
			}})
		}
		text := title
		copyTitle := d.tr("复制名称", "Copy Name")
		if item.chatRecord() {
			copyTitle = d.tr("复制标题", "Copy Title")
			text, _, _ = item.chatLabel()
			items = append(items, contextAction{id: "layout:menu-copy-session", title: d.tr("复制会话 ID", "Copy Session ID"), icon: workspaceCopy, run: func() {
				g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(item.ID))})
			}})
		}
		items = append(items, contextAction{id: "layout:menu-copy-title", title: copyTitle, icon: workspaceCopy, run: func() {
			g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
		}})
		if item.menu == nil {
			return items
		}
		if !item.chatRecord() {
			items = append(items, contextAction{})
		}
		for i := range item.menu.actions {
			a := &item.menu.actions[i]
			icon := toolIcons["apla.plugins"]
			switch a.id {
			case "pin":
				icon = workspacePin
			case "unpin":
				icon = workspaceUnpin
			case "archive":
				icon = workspaceArchive
			case "fork":
				icon = workspaceFork
			case "delete":
				icon = workspaceDelete
			case "edit", "rename":
				icon = workspaceEdit
			}
			items = append(items, contextAction{id: "layout:item-action:" + a.id, title: d.itemActionTitle(item, a), icon: icon, danger: a.id == "delete", run: func() {
				if a.input == nil && a.confirm == "" {
					d.runItemAction(w, item, a, "")
					return
				}
				d.startItemPrompt(g, w, item, a)
			}})
		}
		if item.chatRecord() {
			rank := func(id string) int {
				switch id {
				case "layout:item-action:rename":
					return 0
				case "layout:menu-copy-session", "layout:menu-copy-title":
					return 2
				case "layout:item-action:delete":
					return 3
				}
				return 1
			}
			slices.SortStableFunc(items, func(a, b contextAction) int { return rank(a.id) - rank(b.id) })
		}
		return items
	})
	return append(rows, wrapped)
}

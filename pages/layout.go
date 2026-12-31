package pages

import (
	"image"
	"image/color"
	"strconv"
	"time"

	"aplaresearch/internal/link"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

func LayoutPlugin() Page {
	var splitter paneSplitter
	return Page{ID: "apla.layout", Title: "布局", Description: "插件入口、工作区目录树与三栏布局。", Draw: func(g C, d *Desktop) D {
		if d.pruneBackground() {
			// A worker can exit without another event from its hidden page.
			g.Execute(op.InvalidateCmd{At: g.Now.Add(2 * time.Second)})
		}
		right := d.uiItems(UIRight)
		hasRight := len(right) != 0
		if d.prefs.HideLeft && d.prefs.HideCenter && (d.prefs.HideRight || !hasRight) {
			d.prefs.HideCenter = false
		}
		var panes [3]W
		if d.prefs.HideLeft {
			d.tree.menu.dismiss(d)
			d.tree.filter.menu.close()
		} else {
			panes[0] = box(d.color("sideBar.background", d.colors.Background), 0, d.leftPane)
		}
		if !d.prefs.HideCenter {
			panes[1] = d.workbenchPane(UITab, d.openTabs())
		}
		if !d.prefs.HideRight && hasRight {
			panes[2] = d.workbenchPane(UIRight, right)
		}
		body := func(g C) D { return splitter.layout(g, d, panes) }
		rows := []layout.FlexChild{}
		if d.prefs.HideCenter {
			rows = append(rows, fixed(func(g C) D {
				return d.workspaceHeader(g, inset(8, 5, d.singleLine(d.workspaceName(), d.colors.Muted)), nil)
			}))
		}
		rows = append(rows, grow(body))
		if panels := d.uiItems(UIBottom); len(panels) != 0 {
			rows = append(rows, fixed(d.bottomArea(panels)))
		}
		if status := d.uiItems(UIStatus); len(status) != 0 {
			bar := d.uiStrip(&d.uiBars.status, status, "")
			rows = append(rows, fixed(box(d.color("statusBar.background", d.colors.Background), 6, bar)))
		}
		workbench := inset(8, 0, col(5, rows...))
		w := d.tree.closing
		if w == nil {
			return workbench(g)
		}
		if d.sessionFor(w.client, w.path) != w {
			d.tree.closing = nil
			return workbench(g)
		}
		return layout.Stack{}.Layout(g, layout.Stacked(func(c C) D {
			c.Constraints = g.Constraints
			return workbench(c.Disabled())
		}), layout.Expanded(func(c C) D {
			return d.confirmWorkspaceClose(c, w)
		}))
	}}
}

func (d *Desktop) workbenchPane(region UIRegion, entries []*uiEntry) W {
	pane := d.uiPane(region, entries)
	bg := d.color("editor.background", d.colors.Surface)
	if region == UIRight {
		bg = d.color("panel.background", d.colors.Surface)
	}
	border := widget.Border{Width: 1, CornerRadius: 16, Color: d.color("panel.border", d.colors.Border)}
	return inset(0, 8, func(g C) D {
		return border.Layout(g, func(g C) D {
			defer clip.UniformRRect(image.Rectangle{Max: g.Constraints.Max}, g.Dp(16)).Push(g.Ops).Pop()
			fill(g, bg, 0)
			return pane(g)
		})
	})
}

func (d *Desktop) revealWorkspace() {
	if d.prefs.HideCenter {
		d.prefs.HideCenter = false
		d.savePrefs()
	}
	d.show("apla.workspace")
}

func toolPane(d *Desktop, region UIRegion, draw func(C, *Desktop) D) W {
	bg := d.color("editor.background", d.colors.Surface)
	if region != UITab {
		bg = d.color("panel.background", d.colors.Surface)
	}
	return box(bg, 0, func(g C) D {
		pad := unit.Dp(18)
		if g.Constraints.Max.X < g.Dp(450) {
			pad = 12
		}
		return inset(pad, 16, func(g C) D { return draw(g, d) })(g)
	})
}

func navIcon(data []byte) *widget.Icon {
	icon, err := widget.NewIcon(data)
	if err != nil {
		panic(err)
	}
	return icon
}

var toolIcons = map[string]*widget.Icon{
	"apla.workspace":    navIcon(icons.FileFolderOpen),
	"apla.plugins":      navIcon(icons.ActionExtension),
	"apla.connection":   navIcon(icons.ContentLink),
	"apla.notification": navIcon(icons.SocialNotificationsNone),
	"apla.settings":     navIcon(icons.ActionSettings),
	"apla.appearance":   navIcon(icons.ImagePalette),
}
var (
	closeIcon     = navIcon(icons.NavigationClose)
	historyIcon   = navIcon(icons.ActionHistory)
	removeIcon    = navIcon(icons.ContentRemoveCircleOutline)
	addFolderIcon = navIcon(icons.FileCreateNewFolder)
	refreshIcon   = navIcon(icons.NavigationRefresh)
	downIcon      = navIcon(icons.NavigationExpandMore)
	folderIcon    = navIcon(icons.FileFolder)
	expandIcon    = navIcon(icons.NavigationChevronLeft)
	collapseIcon  = navIcon(icons.NavigationChevronRight)
	hostIcon      = navIcon(icons.HardwareDesktopMac)
	messageIcon   = navIcon(icons.CommunicationChatBubbleOutline)
)

func glyph(icon *widget.Icon, size unit.Dp, fg color.NRGBA) W {
	return func(g C) D {
		g.Constraints.Min.X = min(g.Dp(size), g.Constraints.Max.X)
		return icon.Layout(g, fg)
	}
}

func (d *Desktop) singleLine(s string, fg color.NRGBA) W {
	return func(g C) D {
		l := material.Label(d.Theme, 13, s)
		l.Color = fg
		l.MaxLines = 1
		l.Font = d.textFont(l.Font)
		return l.Layout(g)
	}
}

// Navigation controls use quiet hover feedback and a single clickable hit area.
func (d *Desktop) navButton(id, title string, selected bool, child W, activate func()) W {
	return d.navControl(id, title, selected, func(hot bool) W {
		if hot {
			return box(d.color("toolbar.hoverBackground", d.colors.hover()), 7, child)
		}
		return child
	}, activate)
}

type listText struct {
	normal, muted, accent color.NRGBA
}

// Selection and hover colors apply to the whole row, including secondary labels.
func (d *Desktop) listColors(selected, hot bool) listText {
	key := "sideBar.foreground"
	if hot {
		key = "list.hoverForeground"
	} else if selected {
		key = "list.activeSelectionForeground"
	}
	return listText{d.color(key, d.colors.Text), d.color(key, d.colors.Muted), d.color(key, d.colors.Accent)}
}

func (d *Desktop) listButton(id, title string, selected bool, child func(listText) W, activate func()) W {
	return d.navControl(id, title, selected, func(hot bool) W {
		content := child(d.listColors(selected, hot && !selected))
		if hot && !selected {
			return box(d.color("list.hoverBackground", d.colors.hover()), 5, content)
		}
		return content
	}, activate)
}

func (d *Desktop) navControl(id, title string, selected bool, content func(hot bool) W, activate func()) W {
	return func(g C) D {
		return d.navClickable(d.button("layout:"+id), title, selected, content, activate)(g)
	}
}

func (d *Desktop) navClickable(b *widget.Clickable, title string, selected bool, content func(hot bool) W, activate func()) W {
	return func(g C) D {
		if b.Clicked(g) {
			activate()
			d.invalidate()
		}
		return b.Layout(g, func(g C) D {
			semantic.Button.Add(g.Ops)
			semantic.DescriptionOp(title).Add(g.Ops)
			semantic.SelectedOp(selected).Add(g.Ops)
			pointer.CursorPointer.Add(g.Ops)
			return content(b.Hovered() || g.Focused(b))(g)
		})
	}
}

type treeState struct {
	entries, folders widget.List
	expanded         map[string]bool
	current          string
	closing          *workspaceSession
	menu             workspaceMenu
	filter           workspaceFilter
	hovered          *widget.Clickable
	heights          []int
	drawing          int
}

func (d *Desktop) leftPane(g C) D {
	entries := d.uiItems(UILeft)
	if len(entries) == 0 {
		return d.sidebar(g)
	}
	body := d.sidebar
	if e := findUI(entries, d.leftPanel); e != nil {
		body = func(g C) D { return e.drawPanel(g, d) }
	}
	workspace := d.navButton("left-workspace", d.tr("工作区", "Workspace"), d.leftPanel == "",
		inset(6, 5, glyph(toolIcons["apla.workspace"], 17, d.colors.Text)), func() {
			d.leftPanel = ""
			d.invalidate()
		})
	strip := row(2, fixed(workspace), grow(d.panelStrip(&d.uiBars.left, entries, d.leftPanel)))
	return col(2, fixed(strip), grow(body))(g)
}

func (d *Desktop) sidebar(g C) D {
	var parts []layout.FlexChild
	buttons, entries := d.sidebarButtons(), d.uiItems(UISidebar)
	if count := len(buttons) + len(entries); count > 0 {
		parts = append(parts, fixed(func(g C) D {
			g.Constraints.Max.Y /= 3
			d.tree.entries.Axis = layout.Vertical
			return d.themedList(&d.tree.entries).Layout(g, count, func(g C, i int) D {
				if i < len(buttons) {
					return d.pluginEntry(g, buttons[i], nil)
				}
				return d.uiButton(entries[i-len(buttons)], false)(g)
			})
		}))
	}
	fg := d.color("sideBar.foreground", d.colors.Text)
	muted := d.color("sideBar.foreground", d.colors.Muted)
	heading := row(0, grow(inset(6, 0, d.treeLabel(d.tr("工作区", "Workspace"), d.color("sideBarTitle.foreground", fg), true))),
		fixed(d.navButton("refresh", d.tr("刷新工作区子项", "Refresh workspace items"), false, inset(5, 6, glyph(refreshIcon, 16, muted)), d.refreshSidebar)),
		fixed(d.navButton("open", d.tr("打开文件夹", "Open folder"), false, inset(5, 6, glyph(toolIcons["apla.workspace"], 18, fg)), d.pickFilteredFolder)),
		fixed(d.navButton("new-workspace", d.tr("新建工作区", "New workspace"), false, inset(5, 6, glyph(addFolderIcon, 18, fg)), func() { d.pickFilteredWorkspace(true) })),
		fixed(d.navButton("open-remote", d.tr("选择文件夹所在的主机", "Choose host"), false, inset(4, 6, glyph(downIcon, 18, fg)), d.chooseWorkspaceTarget)))
	settings := []layout.FlexChild{fixed(glyph(toolIcons["apla.settings"], 17, fg)), grow(d.label(d.tr("设置", "Settings"), 14, fg, false))}
	if n := d.unread(); n > 0 {
		settings = append(settings, fixed(box(d.colors.Accent, 10, inset(6, 2, d.label(strconv.Itoa(n), 11, d.colors.OnAccent, true)))))
	}
	parts = append(parts, fixed(heading), fixed(d.workspaceFilterBar), grow(d.folderTree), fixed(inset(8, 3, d.rule)),
		fixed(d.navButton("apla.settings", d.tr("设置", "Settings"), false, inset(10, 9, row(9, settings...)), func() { d.show("apla.settings") })))
	return inset(3, 8, col(3, parts...))(g)
}

func folderKey(endpoint, dir string) string {
	return endpoint + "\x00" + dir
}

func (d *Desktop) treeLabel(text string, fg color.NRGBA, heading bool) W {
	return func(g C) D {
		label := material.Label(d.Theme, 12.5, text)
		label.Color, label.MaxLines = fg, 1
		if heading {
			label.Font.Weight = font.SemiBold
		}
		label.Font = d.textFont(label.Font)
		return label.Layout(g)
	}
}

func (d *Desktop) pluginEntry(g C, item sidebarItem, w *workspaceSession) D {
	title := d.sidebarItemTitle(item)
	prominent := item.Folder == "" && item.Icon != ""
	g.Constraints.Min.X = g.Constraints.Max.X
	label := func(c listText) W {
		fg := c.normal
		if item.Active && item.UpdatedAt == 0 {
			fg = c.accent
		}
		if item.Folder == "" {
			custom := d.pluginIcon(w, item.Plugin)
			if prominent {
				icon := d.pluginIcons.widget(custom, 17, glyph(itemGlyph(item.Icon), 17, fg))
				return inset(11, 8, row(8, fixed(icon), grow(d.treeLabel(title, fg, true))))
			}
			icon := d.pluginIcons.widget(custom, 16, glyph(toolIcons["apla.plugins"], 16, fg))
			return inset(8, 7, row(7, fixed(icon), grow(d.singleLine(title, fg))))
		}
		left := unit.Dp(28)
		text := d.treeLabel(title, fg, false)
		if item.Pinned {
			left = 8
			text = row(6, fixed(glyph(workspacePin, 14, c.muted)), grow(text))
		}
		return func(g C) D {
			return layout.Inset{Left: left, Right: 4}.Layout(g, func(g C) D {
				return layout.Center.Layout(g, func(g C) D { g.Constraints.Min.X = g.Constraints.Max.X; return text(g) })
			})
		}
	}
	kind, endpoint, dir := "entry:", d.endpoint, d.workspace
	if item.Folder != "" {
		kind, dir = "child:", item.Folder
		if w != nil {
			endpoint = w.endpoint
		}
	}
	var content W
	if !item.Disabled && (w != nil || !d.disconnected) {
		key := kind + strconv.Quote(item.Plugin) + ":" + strconv.Quote(item.ID) + ":" + folderKey(endpoint, dir)
		activate := func() {
			if w == nil {
				d.activateSidebar(item)
			} else {
				d.activateSessionItem(w, item)
			}
		}
		if item.doubleClick != nil {
			if click, ok := d.button("layout:" + key).Update(g); ok {
				if click.NumClicks == 2 {
					d.invokeItemAction(g, w, item, item.doubleClick)
				} else {
					activate()
				}
				d.invalidate()
			}
		}
		content = d.listButton(key, title, item.Active, label, activate)
	} else {
		disabled := d.color("disabledForeground", d.colors.Muted)
		content = label(listText{normal: disabled, accent: disabled})
	}
	if prominent {
		edge := d.color("button.border", d.colors.Border)
		bg := d.color("button.secondaryBackground", d.colors.Surface)
		if item.Active {
			edge = d.color("focusBorder", d.colors.Accent)
			bg = d.color("list.activeSelectionBackground", d.colors.Selection)
		}
		return widget.Border{Color: edge, Width: 1, CornerRadius: 9}.Layout(g, box(bg, 9, content))
	} else if item.Active && item.Folder == "" {
		content = box(d.color("list.activeSelectionBackground", d.colors.Surface), 8, content)
	}
	if item.Folder != "" {
		g.Constraints.Min.Y = max(g.Dp(22), g.Sp(19))
		g.Constraints.Max.Y = g.Constraints.Min.Y
	}
	return content(g)
}

func (d *Desktop) folderTree(g C) D {
	tree := &d.tree
	if tree.expanded == nil {
		tree.expanded = make(map[string]bool)
	}
	opened := d.openSessions()
	// A standalone workspace page can have a path without a session.
	if d.active == nil && d.workspace != "" {
		opened = append(opened, nil)
	}
	location := func(w *workspaceSession) (string, string) {
		if w == nil {
			return d.endpoint, d.workspace
		}
		return w.endpoint, w.path
	}
	seen := make(map[string]bool)
	hosts := make(map[string]bool)
	names := make(map[string]int)
	for _, w := range opened {
		endpoint, dir := location(w)
		seen[folderKey(endpoint, dir)] = true
		if !tree.filter.matches(endpoint) {
			continue
		}
		hosts[endpoint] = true
		names[folderName(endpoint, dir)]++
	}
	for key := range tree.expanded {
		if !seen[key] {
			delete(tree.expanded, key)
		}
	}
	historyHost, history := d.filteredHistory()
	var recent []string
	for _, dir := range history {
		key := folderKey(historyHost, dir)
		if dir != "" && !seen[key] {
			seen[key] = true
			names[folderName(historyHost, dir)]++
			recent = append(recent, dir)
		}
	}
	current := folderKey(d.endpoint, d.workspace)
	section := d.color("sideBarSectionHeader.foreground", d.color("sideBar.foreground", d.colors.Muted))
	var rows []W
	for _, w := range opened {
		endpoint, dir := location(w)
		if !hosts[endpoint] {
			continue
		}
		key := folderKey(endpoint, dir)
		if key == current && tree.current != current {
			tree.expanded[key] = true
			pos := tree.folders.Position
			if len(rows) < pos.First || len(rows) >= pos.First+pos.Count {
				tree.folders.ScrollTo(max(0, len(rows)-1))
			}
		}
		rows = append(rows, d.folderRow(w, endpoint, dir, names[folderName(endpoint, dir)] > 1))
		if w != nil && tree.expanded[key] {
			rows = d.backgroundRows(rows, w)
			if len(w.folders.entries) != 0 {
				rows = d.folderEntryRows(rows, w)
			}
		}
		if tree.expanded[key] {
			var items []sidebarItem
			if w == nil {
				items = d.folderItems(dir)
			} else {
				items = d.sessionItems(w)
			}
			for _, item := range items {
				if item.workspaceMenu {
					continue
				}
				rows = d.itemRows(rows, w, item, func(g C) D { return d.pluginEntry(g, item, w) })
			}
		}
	}
	for _, w := range d.allSessions() {
		if w.path != "" || !hosts[w.endpoint] {
			continue
		}
		e := d.eventsFor(w)
		running := d.sessionRunning(w)
		if running || w.output != "" || e.title != "" || e.text != "" {
			rows = append(rows, d.unboundSessionRow(w, running))
		}
	}
	if tree.filter.matches(d.endpoint) {
		tree.current = current
	}
	if len(hosts) == 0 {
		rows = append(rows, d.emptyWorkspaceFilter())
	}
	if len(recent) > 0 {
		rows = append(rows, inset(8, 6, col(6, fixed(d.rule), fixed(row(6, fixed(d.treeLabel(d.tr("最近使用", "Recent"), section, true)), grow(d.treeLabel(d.connectionLabel(historyHost), section, false)))))))
		for _, dir := range recent {
			rows = append(rows, d.recentRow(historyHost, dir, names[folderName(historyHost, dir)] > 1))
		}
	}
	tree.folders.Axis = layout.Vertical
	tree.menu.index = -1
	if len(tree.heights) < len(rows) {
		tree.heights = make([]int, len(rows))
	}
	view := d.themedList(&tree.folders)
	view.Track.MinorPadding, view.Indicator.MinorWidth = 1, 3
	dims := view.Layout(g, len(rows), func(g C, i int) D {
		tree.drawing = i
		g.Constraints.Min.X = g.Constraints.Max.X
		dim := rows[i](g)
		tree.heights[i] = dim.Size.Y
		return dim
	})
	if at, ok := secondaryPress(g, tree, dims.Size); ok && tree.menu.popup.visible {
		// A right click is already in viewport coordinates. Do not reconstruct
		// it from a row measured again after hover, scrolling or font changes.
		tree.menu.pointerAt = &at
	}
	tree.menu.draw(g, d)
	tree.filter.menu.draw(g, d, tree.filter.items)
	return dims
}

func (d *Desktop) backgroundRows(rows []W, w *workspaceSession) []W {
	var tasks []*uiEntry
	for _, e := range w.ui {
		if e.background {
			tasks = append(tasks, e)
		}
	}
	if len(tasks) == 0 {
		return rows
	}
	accent := d.listColors(false, false).accent
	heading := d.treeLabel(d.tr("后台任务", "Background tasks"), accent, true)
	count := d.treeLabel(strconv.Itoa(len(tasks)), accent, true)
	rows = append(rows, inset(14, 4, row(4, grow(heading), fixed(count))))
	for _, e := range tasks {
		key := folderKey(w.endpoint, w.path) + ":" + e.key
		current := func() bool {
			return e.background && d.sessionFor(w.client, w.path) == w && findUI(w.ui, e.key) == e
		}
		resume := d.listButton("resume:"+key, d.tr("恢复 ", "Reopen ")+e.label(), false, func(c listText) W {
			return inset(4, 4, row(4, fixed(glyph(collapseIcon, 15, c.muted)), grow(d.treeLabel(e.Title, c.normal, false))))
		}, func() {
			if current() {
				d.focusSession(w)
				if d.active == w {
					d.openUI(e)
				}
			}
		})
		end := d.navButton("end:"+key, d.tr("结束 ", "End ")+e.label(), false,
			inset(5, 4, d.treeLabel(d.tr("结束", "End"), d.colors.Danger, false)), func() {
				if current() {
					d.dismissUI(w, e)
				}
			})
		rows = append(rows, inset(6, 0, row(3, grow(resume), fixed(end))))
	}
	return rows
}

func (d *Desktop) folderRow(w *workspaceSession, endpoint, dir string, duplicate bool) W {
	key := folderKey(endpoint, dir)
	title := d.connectionLabel(endpoint) + " · " + dir
	active := w == d.active
	arrow, folder := collapseIcon, folderIcon
	if d.tree.expanded[key] {
		arrow, folder = downIcon, toolIcons["apla.workspace"]
	}
	muted := d.listColors(active, false).muted
	fold := d.navButton("fold:"+key, d.tr("展开或折叠 ", "Toggle ")+title, d.tree.expanded[key], inset(2, 4, glyph(arrow, 15, muted)), func() {
		d.tree.expanded[key] = !d.tree.expanded[key]
	})
	running := d.sessionRunning(w)
	if running {
		title += d.tr(" · 运行中", " · Running")
	}
	selectDir := d.navControl("folder:"+key, title, active, func(hot bool) W {
		c := d.listColors(active, hot)
		name := folderName(endpoint, dir)
		if endpoint != "本机" && d.tree.filter.endpoint == "" {
			name += " · " + d.connectionLabel(endpoint)
		}
		if duplicate {
			name += " · " + folderParent(endpoint, dir)
		}
		folderTint := c.muted
		if active {
			folderTint = c.accent
		}
		cells := []layout.FlexChild{fixed(glyph(folder, 16, folderTint)), grow(d.treeLabel(name, c.normal, true))}
		if running {
			cells = append(cells, fixed(glyph(refreshIcon, 13, c.accent)))
		}
		return inset(0, 3, row(4, cells...))
	}, func() {
		d.focusSession(w)
		if active {
			restore := d.events.active.Plugin != "" || d.picker.client != nil || d.picker.targets != nil || d.prefs.HideCenter
			d.returnToWorkspace()
			d.tree.expanded[key] = restore || !d.tree.expanded[key]
		} else if d.tool == "apla.workspace" {
			d.revealWorkspace()
		} else if e := d.uiEntry(d.tool); e != nil {
			d.openUI(e)
		}
	})
	content := row(2, fixed(fold), grow(selectDir))
	more := d.button("layout:folder-actions:" + key)
	return d.menuRow(w, more, title, nil, content, func(g C) []contextAction { return d.workspaceActions(g, w, key, dir) })
}

func (d *Desktop) unboundSessionRow(w *workspaceSession, running bool) W {
	active := d.active == w
	name := d.tr("插件任务（无目录）", "Plugin tasks (no folder)")
	title := name + " · " + d.connectionLabel(w.endpoint)
	if running {
		title += d.tr(" · 运行中", " · Running")
	}
	content := d.listButton("unbound:"+w.endpoint, title, active, func(c listText) W {
		labels := []layout.FlexChild{fixed(d.label(name, 13, c.normal, true)), fixed(d.label(d.connectionLabel(w.endpoint), 13, c.muted, false))}
		if running {
			labels = append(labels, fixed(d.label(d.tr("运行中", "Running"), 12, c.accent, true)))
		}
		return inset(8, 7, col(2, labels...))
	}, func() {
		d.focusSession(w)
		if d.active != w {
			return
		}
		if d.events.hidden.Plugin != "" {
			d.events.active, d.events.hidden = d.events.hidden, sidebarItem{}
		}
		if d.events.active.Plugin == "" && (w.rpcProgress != "" || w.output != "") {
			d.show("apla.plugins")
		} else {
			d.revealWorkspace()
		}
	})
	if active {
		content = box(d.color("list.activeSelectionBackground", d.colors.Selection), 8, content)
	}
	return content
}

func (d *Desktop) recentRow(endpoint, dir string, duplicate bool) W {
	key := folderKey(endpoint, dir)
	client := d.endpointClient(endpoint)
	open := func() {
		if client != nil && client == d.endpointClient(endpoint) && !d.busy && (client == d.client || d.activateEndpoint(endpoint)) {
			d.clearPicker()
			d.revealWorkspace()
			d.manage(link.Request{Op: "workspace.open", Path: dir})
		}
	}
	reopen := d.listButton("recent:"+key, d.tr("重新打开 ", "Reopen ")+dir, false, func(c listText) W {
		muted := c.muted
		name := d.singleLine(folderName(endpoint, dir), muted)
		if duplicate {
			name = col(2, fixed(name), fixed(d.singleLine(folderParent(endpoint, dir), muted)))
		}
		return inset(6, 8, row(6, fixed(glyph(historyIcon, 15, muted)), grow(name)))
	}, open)
	more := d.button("layout:recent-actions:" + key)
	return d.menuRow(nil, more, dir, nil, reopen, func(g C) []contextAction {
		e := d.connectionFor(client)
		forget := func() { d.startManagement(e.selected, link.Request{Op: "workspace.forget", Path: dir}, false) }
		if e == nil || client != d.endpointClient(endpoint) || d.busy || d.disconnected {
			open, forget = nil, nil
		}
		return []contextAction{
			{id: "layout:reopen:" + key, title: d.tr("重新打开", "Reopen"), icon: folderIcon, run: open},
			d.copyWorkspacePath(g, key, dir), {},
			{id: "layout:forget:" + key, title: d.tr("移出最近记录", "Remove from Recent"), icon: removeIcon, danger: true, run: forget},
		}
	})
}

// Each button depicts the same window with its corresponding column filled.
func (d *Desktop) paneIcon(index int, visible bool) W {
	return func(g C) D {
		fg := d.color("titleBar.activeForeground", d.colors.Muted)
		if visible {
			fg = d.colors.Accent
		}
		size := image.Pt(g.Dp(18), g.Dp(14))
		frame := clip.UniformRRect(image.Rectangle{Max: size}, g.Dp(3))
		paint.FillShape(g.Ops, fg, clip.Stroke{Path: frame.Path(g.Ops), Width: float32(g.Dp(1))}.Op())
		x := g.Dp(unit.Dp(2 + 5*index))
		bar := image.Rect(x, g.Dp(2), x+g.Dp(4), size.Y-g.Dp(2))
		paint.FillShape(g.Ops, fg, clip.UniformRRect(bar, g.Dp(1)).Op(g.Ops))
		return D{Size: size}
	}
}

func (d *Desktop) workspaceHeader(g C, tabs W, active *uiEntry) D {
	fg := d.color("titleBar.activeForeground", d.colors.Muted)
	parts := []layout.FlexChild{grow(tabs)}
	if (d.tool == "" || d.tool == "apla.workspace") && d.events.active.Plugin != "" && d.picker.client == nil && d.picker.targets == nil {
		parts = append(parts, fixed(d.navButton("workspace-back", d.tr("返回工作区", "Back to workspace"), false, inset(4, 5, glyph(expandIcon, 18, fg)), d.returnToWorkspace)))
	}
	if tools := d.uiItems(UIToolbar); len(tools) != 0 {
		strip := d.uiStrip(&d.uiBars.toolbar, tools, "")
		limit := g.Constraints.Max.X / 2
		if len(d.tabs) > 1 && !d.prefs.HideCenter {
			// Reserve room for the label, close button and overflow controls.
			limit = min(limit, max(0, g.Constraints.Max.X-g.Dp(222)))
		}
		parts = append(parts, fixed(func(g C) D { g.Constraints.Max.X = min(g.Constraints.Max.X, limit); return strip(g) }))
	}
	if d.prefs.HideLeft {
		parts = append(parts, fixed(d.navButton("apla.settings", d.tr("设置", "Settings"), false, inset(7, 6, glyph(toolIcons["apla.settings"], 18, fg)), func() { d.show("apla.settings") })))
	}
	hidden, count := d.paneControls()
	for _, i := range []int{0, 2, 1} {
		if hidden[i] == nil {
			continue
		}
		id := [3]string{"left", "center", "right"}[i]
		visible := !*hidden[i]
		name := [3]string{d.tr("左侧工作区", "left pane"), d.tr("中间内容区", "center pane"), d.tr("右侧面板", "right pane")}[i]
		last := visible && count == 1
		title := d.tr("展开", "Show ") + name
		icon := inset(4, 6, d.paneIcon(i, visible))
		if visible {
			title = d.tr("隐藏", "Hide ") + name
		}
		if i == 1 && visible && (active == nil || active.pinnedEditor()) {
			icon = inset(4, 6, glyph(closeIcon, 17, fg))
		}
		if last {
			title = name + d.tr("（至少保留一个区域）", " (keep one pane visible)")
		}
		button := d.navButton(id, title, visible, icon, func() {
			if last {
				return
			}
			*hidden[i] = visible
			if i == 1 && visible {
				d.clearPicker()
			}
			d.savePrefs()
		})
		parts = append(parts, fixed(func(g C) D {
			if last {
				g = g.Disabled()
			}
			return button(g)
		}))
	}
	return row(0, parts...)(g)
}

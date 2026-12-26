package pages

import (
	"image"
	"image/color"
	"strconv"

	"aplaresearch/internal/link"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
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
		workspace := d.page("apla.workspace")
		if d.prefs.HideLeft && d.prefs.HideCenter && (d.prefs.HideRight || workspace.Side == nil) {
			d.prefs.HideCenter = false
		}
		var panes [3]W
		if !d.prefs.HideLeft {
			panes[0] = d.sidebar
		}
		if !d.prefs.HideCenter {
			panes[1] = toolPane(d, workspace.Draw)
		}
		if !d.prefs.HideRight && workspace.Side != nil {
			panes[2] = toolPane(d, workspace.Side)
		}
		body := func(g C) D { return splitter.layout(g, d, panes) }
		workbench := inset(8, 8, col(5, fixed(d.workspaceHeader), grow(body)))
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

func (d *Desktop) revealWorkspace() {
	if d.prefs.HideCenter {
		d.prefs.HideCenter = false
		d.savePrefs()
	}
	d.show("apla.workspace")
}

func toolPane(d *Desktop, draw func(C, *Desktop) D) W {
	return box(white, 14, func(g C) D {
		defer clip.UniformRRect(image.Rectangle{Max: g.Constraints.Max}, g.Dp(14)).Push(g.Ops).Pop()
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
		return l.Layout(g)
	}
}

// Navigation controls use quiet hover feedback and a single clickable hit area.
func (d *Desktop) navButton(id, title string, selected bool, child W, activate func()) W {
	return func(g C) D {
		b := d.button("layout:" + id)
		if b.Clicked(g) {
			activate()
			d.invalidate()
		}
		return b.Layout(g, func(g C) D {
			semantic.Button.Add(g.Ops)
			semantic.DescriptionOp(title).Add(g.Ops)
			semantic.SelectedOp(selected).Add(g.Ops)
			pointer.CursorPointer.Add(g.Ops)
			if b.Hovered() || g.Focused(b) {
				return box(color.NRGBA{A: 12}, 7, child)(g)
			}
			return child(g)
		})
	}
}

type treeState struct {
	entries, folders widget.List
	expanded         map[string]bool
	current          string
	closing          *workspaceSession
}

func (d *Desktop) sidebar(g C) D {
	var parts []layout.FlexChild
	if buttons := d.sidebarButtons(); len(buttons) > 0 {
		parts = append(parts, fixed(func(g C) D {
			g.Constraints.Max.Y /= 3
			d.tree.entries.Axis = layout.Vertical
			return material.List(d.Theme, &d.tree.entries).Layout(g, len(buttons), func(g C, i int) D {
				return d.pluginEntry(g, buttons[i], nil)
			})
		}))
	}
	heading := row(2, grow(inset(8, 0, d.label("工作区", 12, quiet, true))),
		fixed(d.navButton("refresh", "刷新工作区子项", false, inset(5, 6, glyph(refreshIcon, 16, quiet)), d.refreshSidebar)),
		fixed(d.navButton("open", "打开文件夹", false, inset(5, 6, glyph(addFolderIcon, 18, ink)), d.pickFolder)),
		fixed(d.navButton("open-remote", "选择文件夹所在的主机", false, inset(4, 6, glyph(downIcon, 18, ink)), d.chooseWorkspaceTarget)))
	settings := []layout.FlexChild{fixed(glyph(toolIcons["apla.settings"], 17, ink)), grow(d.label("设置", 14, ink, false))}
	if n := d.unread(); n > 0 {
		settings = append(settings, fixed(box(teal, 10, inset(6, 2, d.label(strconv.Itoa(n), 11, white, true)))))
	}
	parts = append(parts, fixed(inset(8, 3, rule)), fixed(heading), grow(d.folderTree), fixed(inset(8, 3, rule)),
		fixed(d.navButton("apla.settings", "设置", false, inset(10, 9, row(9, settings...)), func() { d.show("apla.settings") })))
	return inset(3, 4, col(4, parts...))(g)
}

func folderKey(endpoint, dir string) string {
	return endpoint + "\x00" + dir
}

func (d *Desktop) pluginEntry(g C, item sidebarItem, w *workspaceSession) D {
	g.Constraints.Min.X = g.Constraints.Max.X
	fg := ink
	if item.Active {
		fg = teal
	}
	enabled := !item.Disabled && (w != nil || !d.disconnected)
	if !enabled {
		fg = quiet
	}
	label := d.singleLine(item.Title, fg)
	kind, endpoint, dir := "entry:", d.endpoint, d.workspace
	if item.Folder != "" {
		kind, dir = "child:", item.Folder
		if w != nil {
			endpoint = w.endpoint
		}
	} else {
		label = row(9, fixed(glyph(toolIcons["apla.plugins"], 16, fg)), grow(label))
	}
	content := inset(10, 8, label)
	if item.Active {
		content = box(white, 8, content)
	}
	if enabled {
		key := kind + strconv.Quote(item.Plugin) + ":" + strconv.Quote(item.ID) + ":" + folderKey(endpoint, dir)
		content = d.navButton(key, item.Title, item.Active, content, func() {
			if w == nil {
				d.activateSidebar(item)
			} else {
				d.activateSessionItem(w, item)
			}
		})
	}
	if item.Folder != "" {
		return layout.Inset{Left: 19}.Layout(g, content)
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
		hosts[endpoint] = true
		seen[folderKey(endpoint, dir)] = true
		names[folderName(endpoint, dir)]++
	}
	for key := range tree.expanded {
		if !seen[key] {
			delete(tree.expanded, key)
		}
	}
	var recent []string
	for _, dir := range d.recent {
		key := folderKey(d.endpoint, dir)
		if dir != "" && !seen[key] {
			seen[key] = true
			names[folderName(d.endpoint, dir)]++
			recent = append(recent, dir)
		}
	}
	current := folderKey(d.endpoint, d.workspace)
	rows := []W{inset(8, 5, d.label("已打开", 12, quiet, true))}
	for _, w := range opened {
		endpoint, dir := location(w)
		key := folderKey(endpoint, dir)
		if key == current && tree.current != current {
			tree.expanded[key] = true
			pos := tree.folders.Position
			if len(rows) < pos.First || len(rows) >= pos.First+pos.Count {
				tree.folders.ScrollTo(len(rows) - 1)
			}
		}
		rows = append(rows, d.folderRow(w, endpoint, dir, names[folderName(endpoint, dir)] > 1))
		if tree.expanded[key] {
			var items []sidebarItem
			if w == nil {
				items = d.folderItems(dir)
			} else {
				items = d.sessionItems(w)
			}
			for _, item := range items {
				rows = append(rows, func(g C) D { return d.pluginEntry(g, item, w) })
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
	tree.current = current
	if len(opened) == 0 {
		rows = append(rows, inset(8, 6, d.sub("暂无打开的文件夹")))
	}
	if len(recent) > 0 {
		rows = append(rows, inset(8, 8, col(5, fixed(rule), fixed(d.label("最近使用", 12, quiet, true)), fixed(d.sub(d.endpoint)))))
		for _, dir := range recent {
			rows = append(rows, d.recentRow(dir, names[folderName(d.endpoint, dir)] > 1))
		}
	}
	tree.folders.Axis = layout.Vertical
	return material.List(d.Theme, &tree.folders).Layout(g, len(rows), func(g C, i int) D {
		g.Constraints.Min.X = g.Constraints.Max.X
		return rows[i](g)
	})
}

func (d *Desktop) folderRow(w *workspaceSession, endpoint, dir string, duplicate bool) W {
	key := folderKey(endpoint, dir)
	title := endpoint + " · " + dir
	active := w == d.active
	arrow, folder := collapseIcon, folderIcon
	if d.tree.expanded[key] {
		arrow, folder = downIcon, toolIcons["apla.workspace"]
	}
	fold := d.navButton("fold:"+key, "展开或折叠 "+title, d.tree.expanded[key], inset(3, 8, glyph(arrow, 16, quiet)), func() {
		d.tree.expanded[key] = !d.tree.expanded[key]
	})
	fg := ink
	if active {
		fg = teal
	}
	labels := []layout.FlexChild{fixed(row(5, fixed(glyph(folder, 16, fg)), grow(d.singleLine(folderName(endpoint, dir), fg))))}
	if endpoint != "本机" || duplicate {
		labels = append(labels, fixed(d.sub(endpoint)))
	}
	if duplicate {
		labels = append(labels, fixed(d.singleLine(folderParent(endpoint, dir), quiet)))
	}
	if d.sessionRunning(w) {
		labels = append(labels, fixed(d.label("运行中", 12, teal, true)))
		title += " · 运行中"
	}
	selectDir := d.navButton("folder:"+key, title, active, inset(2, 7, col(2, labels...)), func() {
		d.focusSession(w)
		if active {
			d.returnToWorkspace()
			d.tree.expanded[key] = true
		} else {
			d.revealWorkspace()
		}
	})
	closeDir := d.navButton("close:"+key, "关闭工作区 "+title, false, inset(5, 8, glyph(closeIcon, 15, quiet)), func() {
		d.requestWorkspaceClose(w)
	})
	content := row(0, fixed(fold), grow(selectDir), fixed(closeDir))
	if active {
		content = box(mint, 8, content)
	}
	return inset(0, 1, content)
}

func (d *Desktop) unboundSessionRow(w *workspaceSession, running bool) W {
	active := d.active == w
	title := "插件任务（无目录）"
	labels := []layout.FlexChild{fixed(d.label(title, 13, ink, true)), fixed(d.sub(w.endpoint))}
	title += " · " + w.endpoint
	if running {
		labels = append(labels, fixed(d.label("运行中", 12, teal, true)))
		title += " · 运行中"
	}
	content := inset(8, 7, col(2, labels...))
	if active {
		content = box(mint, 8, content)
	}
	return d.navButton("unbound:"+w.endpoint, title, active, content, func() {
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
}

func (d *Desktop) recentRow(dir string, duplicate bool) W {
	key := folderKey(d.endpoint, dir)
	client := d.client
	name := d.singleLine(folderName(d.endpoint, dir), quiet)
	if duplicate {
		name = col(2, fixed(name), fixed(d.singleLine(folderParent(d.endpoint, dir), quiet)))
	}
	reopen := d.navButton("recent:"+key, "重新打开 "+dir, false, inset(6, 8, row(6, fixed(glyph(historyIcon, 15, quiet)), grow(name))), func() {
		if client != nil && client == d.client && !d.busy && !d.disconnected {
			d.clearPicker()
			d.revealWorkspace()
			d.manage(link.Request{Op: "workspace.open", Path: dir})
		}
	})
	forget := d.navButton("forget:"+key, "移出最近记录 "+dir, false, inset(5, 8, glyph(removeIcon, 15, quiet)), func() {
		if client != nil && client == d.client {
			d.manage(link.Request{Op: "workspace.forget", Path: dir})
		}
	})
	return row(0, grow(reopen), fixed(forget))
}

// Each button depicts the same window with its corresponding column filled.
func paneIcon(index int, visible bool) W {
	return func(g C) D {
		fg := quiet
		if visible {
			fg = teal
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

func (d *Desktop) workspaceHeader(g C) D {
	brand := row(7, fixed(box(teal, 7, inset(6, 3, d.label("A", 14, white, true)))), fixed(d.label("AplaResearch", 14, ink, true)))
	name := d.workspaceName()
	if d.endpoint != "本机" && d.endpoint != "" {
		name += " · " + d.endpoint
	}
	heading := inset(10, 5, row(7, fixed(glyph(toolIcons["apla.workspace"], 16, quiet)), grow(d.singleLine(name, ink))))
	if d.events.active.Plugin != "" && d.picker.client == nil && d.picker.targets == nil {
		heading = d.navButton("workspace-back", "返回工作区", false, inset(6, 6, row(4, fixed(glyph(expandIcon, 18, ink)), grow(d.singleLine("返回工作区", ink)))), d.returnToWorkspace)
	}
	parts := []layout.FlexChild{fixed(inset(5, 0, brand)), grow(heading)}
	if d.prefs.HideLeft {
		parts = append(parts, fixed(d.navButton("apla.settings", "设置", false, inset(7, 6, glyph(toolIcons["apla.settings"], 18, ink)), func() { d.show("apla.settings") })))
	}
	hidden := [3]*bool{&d.prefs.HideLeft, &d.prefs.HideCenter, &d.prefs.HideRight}
	for i, id := range []string{"left", "center", "right"} {
		visible := !*hidden[i]
		name := [3]string{"左侧工作区", "中间内容区", "右侧信息栏"}[i]
		last := visible && *hidden[(i+1)%3] && *hidden[(i+2)%3]
		title := "展开" + name
		icon := inset(7, 8, paneIcon(i, visible))
		if visible {
			title = "隐藏" + name
			icon = box(white, 6, icon)
		}
		if last {
			title = name + "（至少保留一个区域）"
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
	return row(4, parts...)(g)
}

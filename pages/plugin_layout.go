package pages

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type uiBars struct {
	tabs, children, left, right, bottom, status, toolbar uiBar
}

type uiBar struct {
	list     widget.List
	selected string
	width    int
	count    int
}

// Keep the workspace controls outside the scrolling plugin strips.
func (d *Desktop) uiStrip(bar *uiBar, entries []*uiEntry, selected string) W {
	return func(g C) D {
		count := len(entries)
		width := g.Constraints.Max.X
		list := &bar.list
		list.Axis, list.ScrollAnyAxis, list.Alignment = layout.Horizontal, true, layout.Middle
		list.Gap = g.Dp(4)
		// Leave manual scrolling alone until the selection or layout changes.
		if bar.selected != selected || bar.width != width || bar.count != count {
			bar.selected, bar.width, bar.count = selected, width, count
			index := 0
			for i, entry := range entries {
				if entry.key == selected {
					index = i
					break
				}
			}
			list.ScrollTo(index)
		}
		view := d.themedList(list)
		if bar == &d.uiBars.tabs || bar == &d.uiBars.children {
			view.AnchorStrategy = material.Overlay
		}
		view.Track.MinorPadding, view.Indicator.MinorWidth = 1, 3
		return view.Layout(g, count, func(g C, i int) D {
			g.Constraints.Max.X = width
			e := entries[i]
			return d.uiButton(e, e.key == selected)(g)
		})
	}
}

// Cycle through the entire strip even when the selected label fills the viewport.
func (d *Desktop) panelStrip(bar *uiBar, entries []*uiEntry, selected string) W {
	strip := d.uiStrip(bar, entries, selected)
	return func(g C) D {
		count := len(entries)
		if count < 2 {
			return strip(g)
		}
		// Compare the measured labels with the full width, including the space
		// currently occupied by navigation, so short titles need no arrows.
		overflow := func() bool {
			pos := bar.list.Position
			return pos.Count < count || pos.Length > g.Constraints.Max.X
		}
		showArrows := overflow()
		defer func() {
			if showArrows != overflow() {
				d.invalidate()
			}
		}()
		if !showArrows {
			return strip(g)
		}
		region := entries[0].region
		if bar == &d.uiBars.children {
			region = "child"
		}
		step := func(delta int, id, title string, icon *widget.Icon) W {
			return d.navButton(string(region)+id, title, false, inset(3, 5, glyph(icon, 16, d.colors.Muted)), func() {
				i := -1
				for j, entry := range entries {
					if entry.key == selected {
						i = j
						break
					}
				}
				if i == -1 && delta < 0 {
					i = 0
				}
				next := (i + delta + count) % count
				d.activateUI(entries[next])
			})
		}
		return row(0, fixed(step(-1, "上一个标签", d.tr("上一个标签", "Previous tab"), expandIcon)), grow(strip), fixed(step(1, "下一个标签", d.tr("下一个标签", "Next tab"), collapseIcon)))(g)
	}
}

func (d *Desktop) tabColors(region UIRegion, selected bool, fg color.NRGBA) (color.NRGBA, color.NRGBA) {
	if region == UITab {
		if selected {
			return d.color("tab.activeForeground", fg), d.color("tab.activeBackground", d.colors.Selection)
		}
		return d.color("tab.inactiveForeground", fg), d.color("tab.inactiveBackground", color.NRGBA{})
	}
	if selected {
		return d.color("panelTitle.activeForeground", fg), d.color("panel.background", d.colors.Selection)
	}
	return d.color("panelTitle.inactiveForeground", fg), color.NRGBA{}
}

func (d *Desktop) tabCaption(e *uiEntry) string {
	if e.page != nil {
		return d.sidebarText(e.Title, e.page.registration.TitleEn)
	}
	return d.sidebarText(e.Title, e.titleEn)
}

func (d *Desktop) uiButton(e *uiEntry, selected bool) W {
	caption := d.tabCaption(e)
	fixedTab := findUI(d.events.tabs, e.key) == e
	if d.active != nil {
		if group := d.active.groups[e.owner]; group != nil && group.tab == e {
			fixedTab = true
		}
	}
	child := d.groupFor(e) != nil
	title := caption
	var custom string
	if fixedTab {
		custom = d.pluginIcon(d.active, e.owner)
	} else if e.scope != "" {
		title = e.owner + " · " + caption
		custom = d.pluginIcon(d.active, e.owner)
	}
	id := "ui:" + e.key
	activate := func() { d.activateUI(e) }
	switch e.region {
	case UISidebar:
		return d.listButton(id, title, selected, func(c listText) W {
			icon := d.pluginIcons.widget(custom, 16, glyph(toolIcons["apla.plugins"], 16, c.normal))
			return inset(10, 8, row(9, fixed(icon), grow(d.singleLine(title, c.normal))))
		}, activate)
	case UIStatus:
		return d.navControl(id, title, selected, func(hot bool) W {
			fg := d.color("statusBar.foreground", d.colors.Text)
			if hot {
				fg = d.color("statusBarItem.hoverForeground", fg)
				return box(d.color("statusBarItem.hoverBackground", d.colors.hover()), 7, inset(8, 2, d.singleLine(title, fg)))
			}
			return inset(8, 2, d.singleLine(title, fg))
		}, activate)
	case UIToolbar:
		label := inset(9, 5, d.singleLine(title, d.color("titleBar.activeForeground", d.colors.Text)))
		return d.navButton(id, title, selected, label, activate)
	}
	fg := d.colors.Text
	if selected && e.region != UITab {
		fg = d.colors.Accent
	}
	fg, bg := d.tabColors(e.region, selected, fg)

	label := d.singleLine(title, fg)
	if e.page != nil {
		label = d.singleLine(caption, fg)
	}
	switch e.region {
	case UITab, UILeft, UIRight:
		switch {
		case child:
			label = d.groupPageLabel(e, selected, fg)
		case e.pinnedEditor(), fixedTab:
			fallback := toolIcons["apla.plugins"]
			if e.pinnedEditor() {
				fallback = treeFileIcon
			}
			icon := d.pluginIcons.widget(custom, 16, glyph(fallback, 16, fg))
			text := d.label(caption, 14, fg, false)
			label = row(6, fixed(icon), fixed(func(g C) D { return layout.Inset{Top: 4}.Layout(g, text) }))
		default:
			var fallback W
			if e.page != nil && e.page.registration.Kind == "editor" {
				fallback = glyph(treeFileIcon, 15, fg)
				label = d.singleLine(caption, fg)
			}
			if icon := d.pluginIcons.widget(custom, 15, fallback); icon != nil {
				label = row(5, fixed(icon), fixed(label))
			}
		}
		if e.region == UITab {
			content := inset(10, 3, label)
			label = func(g C) D { return layout.Center.Layout(g, content) }
		} else {
			label = inset(9, 5, label)
		}
	case UIBottom:
		icon := collapseIcon
		if selected {
			icon = downIcon
		}
		label = inset(8, 5, row(4, fixed(glyph(icon, 16, fg)), fixed(label)))
	default:
		label = inset(9, 5, label)
	}
	button := d.navButton(id, title, selected, label, activate)
	pinned := fixedTab || e.pinnedEditor()
	if !pinned && (!child || selected) {
		selectTab := button
		action := d.tr("关闭 ", "Close ")
		if e.canBackground() {
			action = d.tr("转入后台 ", "Move to background ")
		}
		closeTab := d.navButton("ui-close:"+e.key, action+title, false, inset(4, 5, glyph(closeIcon, 14, fg)), func() { d.closeUI(e) })
		button = row(0, fixed(func(g C) D {
			g.Constraints.Max.X = max(0, min(g.Dp(200), g.Constraints.Max.X)-g.Dp(22))
			return selectTab(g)
		}), fixed(closeTab))
	}
	if selected && !pinned && !child {
		tab := button
		button = func(g C) D {
			dim := tab(g)
			line := image.Rect(0, dim.Size.Y-g.Dp(2), dim.Size.X, dim.Size.Y)
			paint.FillShape(g.Ops, d.colors.Accent, clip.Rect(line).Op())
			return dim
		}
	}
	if e.region == UITab && selected {
		bg = d.color("tab.activeBackground", d.colors.Surface)
		return func(g C) D {
			g.Constraints.Min.Y = g.Constraints.Max.Y
			return layout.Background{}.Layout(g, func(g C) D {
				r := g.Dp(7)
				paint.FillShape(g.Ops, bg, clip.RRect{Rect: image.Rectangle{Max: g.Constraints.Min}, NW: r, NE: r}.Op(g.Ops))
				return D{Size: g.Constraints.Min}
			}, button)
		}
	}
	if bg.A != 0 {
		button = box(bg, 7, button)
	}
	return button
}

func (d *Desktop) uiPane(region UIRegion, entries []*uiEntry) W {
	bar, selected := &d.uiBars.tabs, d.tool
	if region == UIRight {
		bar, selected = &d.uiBars.right, d.rightPanel
	}
	active := d.uiEntry(selected)
	if region == UIRight && (active == nil || active.closed) {
		active = entries[0]
		selected = active.key
		d.rightPanel = selected
	}
	var children []*uiEntry
	group := d.groupFor(active)
	if region == UITab {
		entries, children = d.centerTabs(entries)
		if group != nil {
			selected = group.tab.key
		}
	}
	strip := d.panelStrip(bar, entries, selected)
	draw := d.page("apla.workspace").Draw
	if active != nil {
		draw = active.drawPanel
	}
	body := toolPane(d, region, draw)
	if active != nil && active.page != nil {
		body = func(g C) D { return active.drawPanel(g, d) }
		if active.page.registration.Kind != "editor" {
			// Native views use rectangular bounds. The header protects the top
			// corners, while a 6dp inset clears both lower 16dp arcs and stroke.
			view := body
			body = func(g C) D { return layout.Inset{Left: 6, Right: 6, Bottom: 6}.Layout(g, view) }
		}
	}
	if region == UITab {
		tabs := strip
		strip = box(d.color("editorGroupHeader.tabsBackground", d.colors.Background), 0, func(g C) D {
			h := min(g.Constraints.Max.Y, max(g.Dp(34), g.Sp(30)))
			g.Constraints.Min.Y, g.Constraints.Max.Y = h, h
			return d.workspaceHeader(g, tabs, active)
		})
		if group != nil {
			return col(0, fixed(strip), fixed(d.rule), grow(d.groupPane(group, children, active, body)))
		}
		return col(0, fixed(strip), fixed(d.rule), grow(body))
	}
	strip = box(d.color("panel.background", d.colors.Surface), 0, inset(7, 3, strip))
	return col(0, fixed(strip), fixed(d.rule), grow(body))
}

func (d *Desktop) bottomArea(entries []*uiEntry) W {
	return func(g C) D {
		strip := box(d.color("panel.background", d.colors.Background), 7, d.panelStrip(&d.uiBars.bottom, entries, d.bottomPanel))
		active := d.uiEntry(d.bottomPanel)
		if active == nil {
			return strip(g)
		}
		g.Constraints.Max.Y = min(g.Constraints.Max.Y/3, g.Dp(240))
		g.Constraints.Min = g.Constraints.Max
		body := toolPane(d, UIBottom, active.drawPanel)
		if active.page != nil {
			body = func(g C) D { return active.drawPanel(g, d) }
		}
		return col(0, fixed(strip), fixed(d.rule), grow(body))(g)
	}
}

func (e *uiEntry) drawPanel(g C, d *Desktop) D {
	// The sidebar can change sessions earlier in this same frame.
	if d.uiEntry(e.key) != e {
		return D{Size: g.Constraints.Min}
	}
	defer clip.Rect(image.Rectangle{Max: g.Constraints.Max}).Push(g.Ops).Pop()
	if e.page != nil {
		return e.page.draw(g, d, e)
	}
	if e.Draw != nil {
		return e.Draw(g, d)
	}
	e.list.Axis = layout.Vertical
	return d.themedList(&e.list).Layout(g, 1, func(g C, _ int) D {
		g.Constraints.Min.X = g.Constraints.Max.X
		label := material.Label(d.Theme, 14, e.Text)
		label.Color, label.State = d.color("editor.foreground", d.colors.Text), &e.selection
		label.Font = d.textFont(label.Font)
		if e.region != UITab {
			label.Color = d.color("foreground", d.colors.Text)
		}
		return label.Layout(g)
	})
}

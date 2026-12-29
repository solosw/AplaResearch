package pages

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type pluginManager struct {
	search, path       widget.Editor
	query, detail      string
	section            string
	detailBody         widget.List
	loading            *settingsRequest
	processes          *processView
	filter             int
	focusPath          bool
	form               link.Request
	serial             uint64
	problem, submitted string
	source             string
	catalog            releaseCatalog
	selectedRelease    *releases.Plugin
	releaseList        widget.List
	pending            <-chan archivePreview
	preview            archivePreview
	hoverZIP           bool
}

func Plugins() Page {
	var m pluginManager
	m.search.SingleLine, m.path.SingleLine = true, true
	return Page{ID: "apla.plugins", Title: "插件管理", Description: "安装和配置插件，查看使用指南和管理版本。", Draw: m.draw}
}

func (m *pluginManager) draw(g C, d *Desktop) D {
	d.pluginDrop = m
	if m.form.Op != "" && d.pluginModal == nil {
		m.closeForm(d)
	}
	m.catalog.receive()
	m.receiveDrop(d)
	if m.serial != d.packageSerial {
		m.serial = d.packageSerial
		if m.form.Op != "" && m.submitted == d.packageOp {
			m.submitted = ""
			m.problem = d.packageErr
			if m.problem == "" {
				if m.form.Op == "install" {
					m.search.SetText("")
					m.filter = 0
					d.detailList.Position = layout.Position{}
				}
				m.closeForm(d)
				d.invalidate()
			}
		}
	}
	if m.detail != "" && m.detail != d.current().ID {
		m.leaveDetail()
		m.closeForm(d)
	}
	return m.content(g, d)
}

func (m *pluginManager) closeForm(d *Desktop) {
	m.leaveSource()
	m.form = link.Request{}
	m.submitted = ""
	d.pluginModal = nil
}

func (d *Desktop) pluginTarget() string {
	if d.disconnected {
		return d.tr("内核已断开", "Core disconnected")
	}
	platform := d.tr("平台未知", "Unknown platform")
	if e := d.connectionFor(d.client); e != nil && e.snapshot != nil && e.snapshot.Platform != "" {
		platform = e.snapshot.Platform
	}
	endpoint := d.connectionLabel(d.endpoint)
	return d.tr("当前内核  ·  ", "Core  ·  ") + platform + "  ·  " + endpoint
}

func (m *pluginManager) content(g C, d *Desktop) D {
	ready := !d.busy && !d.rpcBusy() && !d.disconnected && m.form.Op == ""
	if m.detail != "" {
		return m.detailPage(g, d, d.current(), ready)
	}
	for _, more := m.search.Update(g); more; _, more = m.search.Update(g) {
	}
	query := strings.ToLower(strings.TrimSpace(m.search.Text()))
	if query != m.query {
		m.query = query
		d.detailList.Position = layout.Position{}
	}
	var filters []layout.FlexChild
	for i, filter := range []struct{ id, label string }{
		{"全部", d.tr("全部", "All")}, {"已启用", d.tr("已启用", "Enabled")}, {"已停用", d.tr("已停用", "Disabled")},
	} {
		label := filter.label
		selected := m.filter == i
		tab := inset(12, 5, d.label(label, 13, d.colors.Muted, false))
		if selected {
			tab = box(d.colors.Surface, 6, inset(12, 5, d.label(label, 13, d.colors.Text, true)))
		}
		filters = append(filters, fixed(d.pluginButton("plugin.filter:"+filter.id, label, m.form.Op == "", tab, func() {
			m.filter = i
			d.detailList.Position = layout.Position{}
		})))
	}
	segments := box(d.colors.shade(0xf0f1f3, d.colors.Background), 8, inset(3, 3, row(1, filters...)))
	search := d.field(&m.search, d.tr("搜索插件", "Search plugins"))
	install := d.packageButton("plugin.install", d.tr("＋ 安装插件", "+ Install"), ready, func() { m.openForm(d, "install", "") })
	toolbar := row(12, fixed(segments), grow(search))
	if g.Constraints.Max.X < g.Sp(445) {
		toolbar = col(8, fixed(segments), fixed(search))
	}
	header := row(10, grow(d.title(d.tr("插件管理", "Plugins"))), fixed(m.catalog.checkButton(d, ready)), fixed(install))
	heading := col(4, fixed(header), fixed(d.singleLine(d.pluginTarget(), d.colors.Muted)))
	footer := row(10, grow(m.catalog.summary(d)), fixed(d.action("plugin.scan", d.tr("重新扫描", "Rescan"), false, ready, d.Refresh)))
	return col(14, fixed(heading), fixed(toolbar), fixed(m.dropHint(d)), grow(m.list(d, ready)), fixed(d.rule), fixed(footer))(g)
}

func (d *Desktop) pluginButton(id, desc string, enabled bool, child W, click func()) W {
	return func(g C) D {
		b := d.button(id)
		if !enabled {
			g = g.Disabled()
		}
		if b.Clicked(g) && enabled {
			click()
			d.invalidate()
		}
		return b.Layout(g, func(g C) D {
			semantic.Button.Add(g.Ops)
			semantic.DescriptionOp(desc).Add(g.Ops)
			if enabled {
				pointer.CursorPointer.Add(g.Ops)
				if b.Hovered() || g.Focused(b) {
					return box(d.colors.hover(), 7, child)(g)
				}
			}
			return child(g)
		})
	}
}

func (d *Desktop) packageButton(id, caption string, enabled bool, click func()) W {
	bg := d.color("button.background", d.colors.shade(0xf5b642, d.colors.Accent))
	fg := d.color("button.foreground", d.colors.shade(0x35230a, d.colors.OnAccent))
	if d.button(id).Hovered() {
		bg = d.color("button.hoverBackground", bg)
	}
	if !enabled {
		bg, fg = d.colors.shade(0xf9e7c1, d.colors.Selection), d.colors.shade(0x9c845b, d.colors.Muted)
	}
	return d.pluginButton(id, caption, enabled, box(bg, 8, inset(14, 8, d.label(caption, 13, fg, true))), click)
}

func (m *pluginManager) openForm(d *Desktop, op, id string) {
	d.pluginModal = func(g C) D {
		paint.Fill(g.Ops, color.NRGBA{A: 80})
		event.Op(g.Ops, m)
		if d.busy || d.rpcBusy() {
			g = g.Disabled()
		}
		return layout.Center.Layout(g, func(g C) D {
			g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(568))
			g.Constraints.Min.X = g.Constraints.Max.X
			g.Constraints.Max.Y = max(0, min(g.Constraints.Max.Y-g.Dp(24), g.Dp(490)))
			return m.confirmation(g, d)
		})
	}
	m.form = link.Request{Op: op, ID: id}
	source := "remote"
	if op == "update" {
		p := installedPlugin(d.plugins, id)
		if r := m.catalog.find(id); r != nil && r.NewerThan(p.Version) {
			source = "official"
		}
	}
	if op == "enable" {
		source = ""
		m.releaseList.Axis = layout.Vertical
		m.releaseList.Position = layout.Position{}
	}
	m.selectSource(d, source)
}

func (m *pluginManager) confirmation(g C, d *Desktop) D {
	op, id := m.form.Op, m.form.ID
	ready := !d.busy && !d.rpcBusy() && !d.disconnected
	accept := ready
	title, caption := d.tr("安装插件", "Install plugin"), d.tr("安装", "Install")
	if op == "enable" {
		title, caption = d.tr("启用插件 · ", "Enable · ")+id, d.tr("启用", "Enable")
		if plan := m.form.Activation; len(plan) != 0 && plan[len(plan)-1].Version != "" {
			title += " · " + plan[len(plan)-1].Version
		}
	} else if op == "uninstall" {
		title, caption = d.tr("卸载插件 · ", "Uninstall · ")+id, d.tr("卸载", "Uninstall")
	} else if op == "update" {
		title, caption = d.tr("更新插件 · ", "Update · ")+id, d.tr("更新", "Update")
	}
	if id != "" {
		p := installedPlugin(d.plugins, id)
		accept = ready && p.ID != "" && (op == "update" || !p.Enabled && !p.DependencyBlocked)
	}
	children := []layout.FlexChild{fixed(d.title(title)), fixed(d.singleLine(d.pluginTarget(), d.colors.Muted))}
	if op == "enable" {
		// Keep the displayed versions and the submitted request tied to the same click.
		var pending []link.ActivationItem
		for _, item := range m.form.Activation {
			if item.ID != id && !item.Enabled {
				pending = append(pending, item)
			}
		}
		children = append(children, fixed(d.sub(d.tr("将同时启用以下依赖，请确认来源可信。", "These dependencies will also be enabled. Verify that you trust them."))), grow(func(g C) D {
			return d.themedList(&m.releaseList).Layout(g, len(pending), func(g C, i int) D {
				p := pending[i]
				return inset(0, 4, d.sub(p.ID+" · "+p.Version))(g)
			})
		}))
	} else if op == "uninstall" {
		children = append(children, fixed(d.label(d.tr("将从当前内核所在的主机移除插件包，保留数据和日志。", "This removes the plugin from the current core host. Data and logs are kept."), 13, d.colors.Danger, false)))
	} else {
		children = append(children, fixed(m.sourceTabs(d, ready)), fixed(m.dropHint(d)))
		if m.source == "official" {
			g.Constraints.Min.Y = g.Constraints.Max.Y
			children = append(children, grow(m.officialSource(d, ready)))
			accept = accept && m.canSelect(d, m.selectedRelease)
			if r := m.selectedRelease; r != nil && installedPlugin(d.plugins, r.ID).ID != "" {
				caption = d.tr("更新", "Update")
			}
		} else if m.source == "drop" {
			accept = accept && m.pending == nil && m.preview.plugin.ID != "" && m.preview.owner == d.active
			if m.pending != nil {
				children = append(children, fixed(d.sub(d.tr("正在检查 ZIP…", "Checking ZIP…"))))
			} else if p := m.preview.plugin; p.ID != "" {
				info := col(4, fixed(d.singleLine(p.Name, d.colors.Text)), fixed(d.singleLine(p.ID+" · "+p.Version, d.colors.Muted)))
				children = append(children, fixed(row(12, fixed(d.pluginBadge(p)), grow(info))), fixed(d.sub(d.tr("请确认插件来源可信，安装包将传给当前内核。", "Only install trusted plugins. The ZIP will be sent to this core."))))
			}
		} else {
			editor := g
			if !ready {
				editor = g.Disabled()
			}
			for _, more := m.path.Update(editor); more; _, more = m.path.Update(editor) {
			}
			accept = accept && strings.TrimSpace(m.path.Text()) != ""
			children = append(children, fixed(m.sourceInput(d)))
		}
		deps := m.preview.plugin.Dependencies
		if m.selectedRelease != nil {
			deps = m.selectedRelease.Dependencies
		}
		if len(deps) > 0 {
			children = append(children, fixed(d.singleLine(d.tr("依赖 · ", "Requires · ")+strings.Join(deps, ", "), d.colors.Text)))
		}
		if len(deps) > 0 || m.source == "remote" {
			children = append(children, fixed(d.sub(d.tr("缺少的依赖将从官方列表下载，安装后默认停用。", "Missing dependencies are downloaded from the official catalog and installed disabled."))))
		}
	}
	if m.problem != "" {
		children = append(children, fixed(func(g C) D {
			label := material.Label(d.Theme, 13, m.problem)
			label.Color, label.MaxLines = d.colors.Danger, 3
			label.Font = d.textFont(label.Font)
			return label.Layout(g)
		}))
	}
	selection := layout.Spacer{}.Layout
	if r := m.selectedRelease; r != nil {
		selection = d.singleLine(d.tr("已选 ", "Selected · ")+r.ID+" · "+r.Version, d.colors.Text)
	}
	children = append(children, fixed(row(8, grow(selection),
		fixed(d.action("plugin.cancel", d.tr("取消", "Cancel"), false, !d.busy, func() { m.closeForm(d) })),
		fixed(d.packageButton("plugin.confirm:"+op+":"+id, caption, accept, func() {
			if op == "enable" {
				plan := m.form.Activation
				m.closeForm(d)
				d.manage(link.Request{Op: "enable.confirmed", ID: id, Enabled: true, Activation: plan})
				return
			}
			m.submit(d)
		})),
	)))
	dims := box(d.colors.Surface, 16, inset(22, 18, col(10, children...)))(g)
	if m.focusPath {
		g.Execute(key.FocusCmd{Tag: &m.path})
		m.focusPath = false
	}
	return dims
}

func (m *pluginManager) packageActions(d *Desktop, p link.Plugin, ready bool) W {
	return row(6,
		fixed(d.action("plugin.update:"+p.ID, d.tr("更新", "Update"), false, ready, func() { m.openForm(d, "update", p.ID) })),
		fixed(d.action("plugin.remove:"+p.ID, d.tr("卸载", "Uninstall"), false, ready && !p.Enabled && !p.DependencyBlocked, func() { m.openForm(d, "uninstall", p.ID) })),
	)
}

var (
	pluginThemeIcon  = navIcon(icons.ImagePalette)
	pluginStreamIcon = navIcon(icons.ActionSwapHoriz)
	pluginBackIcon   = navIcon(icons.NavigationArrowBack)
)

func (d *Desktop) pluginBadge(p link.Plugin) W {
	icon, tint, bg := toolIcons["apla.plugins"], uint32(0x50647e), uint32(0xe7edf5)
	switch {
	case p.Protocol == "theme":
		icon, tint, bg = pluginThemeIcon, 0xbc6722, 0xffedd9
	case p.Protocol == "stream":
		icon, tint, bg = pluginStreamIcon, 0x087c72, 0xd9f4ee
	case p.Editor:
		icon, tint, bg = folderIcon, 0x276ac0, 0xe0eeff
	}
	fallback := box(d.colors.shade(bg, d.colors.Selection), 11, inset(10, 10, glyph(icon, 22, d.colors.shade(tint, d.colors.Text))))
	// Cards are built for the entire list, but only visible rows need images.
	return func(g C) D { return d.pluginIcons.widget(p.Icon, 42, fallback)(g) }
}

func (d *Desktop) pluginCopy(p link.Plugin) (string, string) {
	name, desc := p.Name, p.Description
	if p.NameEn != "" {
		name = d.tr(name, p.NameEn)
	}
	if p.DescriptionEn != "" {
		desc = d.tr(desc, p.DescriptionEn)
	}
	if desc == "" {
		desc = p.ID
	}
	return name, desc
}

func (m *pluginManager) list(d *Desktop, ready bool) W {
	var rows []W
	if d.warning != "" && d.warning != m.problem {
		rows = append(rows, d.label(d.warning, 13, d.colors.Danger, false))
	}
	var matches []link.Plugin
	for _, p := range d.plugins {
		on := p.Enabled || p.DependencyBlocked
		if m.filter == 1 && !on || m.filter == 2 && on {
			continue
		}
		name, desc := d.pluginCopy(p)
		if strings.Contains(strings.ToLower(p.ID+" "+p.Name+" "+p.Description+" "+name+" "+desc), m.query) {
			matches = append(matches, p)
		}
	}
	if len(matches) == 0 {
		message := d.tr("没有匹配的插件。", "No matching plugins.")
		if len(d.plugins) == 0 {
			message = d.tr("还没有安装插件", "No plugins installed")
		}
		hint := d.tr("尝试其他关键词或切换筛选条件。", "Try another search or filter.")
		if len(d.plugins) == 0 {
			hint = d.tr("点击「安装插件」查看官方插件或输入远程 ZIP 地址。", "Choose Install for the catalog or a ZIP URL.")
		}
		rows = append(rows, box(d.colors.Panel, 12, inset(20, 24, row(14, fixed(glyph(toolIcons["apla.plugins"], 30, d.colors.Muted)), grow(col(5, fixed(d.label(message, 15, d.colors.Text, true)), fixed(d.sub(hint))))))))
	} else {
		rows = append(rows, d.label(fmt.Sprintf(d.tr("已安装  ·  %d", "Installed  ·  %d"), len(matches)), 12, d.colors.Muted, true))
		for _, p := range matches {
			rows = append(rows, m.card(d, p, ready))
		}
	}
	return func(g C) D {
		return d.themedList(&d.detailList).Layout(g, len(rows), func(g C, i int) D { g.Constraints.Min.X = g.Constraints.Max.X; return inset(0, 4, rows[i])(g) })
	}
}

func (m *pluginManager) toggle(d *Desktop, p link.Plugin, ready bool) W {
	name, _ := d.pluginCopy(p)
	if p.DependencyBlocked {
		return d.action("plugin.enable:"+p.ID, d.tr("依赖异常 · 停用", "Broken dependency · Disable"), false, ready, func() {
			d.manage(link.Request{Op: "enable", ID: p.ID})
		})
	}
	label := d.tr("启用 ", "Enable ") + name
	if p.Enabled {
		label = d.tr("停用 ", "Disable ") + name
	}
	track := func(g C) D {
		semantic.Switch.Add(g.Ops)
		semantic.SelectedOp(p.Enabled).Add(g.Ops)
		semantic.EnabledOp(ready).Add(g.Ops)
		tint, align := d.colors.shade(0xc9cbd1, d.colors.Muted), layout.W
		if p.Enabled {
			tint, align = d.colors.shade(0x30ae78, d.colors.Accent), layout.E
		}
		g.Constraints = layout.Exact(image.Pt(g.Dp(34), g.Dp(20)))
		fill(g, tint, 10)
		return align.Layout(g, inset(2, 2, box(d.colors.Surface, 8, layout.Spacer{Width: 16, Height: 16}.Layout)))
	}
	return d.pluginButton("plugin.enable:"+p.ID, label, ready, inset(10, 10, track), func() {
		if p.Enabled {
			d.manage(link.Request{Op: "enable", ID: p.ID})
			return
		}
		plan, err := link.ActivationPlan(d.plugins, p.ID)
		if err != nil {
			d.notify(err.Error(), true)
			return
		}
		if slices.ContainsFunc(plan, func(item link.ActivationItem) bool { return item.ID != p.ID && !item.Enabled }) {
			m.openForm(d, "enable", p.ID)
			m.form.Activation = plan
			return
		}
		d.manage(link.Request{Op: "enable.confirmed", ID: p.ID, Enabled: true, Activation: plan})
	})
}

func (d *Desktop) pluginHeading(name string) W {
	return func(g C) D {
		l := material.Label(d.Theme, 15, name)
		l.Font = d.textFont(l.Font)
		l.Font.Weight = font.Bold
		l.MaxLines = 1
		l.Color = d.colors.Text
		return l.Layout(g)
	}
}

func (m *pluginManager) card(d *Desktop, p link.Plugin, ready bool) W {
	name, desc := d.pluginCopy(p)
	text := col(5, fixed(row(10, grow(d.pluginHeading(name)), fixed(m.versionStatus(d, p)))), fixed(d.singleLine(desc, d.colors.Muted)))
	body := inset(14, 15, row(13, fixed(d.pluginBadge(p)), grow(text), fixed(glyph(collapseIcon, 18, d.colors.Muted))))
	canView := !d.busy && m.form.Op == "" && (!d.rpcBusy() || p.ID == d.selected)
	pick := d.pluginButton("plugin.pick:"+p.ID, name+d.tr(" 详情", " details"), canView, body, func() {
		m.leaveDetail()
		m.detail = p.ID
		if d.selected != p.ID {
			d.selected = p.ID
			d.reset()
		}
	})
	return box(d.colors.Panel, 12, row(0, grow(pick), fixed(inset(6, 0, m.toggle(d, p, ready)))))
}

func (d *Desktop) console(g C) D {
	p := d.current()
	if d.disconnected || !p.Enabled {
		msg := d.tr("启用插件后即可读取并调用服务。", "Enable this plugin to list and call its methods.")
		if d.disconnected {
			msg = d.tr("内核已断开，请先恢复连接。", "Reconnect to the core first.")
		}
		return col(12, fixed(d.title(d.tr("插件服务", "Plugin services"))), fixed(d.sub(msg)),
			fixed(d.sub(d.tr("插件以内核账户的权限运行。请仅启用可信来源的插件。", "Plugins run with the core account’s permissions. Enable only trusted plugins."))), fixed(d.sub(p.Description)))(g)
	}
	ready := !d.busy && !d.rpcBusy()
	status := d.tr("读取方法后，选择要调用的接口。", "List methods, then select one to call.")
	if d.output != "" {
		status = d.output
	}
	return col(8,
		fixed(row(8, fixed(d.title(d.tr("服务调用", "Service calls"))), grow(d.singleLine(p.Description, d.colors.Muted)), fixed(d.action("methods", d.tr("读取方法", "List methods"), false, ready, func() { d.request("") })))),
		fixed(d.sub(fmt.Sprintf(d.tr("已注册方法  ·  %d", "Methods  ·  %d"), len(d.methods)))),
		fixed(func(g C) D {
			if len(d.methods) == 0 {
				return d.label(d.tr("暂无方法", "No methods available"), 14, d.colors.Muted, false)(g)
			}
			g.Constraints.Min.Y = g.Dp(46)
			g.Constraints.Max.Y = g.Constraints.Min.Y
			return d.themedList(&d.methodList).Layout(g, len(d.methods), func(g C, i int) D {
				method := d.methods[i]
				return inset(2, 0, d.action("method:"+method, method, d.method == method, ready, func() {
					d.method = method
					d.output = d.tr("已选择  ", "Selected  ") + method
					d.outputList.Position = layout.Position{}
				}))(g)
			})
		}),
		fixed(row(8, grow(d.sub(d.tr("请求参数  /  JSON", "Parameters  /  JSON"))), fixed(d.action("call", d.tr("调用方法", "Call"), true, ready && d.method != "", func() { d.request(d.method) })))),
		fixed(func(g C) D {
			if !ready {
				g = g.Disabled()
			}
			g.Constraints.Min.Y = g.Dp(72)
			g.Constraints.Max.Y = g.Constraints.Min.Y
			return d.field(&d.params, "{}")(g)
		}),
		fixed(d.sub(d.tr("返回结果", "Response"))), grow(box(d.colors.Panel, 10, inset(12, 12, func(g C) D {
			return d.themedList(&d.outputList).Layout(g, 1, func(g C, _ int) D {
				l := material.Label(d.Theme, 14, status)
				l.Color = d.colors.Text
				l.State = &d.outputSelection
				l.Font = d.textFont(l.Font)
				return l.Layout(g)
			})
		}))),
	)(g)
}

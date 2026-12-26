package pages

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"aplaresearch/internal/link"
	"aplaresearch/internal/repository"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type pluginManager struct {
	search, path  widget.Editor
	query, detail string
	filter        int
	focusPath     bool
	form          link.Request
	serial        uint64
	problem       string
}

func Plugins() Page {
	var m pluginManager
	m.search.SingleLine, m.path.SingleLine = true, true
	return Page{ID: "apla.plugins", Title: "插件管理", Description: "安装和更新插件，查看内置插件的公开方法，调用外部服务。", Draw: m.draw}
}

func (m *pluginManager) draw(g C, d *Desktop) D {
	if d.pickingPackage() {
		m.focusPath = true
		return d.packageBrowser(g)
	}
	if m.form.Op != "" && d.pluginModal == nil {
		m.closeForm(d)
	}
	if m.serial != d.packageSerial {
		m.serial = d.packageSerial
		if m.form.Op != "" && m.form.Op == d.packageOp {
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
		m.detail = ""
		m.closeForm(d)
	}
	return m.content(g, d)
}

func (m *pluginManager) closeForm(d *Desktop) {
	m.form = link.Request{}
	m.path = widget.Editor{SingleLine: true}
	m.focusPath = false
	d.pluginModal = nil
}

func (d *Desktop) pluginTarget() string {
	if d.disconnected {
		return "内核已断开"
	}
	platform := "平台未知"
	if e := d.connectionFor(d.client); e != nil && e.snapshot != nil && e.snapshot.Platform != "" {
		platform = e.snapshot.Platform
	}
	return "当前内核  ·  " + platform + "  ·  " + d.endpoint
}

func (m *pluginManager) content(g C, d *Desktop) D {
	ready := !d.busy && !d.rpcBusy() && !d.disconnected && m.form.Op == ""
	if m.detail != "" {
		p := d.current()
		header := row(10,
			fixed(d.action("plugin.back", "返回插件列表", false, m.form.Op == "", func() { m.detail = "" })),
			grow(d.singleLine(p.Name, ink)), fixed(m.actions(d, p, ready)),
		)
		content := []layout.FlexChild{fixed(header), fixed(d.singleLine(d.pluginTarget()+"  ·  "+pluginMeta(p), quiet)), fixed(rule)}
		if d.warning != "" && d.warning != m.problem {
			content = append(content, fixed(d.singleLine(d.warning, rust)))
		}
		return col(10, append(content, grow(d.console))...)(g)
	}
	for _, more := m.search.Update(g); more; _, more = m.search.Update(g) {
	}
	query := strings.ToLower(strings.TrimSpace(m.search.Text()))
	if query != m.query {
		m.query = query
		d.detailList.Position = layout.Position{}
	}
	var filters []layout.FlexChild
	for i, label := range []string{"全部", "已启用", "已停用"} {
		selected := m.filter == i
		tab := inset(12, 5, d.label(label, 13, quiet, false))
		if selected {
			tab = box(white, 6, inset(12, 5, d.label(label, 13, ink, true)))
		}
		filters = append(filters, fixed(d.pluginButton("plugin.filter:"+label, label, m.form.Op == "", tab, func() {
			m.filter = i
			d.detailList.Position = layout.Position{}
		})))
	}
	segments := box(rgb(0xeeeeef), 8, inset(3, 3, row(1, filters...)))
	search := func(g C) D {
		return layout.E.Layout(g, func(g C) D {
			g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(232))
			g.Constraints.Min.X = g.Constraints.Max.X
			return d.field(&m.search, "搜索插件")(g)
		})
	}
	install := d.packageButton("plugin.install", "＋ 安装插件", ready, func() { m.openForm(d, "install", "") })
	return col(14,
		fixed(row(10, fixed(d.title("插件管理")), grow(d.singleLine(d.pluginTarget(), quiet)))),
		fixed(row(12, fixed(segments), grow(search), fixed(install))),
		grow(m.list(d, ready)),
		fixed(rule),
		fixed(row(10, grow(d.singleLine("插件包须匹配当前内核的操作系统和架构。请只启用可信来源的插件。", quiet)),
			fixed(d.action("plugin.scan", "重新扫描", false, ready, d.Refresh)))),
	)(g)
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
					return box(color.NRGBA{A: 12}, 7, child)(g)
				}
			}
			return child(g)
		})
	}
}

func (d *Desktop) packageButton(id, caption string, enabled bool, click func()) W {
	bg, fg := rgb(0xf5b642), rgb(0x35230a)
	if !enabled {
		bg, fg = rgb(0xf9e7c1), rgb(0x9c845b)
	}
	return d.pluginButton(id, caption, enabled, box(bg, 8, inset(14, 8, d.label(caption, 13, fg, true))), click)
}

func (m *pluginManager) openForm(d *Desktop, op, id string) {
	d.pluginModal = func(g C) D {
		paint.Fill(g.Ops, color.NRGBA{A: 80})
		event.Op(g.Ops, m)
		return layout.Center.Layout(g, func(g C) D {
			g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(504))
			g.Constraints.Min.X = g.Constraints.Max.X
			return m.confirmation(g, d)
		})
	}
	m.form = link.Request{Op: op, ID: id}
	m.problem = ""
	m.focusPath = op != "uninstall"
}

func (m *pluginManager) confirmation(g C, d *Desktop) D {
	op, id := m.form.Op, m.form.ID
	ready := !d.busy && !d.rpcBusy() && !d.disconnected
	accept := ready
	title, caption := "安装插件", "安装"
	var input W
	if op == "uninstall" {
		title, caption = "卸载插件 · "+id, "卸载"
		input = d.label("将从当前内核所在的主机移除插件包，保留数据和日志。", 13, rust, false)
	} else {
		if op == "update" {
			title, caption = "更新插件 · "+id, "更新"
		}
		if d.busy || d.rpcBusy() {
			g = g.Disabled()
		}
		for _, more := m.path.Update(g); more; _, more = m.path.Update(g) {
		}
		accept = ready && directoryInput(d.endpoint, m.path.Text()) != ""
		directory := "本地目录"
		if d.endpoint != "本机" {
			directory = "远端目录（Linux）"
		}
		browse := d.pluginButton("plugin.browse", "选择目录", ready, box(paper, 7, inset(10, 9, glyph(folderIcon, 18, quiet))), func() {
			d.pickPackage(m.path.SetText)
		})
		input = col(8,
			fixed(d.label("来源", 13, ink, true)),
			fixed(row(8, grow(d.field(&m.path, directoryHint(d.endpoint)+"，或 HTTPS Git 仓库地址")), fixed(browse))),
			fixed(d.sub("选择"+directory+"，或输入可匿名访问的 HTTPS Git 仓库地址。")),
			fixed(d.sub("预制包须匹配当前内核的操作系统和架构。请将 plugin.json 和可执行入口放在所选目录或仓库默认分支的根目录。安装和更新时不会构建。")),
		)
	}
	children := []layout.FlexChild{fixed(d.title(title)), fixed(d.singleLine(d.pluginTarget(), quiet)), fixed(input)}
	if m.problem != "" {
		children = append(children, fixed(func(g C) D {
			label := material.Label(d.Theme, 13, m.problem)
			label.Color, label.MaxLines = rust, 4
			return label.Layout(g)
		}))
	}
	children = append(children, fixed(row(8, grow(layout.Spacer{}.Layout),
		fixed(d.action("plugin.cancel", "取消", false, !d.busy, func() { m.closeForm(d) })),
		fixed(d.packageButton("plugin.confirm:"+op+":"+id, caption, accept, func() {
			req := m.form
			req.Path = directoryInput(d.endpoint, m.path.Text())
			if link.IsRepository(req) {
				if err := repository.ValidateURL(req.Path); err != nil {
					// Discard any pasted credentials, including the editor's undo history.
					m.path = widget.Editor{SingleLine: true}
					m.focusPath = true
					m.problem = err.Error()
					return
				}
			}
			m.problem = ""
			m.form = req
			d.manage(req)
		})),
	)))
	dims := box(white, 16, inset(24, 22, col(14, children...)))(g)
	if m.focusPath {
		g.Execute(key.FocusCmd{Tag: &m.path})
		m.focusPath = false
	}
	return dims
}

func pluginMeta(p link.Plugin) string {
	meta := p.ID
	if p.Version != "" {
		meta += "  ·  " + p.Version
	}
	if p.Protocol != "" {
		meta += "  ·  " + p.Protocol
	}
	return meta
}

func (m *pluginManager) actions(d *Desktop, p link.Plugin, ready bool) W {
	caption, status, fg := "启用", "已停用", quiet
	if p.Enabled {
		caption, status, fg = "停用", "已启用", teal
	}
	return row(6, fixed(d.label(status, 13, fg, false)),
		fixed(d.action("plugin.enable:"+p.ID, caption, false, ready, func() {
			d.manage(link.Request{Op: "enable", ID: p.ID, Enabled: !p.Enabled})
		})),
		fixed(d.action("plugin.update:"+p.ID, "更新", false, ready && !p.Enabled, func() { m.openForm(d, "update", p.ID) })),
		fixed(d.action("plugin.remove:"+p.ID, "卸载", false, ready && !p.Enabled, func() { m.openForm(d, "uninstall", p.ID) })),
	)
}

func (m *pluginManager) list(d *Desktop, ready bool) W {
	match := func(id, name, desc string, enabled bool) bool {
		if m.filter == 1 && !enabled || m.filter == 2 && enabled {
			return false
		}
		return strings.Contains(strings.ToLower(id+" "+name+" "+desc), m.query)
	}
	var external, system, storage []W
	for _, p := range d.plugins {
		if match(p.ID, p.Name, p.Description, p.Enabled) {
			external = append(external, m.card(d, p, ready))
		}
	}
	for _, page := range d.pages {
		methods := publicMethods(page.ID)
		if match(page.ID, page.Title, page.Description+" "+strings.Join(methods, " "), true) {
			system = append(system, d.systemCard(page, methods))
		}
	}
	for _, method := range publicMethods("apla.storage") {
		title := "插件存储"
		if match(method, title, methodDescriptions[method], true) {
			storage = append(storage, d.systemCard(Page{ID: "apla.storage", Title: title}, []string{method}))
		}
	}
	return func(g C) D {
		columns := min(3, max(1, g.Constraints.Max.X/g.Dp(264)))
		var rows []W
		if d.warning != "" && d.warning != m.problem {
			rows = append(rows, d.label(d.warning, 13, rust, false))
		}
		add := func(title string, cards []W) {
			if len(cards) == 0 {
				return
			}
			rows = append(rows, d.label(fmt.Sprintf("%s  ·  %d", title, len(cards)), 13, quiet, true))
			for start := 0; start < len(cards); start += columns {
				var cells []layout.FlexChild
				for i := start; i < start+columns; i++ {
					cell := layout.Spacer{}.Layout
					if i < len(cards) {
						cell = cards[i]
					}
					cells = append(cells, grow(cell))
				}
				rows = append(rows, row(10, cells...))
			}
		}
		add("外部插件", external)
		add("系统内置 · 公开方法", system)
		add("插件存储 · 公开方法", storage)
		if len(external)+len(system)+len(storage) == 0 {
			rows = append(rows, d.sub("没有匹配的插件。"))
		}
		return material.List(d.Theme, &d.detailList).Layout(g, len(rows), func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			return inset(0, 5, rows[i])(g)
		})
	}
}

var methodDescriptions = map[string]string{
	"apla.workspace.current": "获取本次调用所属的工作区目录。",
	"apla.layout.get":        "查看工作台各栏是否显示及其宽度。",
	"apla.settings.get":      "读取本机的启动和通知偏好。",
	"apla.plugins.list":      "查看本次调用所在内核的插件列表和启用状态。",
	"apla.connection.status": "查看本次调用的内核连接状态，区分本机与远端。",
	"apla.notification.show": "向通知中心发送一条消息。",
	"apla.storage.get":       "按键读取本插件的全局或工作区数据。",
	"apla.storage.set":       "将 JSON 值保存到当前内核的 SQLite 数据库。",
	"apla.storage.delete":    "删除指定范围内的一个键。",
	"apla.storage.keys":      "列出指定范围内本插件的键。",
}

func (d *Desktop) systemCard(page Page, methods []string) W {
	icon := toolIcons[page.ID]
	if icon == nil {
		icon = toolIcons["apla.plugins"]
	}
	header := row(8, fixed(glyph(icon, 16, quiet)), grow(d.label(page.Title, 14, ink, true)))
	lines := []layout.FlexChild{fixed(header)}
	for _, method := range methods {
		lines = append(lines, fixed(d.label(method, 13, teal, false)), fixed(d.sub(methodDescriptions[method])))
	}
	return box(paper, 12, inset(12, 10, col(4, lines...)))
}

func (m *pluginManager) card(d *Desktop, p link.Plugin, ready bool) W {
	icon := toolIcons["apla.plugins"]
	desc := p.Description
	if desc == "" {
		desc = pluginMeta(p)
	}
	title := func(g C) D {
		label := material.Label(d.Theme, 14, p.Name)
		label.Font.Weight, label.MaxLines, label.Color = font.Medium, 1, ink
		return label.Layout(g)
	}
	info := col(4, fixed(title), fixed(d.singleLine(desc, quiet)))
	left := inset(12, 14, row(10, fixed(box(white, 8, inset(7, 7, glyph(icon, 18, quiet)))), grow(info)))
	switchControl := func(g C) D {
		semantic.Switch.Add(g.Ops)
		semantic.SelectedOp(p.Enabled).Add(g.Ops)
		semantic.EnabledOp(ready).Add(g.Ops)
		track, align := rgb(0xc9cbd1), layout.W
		if p.Enabled {
			track, align = rgb(0x3db87b), layout.E
		}
		g.Constraints = layout.Exact(image.Pt(g.Dp(32), g.Dp(18)))
		fill(g, track, 9)
		return align.Layout(g, inset(2, 2, box(white, 7, layout.Spacer{Width: 14, Height: 14}.Layout)))
	}
	right := inset(10, 10, switchControl)
	canView := !d.busy && m.form.Op == "" && (!d.rpcBusy() || p.ID == d.selected)
	left = d.pluginButton("plugin.pick:"+p.ID, p.Name+" 详情", canView, left, func() {
		m.detail = p.ID
		if d.selected != p.ID {
			d.selected = p.ID
			d.reset()
		}
	})
	right = d.pluginButton("plugin.enable:"+p.ID, "启用 "+p.Name, ready, right, func() {
		d.manage(link.Request{Op: "enable", ID: p.ID, Enabled: !p.Enabled})
	})
	return box(paper, 12, row(0, grow(left), fixed(right)))
}

func (d *Desktop) console(g C) D {
	p := d.current()
	if d.disconnected || p.Protocol == "stream" || !p.Enabled {
		msg := "启用插件后即可读取并调用服务。"
		switch {
		case d.disconnected:
			msg = "内核已断开，请先恢复连接。"
		case p.Protocol == "stream":
			msg = "此插件提供双向字节流。启用后，Go 页面可通过 Desktop.OpenStream 连接。"
		}
		return col(12, fixed(d.title("插件服务")), fixed(d.sub(msg)),
			fixed(d.sub("插件以内核账户的权限运行。请仅启用可信来源的插件。")), fixed(d.sub(p.Description)))(g)
	}
	ready := !d.busy && !d.rpcBusy()
	status := "读取方法后，选择要调用的接口。"
	if d.output != "" {
		status = d.output
	}
	return col(8,
		fixed(row(8, fixed(d.title("服务调用")), grow(d.singleLine(p.Description, quiet)), fixed(d.action("methods", "读取方法", false, ready, func() { d.request("") })))),
		fixed(d.sub(fmt.Sprintf("已注册方法  ·  %d", len(d.methods)))),
		fixed(func(g C) D {
			if len(d.methods) == 0 {
				return d.label("暂无方法", 14, quiet, false)(g)
			}
			g.Constraints.Min.Y = g.Dp(46)
			g.Constraints.Max.Y = g.Constraints.Min.Y
			return material.List(d.Theme, &d.methodList).Layout(g, len(d.methods), func(g C, i int) D {
				method := d.methods[i]
				return inset(2, 0, d.action("method:"+method, method, d.method == method, ready, func() {
					d.method = method
					d.output = "已选择  " + method
					d.outputList.Position = layout.Position{}
				}))(g)
			})
		}),
		fixed(row(8, grow(d.sub("请求参数  /  JSON")), fixed(d.action("call", "调用方法", true, ready && d.method != "", func() { d.request(d.method) })))),
		fixed(func(g C) D {
			if !ready {
				g = g.Disabled()
			}
			g.Constraints.Min.Y = g.Dp(72)
			g.Constraints.Max.Y = g.Constraints.Min.Y
			return d.field(&d.params, "{}")(g)
		}),
		fixed(d.sub("返回结果")), grow(box(paper, 10, inset(12, 12, func(g C) D {
			return material.List(d.Theme, &d.outputList).Layout(g, 1, func(g C, _ int) D {
				l := material.Label(d.Theme, 14, status)
				l.Color = ink
				l.State = &d.outputSelection
				return l.Layout(g)
			})
		}))),
	)(g)
}

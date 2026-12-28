package pages

import (
	"context"

	"aplaresearch/internal/link"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Platforms without a native picker use the same directory browser as SSH.
var nativeFolder func(context.Context) (string, error)

// A new connection must finish authentication before opening the directory browser.
type workspaceIntent struct {
	endpoint string
}

type pickerState struct {
	targets   *widget.List
	client    *link.Client
	workspace string
	onPackage func(string)
	dir       link.Directory
	address   widget.Editor
	requested string
	problem   string
	pending   chan folderResult
	cancel    context.CancelFunc
	list      widget.List
}

type folderResult struct {
	dir    link.Directory
	native bool
	err    error
}

func (d *Desktop) pickFolder() { d.startPicker(nil) }

func (d *Desktop) chooseWorkspaceTarget() {
	if d.busy || d.settings || d.picker.client != nil {
		return
	}
	d.revealWorkspace()
	d.picker.targets = &widget.List{List: layout.List{Axis: layout.Vertical}}
}

func (d *Desktop) cancelWorkspaceIntent() { d.intent = workspaceIntent{} }

func (d *Desktop) workspaceConnected() {
	endpoint := d.intent.endpoint
	d.cancelWorkspaceIntent()
	if endpoint != "" && endpoint == d.endpoint && d.settings && d.section == "apla.connection" {
		d.pickFolder()
	}
}

func (d *Desktop) selectWorkspaceTarget(endpoint string, index int) {
	if d.picker.targets == nil || d.settings || d.busy {
		return
	}
	d.clearPicker()
	if d.activateEndpoint(endpoint) {
		d.pickFolder()
		return
	}
	if index == -2 {
		d.notify(endpoint+d.tr(" 已断开，请先在设置中添加服务器。", " disconnected. Add the server in Settings first."), true)
		return
	}
	d.show("apla.connection")
	d.intent = workspaceIntent{endpoint: endpoint}
	d.connectServer(index)
}

func (d *Desktop) workspaceTargets(g C) D {
	list := d.picker.targets
	target := func(index int, endpoint, name string) W {
		icon := toolIcons["apla.connection"]
		if endpoint == "本机" {
			icon = hostIcon
		}
		display := d.connectionLabel(endpoint)
		label := d.sub(display)
		if name != "" {
			label = col(3, fixed(d.singleLine(name, d.colors.Text)), fixed(label))
		}
		client := d.endpointClient(endpoint)
		active := client != nil && client == d.client
		parts := []layout.FlexChild{fixed(glyph(icon, 18, d.colors.Accent)), grow(label)}
		switch {
		case active:
			parts = append(parts, fixed(d.label(d.tr("当前内核", "Current"), 12, d.colors.Accent, true)))
		case client != nil:
			parts = append(parts, fixed(d.label(d.tr("已连接", "Connected"), 12, d.colors.Accent, false)))
		default:
			parts = append(parts, fixed(d.label(d.tr("未连接", "Offline"), 12, d.colors.Muted, false)))
		}
		content := inset(10, 10, row(8, parts...))
		if active {
			content = box(d.colors.Selection, 8, content)
		}
		return d.navButton("workspace:target:"+endpoint, display, active, content, func() {
			d.selectWorkspaceTarget(endpoint, index)
		})
	}
	rows := []W{target(-1, "本机", "")}
	for i, p := range d.prefs.Servers {
		rows = append(rows, target(i, sshPrefix+p.address(), p.Name))
	}
	for _, endpoint := range d.unlistedSSH() {
		rows = append(rows, target(-2, endpoint, ""))
	}
	if len(d.prefs.Servers) == 0 {
		rows = append(rows, inset(10, 10, d.sub(d.tr("可通过下方的“添加或管理 SSH 服务器”保存新主机。", "Use “Manage SSH servers” below to add a host."))))
	}
	targets := func(g C) D {
		return d.themedList(list).Layout(g, len(rows), func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			return rows[i](g)
		})
	}
	return col(12,
		fixed(row(8, grow(d.title(d.tr("选择文件夹所在的主机", "Choose a host"))), fixed(d.action("workspace:cancel", d.tr("取消", "Cancel"), false, true, d.clearPicker)))),
		fixed(d.sub(d.tr("可浏览本机或远端 Linux 主机的文件夹。切换主机会保留其他连接和工作区。", "Browse local or remote Linux folders. Switching hosts keeps other connections and workspaces open."))),
		fixed(d.rule), grow(targets), fixed(d.rule),
		fixed(row(0, fixed(d.action("workspace:servers", d.tr("添加或管理 SSH 服务器", "Manage SSH servers"), false, !d.busy, func() {
			d.clearPicker()
			d.show("apla.connection")
		})))),
	)(g)
}

func (d *Desktop) pickPackage(callback func(string)) {
	if callback != nil && d.settings && d.section == "apla.plugins" {
		d.startPicker(callback)
	}
}

func (d *Desktop) pickingPackage() bool { return d.picker.onPackage != nil }

func (d *Desktop) startPicker(onPackage func(string)) {
	if d.disconnected || d.busy || d.client == nil || d.picker.client != nil {
		return
	}
	if onPackage == nil {
		d.revealWorkspace()
	}
	d.picker = pickerState{client: d.client, workspace: d.workspace, onPackage: onPackage}
	d.picker.list.Axis = layout.Vertical
	d.picker.address.SingleLine, d.picker.address.Submit = true, true
	d.browseFolder("")
}

func (d *Desktop) browseFolder(folder string) {
	p := &d.picker
	if p.client == nil || p.pending != nil {
		return
	}
	client := p.client
	ctx, cancel := context.WithCancel(d.ctx)
	done := make(chan folderResult, 1)
	p.pending, p.cancel, p.requested, p.problem = done, cancel, folder, ""
	choose := nativeFolder
	native := d.endpoint == "本机" && choose != nil
	go func() {
		result := folderResult{native: native}
		if native {
			result.dir.Path, result.err = choose(ctx)
		} else {
			result.dir, result.err = client.Browse(ctx, folder)
		}
		if ctx.Err() == nil {
			done <- result
			d.invalidate()
		}
	}()
}

func (d *Desktop) clearPicker() {
	if d.picker.cancel != nil {
		d.picker.cancel()
	}
	d.picker = pickerState{}
}

func (d *Desktop) finishPicker(folder string) {
	if d.picker.client == nil {
		return
	}
	onPackage := d.picker.onPackage
	d.clearPicker()
	if folder == "" || d.busy {
		return
	}
	if onPackage != nil {
		onPackage(folder)
		return
	}
	d.manage(link.Request{Op: "workspace.open", Path: folder})
}

func (d *Desktop) processPicker() {
	p := &d.picker
	if p.targets != nil && d.settings {
		d.clearPicker()
	}
	if p.client == nil {
		return
	}
	leftPage := d.settings != d.pickingPackage() || (d.settings && d.section != "apla.plugins")
	if d.client != p.client || d.disconnected || p.workspace != d.workspace || leftPage {
		d.clearPicker()
		return
	}
	select {
	case r := <-p.pending:
		p.cancel()
		p.cancel = nil
		p.pending = nil
		if r.native {
			if r.err != nil {
				d.clearPicker()
				d.notify(r.err.Error(), true)
			} else {
				d.finishPicker(r.dir.Path)
			}
			return
		}
		if r.err != nil {
			p.problem = r.err.Error()
			return
		}
		p.dir = r.dir
		p.address.SetText("")
		p.list.Position = layout.Position{}
	default:
	}
}

func (d *Desktop) packageBrowser(g C) D {
	if d.endpoint == "本机" && nativeFolder != nil {
		return layout.Center.Layout(g, row(12, fixed(d.sub(d.tr("正在选择插件目录…", "Choosing plugin folder…"))), fixed(d.action("picker:cancel", d.tr("取消", "Cancel"), false, true, d.clearPicker))))
	}
	return d.directoryBrowser(g)
}

func (d *Desktop) directoryBrowser(g C) D {
	title, confirm := d.tr("打开文件夹", "Open folder"), d.tr("打开此文件夹", "Open this folder")
	if d.pickingPackage() {
		title, confirm = d.tr("选择插件目录", "Select plugin folder"), d.tr("选择此目录", "Select folder")
	}
	p := &d.picker
	dir := p.dir
	ready := p.pending == nil && !d.busy
	p.address.ReadOnly = !ready
	for ev, ok := p.address.Update(g); ok; ev, ok = p.address.Update(g) {
		if submit, ok := ev.(widget.SubmitEvent); ok && ready {
			if folder := directoryInput(d.endpoint, submit.Text); folder != "" {
				d.browseFolder(folder)
				ready = false
			}
		}
	}
	address := directoryInput(d.endpoint, p.address.Text())
	rows := []layout.FlexChild{
		fixed(row(8, grow(d.title(title)), fixed(d.action("picker:cancel", d.tr("取消", "Cancel"), false, true, d.clearPicker)))),
		fixed(row(8, fixed(d.action("picker:home", d.tr("主目录", "Home"), false, ready, func() { d.browseFolder("~") })), fixed(d.action("picker:parent", d.tr("上一级", "Up"), false, ready && dir.Parent != "" && dir.Parent != dir.Path, func() { d.browseFolder(dir.Parent) })), grow(d.singleLine(d.connectionLabel(d.endpoint), d.colors.Muted)))),
		fixed(row(8, grow(d.field(&p.address, d.tr(directoryHint(d.endpoint), "Absolute path or ~"))), fixed(d.action("picker:go", d.tr("前往", "Go"), false, ready && address != "", func() { d.browseFolder(address) })))),
		fixed(d.rule),
	}
	if p.problem != "" {
		problem := material.Label(d.Theme, 13, p.problem)
		problem.MaxLines, problem.Color = 3, d.colors.Danger
		problem.Font = d.textFont(problem.Font)
		rows = append(rows, fixed(row(8, grow(problem.Layout), fixed(d.action("picker:retry", d.tr("重试", "Retry"), false, ready, func() { d.browseFolder(p.requested) })))))
	}
	rows = append(rows, grow(func(g C) D {
		if p.pending != nil {
			return layout.Center.Layout(g, d.sub(d.tr("正在读取文件夹…", "Loading folders…")))
		}
		if len(dir.Folders) == 0 && dir.Path != "" {
			return layout.Center.Layout(g, d.sub(d.tr("此目录没有子文件夹", "No subfolders")))
		}
		if !ready {
			g = g.Disabled()
		}
		return d.themedList(&p.list).Layout(g, len(dir.Folders), func(g C, i int) D {
			child := dir.Folders[i]
			g.Constraints.Min.X = g.Constraints.Max.X
			return d.navButton("picker:folder:"+child, child, false, inset(6, 9, row(8, fixed(glyph(folderIcon, 18, d.colors.Accent)), grow(d.singleLine(folderName(d.endpoint, child), d.colors.Text)))), func() {
				if ready {
					d.browseFolder(child)
				}
			})(g)
		})
	}), fixed(d.rule), fixed(row(8, grow(d.singleLine(dir.Path, d.colors.Muted)), fixed(d.action("picker:open", confirm, true, ready && address == "" && dir.Path != "", func() {
		d.finishPicker(dir.Path)
	})))))
	return col(12, rows...)(g)
}

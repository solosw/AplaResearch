package pages

import (
	"context"
	"fmt"
	"strings"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"gioui.org/layout"
	"gioui.org/widget"
)

func installedPlugin(plugins []link.Plugin, id string) link.Plugin {
	for _, p := range plugins {
		if p.ID == id {
			return p
		}
	}
	return link.Plugin{}
}

func (m *pluginManager) leaveSource() {
	if m.source == "official" {
		m.catalog.stop()
	}
	m.pending = nil
	m.preview = archivePreview{}
	m.source = ""
	m.selectedRelease = nil
	m.problem = ""
	m.form.Path = ""
	m.path = widget.Editor{SingleLine: true}
	m.focusPath = false
}

func (m *pluginManager) selectSource(d *Desktop, source string) {
	m.leaveSource()
	m.source = source
	if source != "official" {
		m.focusPath = source == "remote" && m.form.Op != "uninstall"
		return
	}
	m.releaseList.Axis = layout.Vertical
	m.releaseList.Position = layout.Position{}
	if m.catalog.done == nil && m.catalog.plugins == nil && m.catalog.err == nil {
		m.catalog.start(d)
	}
	if r := m.catalog.find(m.form.ID); m.canSelect(d, r) {
		m.selectedRelease = r
	}
}

func (m *pluginManager) sourceTabs(d *Desktop, ready bool) W {
	var tabs []layout.FlexChild
	for _, tab := range []struct{ key, title string }{
		{"official", d.tr("官方插件", "Official")}, {"remote", d.tr("远程 ZIP", "ZIP URL")},
	} {
		tabs = append(tabs, grow(d.action("plugin.source:"+tab.key, tab.title, m.source == tab.key, ready, func() {
			if tab.key != m.source {
				m.selectSource(d, tab.key)
			}
		})))
	}
	return row(6, tabs...)
}

func (m *pluginManager) sourceInput(d *Desktop) W {
	versionHint := d.tr("同 ID 仅在版本更高时升级。更新前请结束正在运行的任务。", "Updates require a newer version with the same ID. Finish active tasks first.")
	if m.form.Op == "update" {
		versionHint = d.tr("旧包未标明版本。请选择同 ID 且带有效版本号的新包。", "Installed version unknown. Choose a package with the same ID and a valid version.")
		if version := installedPlugin(d.plugins, m.form.ID).Version; version != "" {
			versionHint = fmt.Sprintf(d.tr("已装版本 %s。请选择同 ID、版本更高的插件包。", "Installed · %s. Choose a newer package with the same ID."), version)
		}
	}
	input := d.field(&m.path, d.tr("输入 ZIP 文件的 HTTPS 下载地址", "HTTPS URL for the ZIP file"))
	hint := d.tr("请使用无需登录的 HTTPS 直链，勿包含凭据。由桌面下载后传给当前内核。", "Use a public HTTPS link without credentials. The desktop sends the ZIP to the current core.")
	return col(8, fixed(input), fixed(d.sub(hint)),
		fixed(d.sub(d.tr("预制包根目录须有带版本号的 plugin.json。主题只需这一个文件，其他插件还需匹配当前内核的可执行入口。", "Include a versioned plugin.json at the package root. Themes need only this file. Other plugins also need an executable for the current core."))),
		fixed(d.sub(versionHint)))
}

func (m *pluginManager) submit(d *Desktop) {
	req := m.form
	if req.Op == "uninstall" {
		m.submitted = req.Op
		d.manage(req)
		return
	}
	// Replacing an editor unregisters its views in every workspace on this core.
	// A URL install has no known ID until the core opens the downloaded ZIP.
	id := req.ID
	if m.selectedRelease != nil {
		id = m.selectedRelease.ID
	} else if m.source == "drop" {
		id = m.preview.plugin.ID
	}
	if id != "" {
		for _, w := range d.sessions {
			if w.client == d.client && w.hasPendingFiles(id) {
				m.problem = d.tr("请先完成文件操作并保存修改：", "Finish file operations and save changes in ") + w.path
				return
			}
		}
	}
	source := strings.TrimSpace(m.path.Text())
	switch m.source {
	case "official":
		r := m.selectedRelease
		if !m.canSelect(d, r) {
			return
		}
		if installedPlugin(d.plugins, r.ID).ID != "" {
			req.Op, req.ID = "update", r.ID
		}
		m.problem = ""
		d.manageArchive(req, "", r)
	case "drop":
		p := m.preview
		if p.plugin.ID == "" || p.owner == nil || p.owner != d.active || d.busy || d.disconnected {
			return
		}
		req.ID, req.ArchiveVersion = p.plugin.ID, p.plugin.Version
		d.runManagement(p.owner, req.Op, false, func() (*link.Snapshot, error) {
			return p.upload(req)
		})
	case "remote":
		if err := releases.ValidateURL(source); err != nil {
			m.problem = d.tr(err.Error(), "Use an HTTPS download URL without credentials or a fragment.")
			// Clear credentials from the editor's undo history as well.
			m.path = widget.Editor{SingleLine: true}
			m.focusPath = true
			return
		}
		m.problem = ""
		d.manageArchive(req, source, nil)
	}
	m.submitted = req.Op
}

// Each workspace owns a Plugins page. Only its draw loop consumes this channel.
type releaseCatalog struct {
	plugins []releases.Plugin
	err     error
	done    <-chan releaseResult
	cancel  context.CancelFunc
	list    func(context.Context) ([]releases.Plugin, error)
}

type releaseResult struct {
	plugins []releases.Plugin
	err     error
}

func (c *releaseCatalog) start(d *Desktop) {
	ctx := d.ctx
	if d.active != nil {
		ctx = d.active.ctx
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan releaseResult, 1)
	c.done, c.cancel, c.err, c.plugins = done, cancel, nil, nil
	list := c.list
	if list == nil {
		list = releases.List
	}
	go func() {
		defer cancel()
		plugins, err := list(ctx)
		if ctx.Err() == nil {
			done <- releaseResult{plugins, err}
			d.invalidate()
		}
	}()
}

func (c *releaseCatalog) stop() {
	if c.cancel != nil {
		c.cancel()
	}
	c.cancel, c.done = nil, nil
}

func (c *releaseCatalog) receive() {
	select {
	case result := <-c.done:
		c.stop()
		c.err = result.err
		if result.err == nil {
			c.plugins = result.plugins
			if c.plugins == nil {
				c.plugins = []releases.Plugin{}
			}
		}
	default:
	}
}

func (c *releaseCatalog) find(id string) *releases.Plugin {
	for i := range c.plugins {
		if c.plugins[i].ID == id {
			return &c.plugins[i]
		}
	}
	return nil
}

func (c *releaseCatalog) checkButton(d *Desktop, ready bool) W {
	label := d.tr("检查更新", "Check for updates")
	if c.done != nil {
		label = d.tr("取消检查", "Cancel check")
	} else if c.err != nil || c.plugins != nil && len(c.plugins) == 0 {
		label = d.tr("重试检查", "Retry")
	}
	return d.action("plugin.check", label, false, ready, func() {
		if c.done != nil {
			c.stop()
		} else {
			c.start(d)
		}
	})
}

func (c *releaseCatalog) summary(d *Desktop) W {
	text := d.tr("主题包可跨平台使用。可执行插件须匹配当前内核的系统和架构，请只启用可信插件。", "Themes work on all platforms. Use trusted plugins built for the core’s OS and CPU.")
	fg := d.colors.Muted
	switch {
	case c.done != nil:
		text = d.tr("正在检查 GitHub Releases…", "Checking GitHub Releases…")
	case c.err != nil:
		text, fg = d.tr("官方列表加载失败，请检查网络后重试。", "Couldn’t load the catalog. Check your connection and retry."), d.colors.Danger
	case c.plugins != nil && len(c.plugins) == 0:
		text = d.tr("官方列表为空，可稍后重试。", "The catalog is empty. Try again later.")
	case c.plugins != nil:
		count := 0
		for _, p := range d.plugins {
			if r := c.find(p.ID); r != nil && r.NewerThan(p.Version) {
				count++
			}
		}
		text = d.tr("已检查官方插件，暂无更新。", "Official plugins are up to date.")
		if count > 0 {
			text, fg = fmt.Sprintf(d.tr("有 %d 个插件可更新。", "Updates available · %d."), count), d.colors.Accent
		}
	}
	return d.singleLine(text, fg)
}

func (m *pluginManager) versionStatus(d *Desktop, p link.Plugin) W {
	version, fg := p.Version, d.colors.Muted
	if version == "" {
		version = d.tr("未标明版本", "Unversioned")
	}
	if r := m.catalog.find(p.ID); r != nil {
		if r.NewerThan(p.Version) {
			version, fg = version+" → "+r.Version, d.colors.Accent
		} else {
			version += d.tr(" · 无更新", " · Current")
		}
	}
	return d.singleLine(version, fg)
}

func (m *pluginManager) canSelect(d *Desktop, r *releases.Plugin) bool {
	if r == nil || m.catalog.find(r.ID) != r || m.form.ID != "" && m.form.ID != r.ID {
		return false
	}
	p := installedPlugin(d.plugins, r.ID)
	if p.ID == "" {
		return m.form.Op == "install"
	}
	return r.NewerThan(p.Version)
}

func (m *pluginManager) officialSource(d *Desktop, ready bool) W {
	c := &m.catalog
	refresh := d.tr("刷新", "Refresh")
	if c.done != nil {
		refresh = d.tr("取消加载", "Cancel")
	} else if len(c.plugins) == 0 {
		refresh = d.tr("重试", "Retry")
	}
	toolbar := row(8, grow(d.singleLine(d.tr("官方插件 · GitHub Releases", "Official plugins · GitHub Releases"), d.colors.Text)), fixed(d.action("plugin.releases.refresh", refresh, false, ready, func() {
		m.selectedRelease, m.problem = nil, ""
		m.releaseList.Position = layout.Position{}
		if c.done != nil {
			c.stop()
		} else {
			c.start(d)
		}
	})))
	var items []*releases.Plugin
	for i := range c.plugins {
		if m.form.ID == "" || c.plugins[i].ID == m.form.ID {
			items = append(items, &c.plugins[i])
		}
	}
	var body W
	switch {
	case c.done != nil:
		body = d.sub(d.tr("正在加载官方插件…", "Loading official plugins…"))
	case c.err != nil:
		body = d.label(d.tr("官方列表加载失败，请检查网络后重试。", "Couldn’t load the catalog. Check your connection and retry. ")+c.err.Error(), 13, d.colors.Danger, false)
	case c.plugins == nil:
		body = d.sub(d.tr("已取消加载，可重试。", "Loading canceled. Try again."))
	case len(c.plugins) == 0:
		body = d.sub(d.tr("官方列表为空，可稍后重试。", "The catalog is empty. Try again later."))
	case len(items) == 0:
		body = d.sub(d.tr("官方列表没有同 ID 的插件，请刷新或选择其他来源。", "No matching ID in the catalog. Refresh or choose another source."))
	default:
		body = func(g C) D {
			return d.themedList(&m.releaseList).Layout(g, len(items), func(g C, i int) D {
				r := items[i]
				p := installedPlugin(d.plugins, r.ID)
				status := d.tr("可安装", "Available")
				if p.ID != "" {
					switch {
					case !r.NewerThan(p.Version):
						status = d.tr("无更新 · 官方版本未高于已装版本 ", "No update · Installed ") + p.Version
					default:
						status = d.tr("可更新 · 已装 ", "Update available · Installed ") + p.Version
					}
				}
				bg := d.colors.Panel
				if m.selectedRelease == r {
					bg = d.colors.Selection
					status = d.tr("已选择 · ", "Selected · ") + status
				}
				title := row(8, grow(d.singleLine(r.Name, d.colors.Text)), fixed(d.singleLine(r.ID+" · "+r.Version, d.colors.Muted)))
				detail := col(3, fixed(title), fixed(d.singleLine(r.Description, d.colors.Muted)), fixed(d.singleLine(status, d.colors.Text)))
				item := d.pluginButton("plugin.release:"+r.ID, r.ID+" "+r.Version+" "+status, ready && m.canSelect(d, r), inset(12, 8, row(10, fixed(d.pluginBadge(link.Plugin{ID: r.ID, Icon: r.Icon})), grow(detail))), func() {
					m.selectedRelease, m.problem = r, ""
				})
				g.Constraints.Min.X = g.Constraints.Max.X
				return inset(0, 3, box(bg, 8, item))(g)
			})
		}
	}
	return col(6, fixed(toolbar), grow(body))
}

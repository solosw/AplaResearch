package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/layout"
)

type settingsRequest struct {
	bound    context.Context
	language string
	cancel   context.CancelFunc
	done     chan settingsResult
	err      error
}

type settingsResult struct {
	raw json.RawMessage
	err error
}

func (m *pluginManager) selectSection(section string) {
	if m.loading != nil {
		m.loading.cancel()
		m.loading = nil
	}
	if m.processes != nil {
		m.processes.cancel()
		m.processes = nil
	}
	m.section = section
	m.detailBody.Position = layout.Position{}
}

func (m *pluginManager) leaveDetail() {
	m.detail = ""
	m.selectSection("")
}

func (m *pluginManager) detailPage(g C, d *Desktop, p link.Plugin, ready bool) D {
	name, desc := d.pluginCopy(p)
	back := d.pluginButton("plugin.back", d.tr("返回插件列表", "Back to plugins"), m.form.Op == "", inset(7, 8, glyph(pluginBackIcon, 20, d.colors.Text)), m.leaveDetail)
	title := col(4, fixed(row(10, grow(d.pluginHeading(name)), fixed(m.versionStatus(d, p)))), fixed(d.singleLine(desc, d.colors.Muted)))
	header := row(10, fixed(back), fixed(d.pluginBadge(p)), grow(title), fixed(m.toggle(d, p, ready)))
	showProcesses := p.Persistent && p.Protocol == "jsonrpc"
	if m.section == "processes" && !showProcesses {
		m.selectSection("settings")
	}
	var tabs []layout.FlexChild
	for _, tab := range []struct{ id, caption string }{
		{"settings", d.tr("设置", "Settings")}, {"usage", d.tr("使用指南", "Usage")},
		{"processes", d.tr("进程", "Processes")}, {"advanced", d.tr("高级", "Advanced")},
	} {
		if tab.id == "processes" && !showProcesses {
			continue
		}
		if tab.id == "advanced" && p.Protocol != "jsonrpc" && p.Protocol != "" {
			continue
		}
		selected := tab.id == m.section || m.section == "" && tab.id == "settings"
		body := inset(10, 6, d.label(tab.caption, 13, d.colors.Muted, false))
		if selected {
			body = box(d.colors.Selection, 7, inset(10, 6, d.label(tab.caption, 13, d.colors.Text, true)))
		}
		tabs = append(tabs, fixed(d.pluginButton("plugin."+tab.id, tab.caption, m.form.Op == "", body, func() { m.selectSection(tab.id) })))
	}
	actions := m.packageActions(d, p, ready)
	nav := row(4, tabs...)
	if showProcesses && g.Constraints.Max.X < g.Sp(360) {
		nav = col(4, fixed(row(4, tabs[:2]...)), fixed(row(4, tabs[2:]...)))
	}
	bar := row(6, grow(nav), fixed(actions))
	if g.Constraints.Max.X < g.Sp(440) || showProcesses && g.Constraints.Max.X < g.Sp(550) {
		bar = col(4, fixed(nav), fixed(actions))
	}
	children := []layout.FlexChild{fixed(header)}
	if len(p.Dependencies) > 0 {
		children = append(children, fixed(d.singleLine(d.tr("依赖 · ", "Requires · ")+strings.Join(p.Dependencies, ", "), d.colors.Muted)))
	}
	var dependents []string
	for _, other := range d.plugins {
		if slices.Contains(other.Dependencies, p.ID) {
			dependents = append(dependents, other.ID)
		}
	}
	if len(dependents) > 0 {
		children = append(children, fixed(d.singleLine(d.tr("被依赖 · ", "Required by · ")+strings.Join(dependents, ", "), d.colors.Muted)))
	}
	children = append(children, fixed(bar), fixed(d.rule))
	if d.warning != "" && d.warning != m.problem {
		children = append(children, fixed(d.label(d.warning, 13, d.colors.Danger, false)))
	}
	children = append(children, grow(func(g C) D {
		if m.detail == "" {
			return D{}
		}
		switch m.section {
		case "advanced":
			return d.console(g)
		case "processes":
			return m.processPage(g, d, p, ready)
		case "usage":
			return m.rows(g, d, m.guide(d, p, ready))
		}
		return m.settings(g, d, p, ready)
	}))
	footer := d.singleLine(d.pluginTarget(), d.colors.Muted)
	if p.Enabled && (m.section != "processes" || g.Constraints.Max.X >= g.Sp(440)) {
		footer = row(10, grow(footer), fixed(d.sub(d.tr("空闲时可直接更新，卸载前需停用。", "Update when idle. Disable before uninstalling."))))
	}
	children = append(children, fixed(footer))
	return col(10, children...)(g)
}

func (m *pluginManager) rows(g C, d *Desktop, rows []W) D {
	m.detailBody.Axis = layout.Vertical
	return d.themedList(&m.detailBody).Layout(g, len(rows), func(g C, i int) D {
		g.Constraints.Min.X = g.Constraints.Max.X
		return inset(0, 4, rows[i])(g)
	})
}

func (m *pluginManager) guide(d *Desktop, p link.Plugin, ready bool) []W {
	usage := d.tr(p.Usage, p.UsageEn)
	if usage == "" {
		usage = d.tr(p.UsageEn, p.Usage)
	}
	if usage == "" {
		_, usage = d.pluginCopy(p)
		if p.Protocol == "theme" {
			usage = d.tr("启用主题后，在设置页预览配色并点击「应用主题」。", "Enable the theme, preview it in Settings and choose Apply theme.")
		}
	}
	var rows []W
	for _, line := range strings.Split(usage, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		n := box(d.colors.Selection, 8, inset(9, 4, d.label(fmt.Sprint(len(rows)+1), 13, d.colors.Text, true)))
		rows = append(rows, inset(4, 5, row(12, fixed(n), grow(d.label(line, 14, d.colors.Text, false)))))
	}
	if p.DependencyBlocked {
		return append(rows, d.sub(d.tr("依赖异常，插件未运行。请修复依赖或先停用再卸载。", "A dependency is unavailable. Repair it or disable this plugin before uninstalling.")))
	}
	if !p.Enabled {
		return append(rows, d.sub(d.tr("打开右上角的开关即可启用插件。", "Use the switch at the top right to enable this plugin.")))
	}
	if d.disconnected || p.Protocol == "theme" {
		return rows
	}
	if d.active == nil || d.active.path == "" {
		if p.SettingsPage || p.Editor || p.GroupMethod != "" || d.events.sources[p.ID] != nil {
			rows = append(rows, d.action("plugin.folder", d.tr("打开文件夹", "Open folder"), true, ready, d.pickFolder))
		}
		return rows
	}
	var tab *uiEntry
	if e := d.uiEntry(uiKey(d.active, p.ID, p.ID)); e.pinnedEditor() {
		tab = e
	} else if group := d.active.groups[p.ID]; group != nil {
		tab = group.tab
	}
	if tab != nil {
		name, _ := d.pluginCopy(p)
		rows = append(rows, d.action("plugin.open:"+p.ID, d.tr("打开", "Open ")+name, true, ready, func() { d.activateUI(tab) }))
	}
	for _, item := range d.sidebarButtons() {
		if item.Plugin == p.ID {
			rows = append(rows, d.action("plugin.launch:"+item.ID, d.sidebarItemTitle(item), true, ready && !item.Disabled, func() { d.show(d.tool); d.activateSidebar(item) }))
		}
	}
	return rows
}

func (m *pluginManager) settings(g C, d *Desktop, p link.Plugin, ready bool) D {
	w := d.active
	lang := d.tr("zh-CN", "en")
	if r := m.loading; r != nil && (sessionFromContext(r.bound) != w || w == nil || !w.currentUISource(r.bound, p.ID) || r.language != lang || !p.Enabled || d.disconnected) {
		m.selectSection(m.section)
	}
	if p.DependencyBlocked {
		return m.rows(g, d, []W{d.sub(d.tr("依赖异常，插件未运行。请修复依赖或先停用再卸载。", "A dependency is unavailable. Repair it or disable this plugin before uninstalling."))})
	}
	if p.Protocol == "theme" {
		return d.themeDetail(g, p)
	}
	if !p.Enabled || d.disconnected {
		msg := d.tr("启用后即可配置插件。停用期间仍可查看使用指南。", "Enable this plugin to configure it. The usage guide is still available.")
		if d.disconnected {
			msg = d.tr("内核已断开，请先恢复连接。", "Reconnect to the core first.")
		}
		return m.rows(g, d, []W{d.sub(msg)})
	}
	var entries []*uiEntry
	var page *uiEntry
	if w != nil {
		for _, e := range w.ui {
			if e.owner != p.ID || e.region != UISettings || e.closed {
				continue
			}
			if e.settingsLanguage != "" {
				if p.SettingsPage && e.settingsLanguage == lang && e.page != nil {
					page = e
				}
				continue
			}
			entries = append(entries, e)
		}
	}
	if p.SettingsPage && page == nil {
		if w == nil || w.path == "" {
			return m.rows(g, d, []W{d.sub(d.tr("打开工作区后即可配置插件。", "Open a workspace to configure this plugin.")), d.action("plugin.folder", d.tr("打开文件夹", "Open folder"), true, ready, d.pickFolder)})
		}
		if ready && w.client != nil && w.client == d.client && !d.sessionChanging(w) {
			m.loadSettings(d, w, p.ID, lang)
		}
		if r := m.loading; r != nil && r.err != nil {
			return m.rows(g, d, []W{d.label(d.tr("设置页加载失败，", "Could not load settings. ")+r.err.Error(), 14, d.colors.Danger, false), d.action("plugin.retry", d.tr("重试", "Retry"), true, ready, func() { m.selectSection("settings") })})
		}
		return layout.Center.Layout(g, d.sub(d.tr("正在加载设置…", "Loading settings…")))
	}
	if page == nil && len(entries) == 1 && entries[0].page != nil {
		page = entries[0]
		entries = nil
	}
	var rows []W
	if w != nil && p.Editor {
		for _, field := range d.filePreferences(d.uiEntry(uiKey(w, p.ID, p.ID))) {
			rows = append(rows, box(d.colors.Panel, 10, inset(16, 11, field)))
		}
	}
	for _, e := range entries {
		if page != nil || e.page != nil {
			rows = append(rows, d.action("plugin.section:"+e.key, e.Title, false, ready, func() { d.openUI(e) }))
			continue
		}
		rows = append(rows, d.label(e.Title, 15, d.colors.Text, true))
		if e.Text != "" {
			rows = append(rows, d.sub(e.Text))
		}
		for _, f := range e.Fields {
			rows = append(rows, box(d.colors.Panel, 10, inset(16, 0, d.settingRow(e, f))))
		}
	}
	if page != nil {
		draw := func(g C) D {
			d.pluginSettingsPage = page
			g.Constraints.Min = g.Constraints.Max
			return page.drawPanel(g, d)
		}
		if len(rows) == 0 {
			return draw(g)
		}
		return col(6, fixed(func(g C) D { g.Constraints.Max.Y /= 3; return m.rows(g, d, rows) }), grow(draw))(g)
	}
	if len(rows) == 0 {
		rows = append(rows, d.sub(d.tr("此插件没有单独的设置项。", "This plugin has no additional settings.")))
		rows = append(rows, m.guide(d, p, ready)...)
	}
	return m.rows(g, d, rows)
}

// Only the visible detail page can consume a reply. The session and installation
// identity were checked on the window goroutine before reaching this method.
func (m *pluginManager) loadSettings(d *Desktop, w *workspaceSession, id, language string) {
	if m.loading == nil {
		client, bound, release := d.pageCall(w.ctx, w)
		if client != w.client || sessionFromContext(bound) != w || !w.currentUISource(bound, id) {
			release()
			return
		}
		ctx, cancel := context.WithTimeout(bound, 15*time.Second)
		r := &settingsRequest{bound: bound, language: language, cancel: cancel, done: make(chan settingsResult, 1)}
		m.loading = r
		invalidate := d.invalidate
		go func() {
			defer cancel()
			defer release()
			var res settingsResult
			res.err = client.Call(ctx, id, "settings.page", map[string]string{"language": language}, &res.raw)
			r.done <- res
			invalidate()
		}()
		return
	}
	r := m.loading
	select {
	case res := <-r.done:
		r.err = res.err
		if r.err != nil {
			return
		}
		req, err := decodeUIRequest(registerPage, res.raw)
		if err != nil {
			r.err = err
			return
		}
		if req.page.Region != UISettings || req.page.Open {
			r.err = errors.New(d.tr("插件必须返回设置页面。", "The plugin must return a settings page."))
			return
		}
		if r.err = d.registerUI(w, id, UISettings, req.UIItem, req.page); r.err != nil {
			return
		}
		findUI(w.ui, uiKey(w, id, req.ID)).settingsLanguage = language
		m.loading = nil
	default:
	}
}

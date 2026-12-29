package pages

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"aplaresearch/internal/state"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

// Preferences belong to the desktop, even while a remote core is active.
type preferences struct {
	textPreferences
	StartOnDesktop bool
	HideLeft       bool
	HideCenter     bool
	HideRight      bool
	LeftWidth      float32
	RightWidth     float32
	PairRatio      float32
	Mute           bool
	Theme          string `json:",omitempty"`
	ThemeOverrides string `json:",omitempty"`
	Tool           string
	Tabs           []string
	Servers        []sshProfile
	PluginSettings map[string]string `json:",omitempty"`
}

// Keep window-specific limits in the splitter. Only reject invalid stored values here.
func (p *preferences) normalizeLayout() {
	if p.HideLeft && p.HideCenter && p.HideRight {
		p.HideCenter = false
	}
	const maxWidth = 1 << 15
	if !(p.LeftWidth >= 0 && p.LeftWidth <= maxWidth) {
		p.LeftWidth = 0
	}
	if !(p.RightWidth >= 0 && p.RightWidth <= maxWidth) {
		p.RightWidth = 0
	}
	if !(p.PairRatio >= 0 && p.PairRatio < 1) {
		p.PairRatio = 0
	}
}

func prefsDir(write bool) (*os.Root, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"AplaResearch", "Config"} {
		if write {
			if err := dir.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				dir.Close()
				return nil, err
			}
		}
		info, err := dir.Lstat(name)
		if err != nil {
			dir.Close()
			return nil, err
		}
		if !info.IsDir() {
			dir.Close()
			return nil, fmt.Errorf("%s 必须是独立目录", name)
		}
		next, err := dir.OpenRoot(name)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func readPrefs(dir *os.Root) (preferences, error) {
	var p preferences
	err := state.Read(dir.Name(), "desktop", &p)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err == nil {
		p.normalizeLayout()
		p.normalizeText()
	}
	return p, err
}

func (d *Desktop) setPrefs(p preferences) {
	for id := range d.sshLogins {
		if !slices.ContainsFunc(p.Servers, func(s sshProfile) bool { return s.identity() == id }) {
			d.forgetLogin(id)
		}
	}
	d.savedPrefs = p
	d.prefs = p
	// Editing and deleting a server can mutate the original slice in place.
	d.prefs.Servers = slices.Clone(p.Servers)
	d.prefs.Tabs = slices.Clone(p.Tabs)
	d.prefs.PluginSettings = maps.Clone(p.PluginSettings)
}

func (d *Desktop) loadPrefs() {
	dir, err := prefsDir(false)
	if err == nil {
		defer dir.Close()
		var p preferences
		if p, err = readPrefs(dir); err == nil {
			d.setPrefs(p)
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		d.notify(d.tr("读取本机偏好失败 · ", "Could not load preferences · ")+err.Error(), true)
	}
}

var (
	errPrefsBusy      = errors.New("其他窗口正在保存偏好，请稍后重试")
	errServersChanged = errors.New("其他窗口已修改 SSH 服务器列表，已重新加载，请核对后重试")
)

func (d *Desktop) savePrefs() bool { return d.persistPrefs(false) }

func (d *Desktop) persistPrefs(resetLayout bool) bool {
	local := d.prefs
	local.Tool, local.Tabs = d.tool, slices.Clone(d.tabs)
	editingServers := !slices.Equal(local.Servers, d.savedPrefs.Servers)
	saved, err := local.save(d.savedPrefs, resetLayout)
	d.setPrefs(saved)
	// A pending SSH form refers to an index in the old list. Never reuse it
	// after adopting another window's profiles, even on a preference-only save.
	if err == errServersChanged || err == nil && d.ssh.mode != "" && !slices.Equal(saved.Servers, local.Servers) {
		clear(d.ssh.pending.secret)
		d.clearSSHSecrets()
		d.cancelWorkspaceIntent()
		d.ssh = sshState{}
		d.connectionError = errServersChanged.Error()
		d.notify(d.connectionError, true)
	} else if err != nil {
		message := d.tr("保存本机偏好失败 · ", "Could not save preferences · ") + err.Error()
		if editingServers {
			d.connectionError = message
			d.ssh.problem = message
		}
		d.notify(message, true)
	}
	return err == nil
}

func (p preferences) save(base preferences, resetLayout bool) (preferences, error) {
	dir, err := prefsDir(true)
	if err != nil {
		return base, err
	}
	defer dir.Close()
	lock, err := tryPrefsLock(dir)
	for i := 0; err == errPrefsBusy && i < 10; i++ {
		time.Sleep(5 * time.Millisecond)
		lock, err = tryPrefsLock(dir)
	}
	if err != nil {
		return base, err
	}
	defer lock.Close()
	latest, err := readPrefs(dir)
	if err != nil {
		return base, err
	}
	// Apply only this window's changes. The SSH list and its host keys form
	// one unit because edits, removals and confirmations use list indices.
	if !slices.Equal(p.Servers, base.Servers) {
		if !slices.Equal(latest.Servers, base.Servers) && !slices.Equal(latest.Servers, p.Servers) {
			return latest, errServersChanged
		}
		latest.Servers = p.Servers
	}
	if p.StartOnDesktop != base.StartOnDesktop {
		latest.StartOnDesktop = p.StartOnDesktop
	}
	if p.HideLeft != base.HideLeft {
		latest.HideLeft = p.HideLeft
	}
	if p.HideCenter != base.HideCenter {
		latest.HideCenter = p.HideCenter
	}
	if p.HideRight != base.HideRight {
		latest.HideRight = p.HideRight
	}
	if p.LeftWidth != base.LeftWidth {
		latest.LeftWidth = p.LeftWidth
	}
	if p.RightWidth != base.RightWidth {
		latest.RightWidth = p.RightWidth
	}
	if p.PairRatio != base.PairRatio {
		latest.PairRatio = p.PairRatio
	}
	// A reset also applies to dimensions changed by another window since launch.
	if resetLayout {
		latest.HideLeft, latest.HideCenter, latest.HideRight = false, false, false
		latest.LeftWidth, latest.RightWidth, latest.PairRatio = 0, 0, 0
	}
	latest.normalizeLayout()
	if p.Mute != base.Mute {
		latest.Mute = p.Mute
	}
	if p.Language != base.Language {
		latest.Language = p.Language
	}
	if p.FontFamily != base.FontFamily {
		latest.FontFamily = p.FontFamily
	}
	if p.FontSize != base.FontSize {
		latest.FontSize = p.FontSize
	}
	if p.FontStyle != base.FontStyle {
		latest.FontStyle = p.FontStyle
	}
	latest.normalizeText()
	if p.Theme != base.Theme {
		latest.Theme = p.Theme
	}
	if p.ThemeOverrides != base.ThemeOverrides {
		latest.ThemeOverrides = p.ThemeOverrides
	}
	// An empty text field is a saved value, distinct from a missing key.
	for key, value := range p.PluginSettings {
		if old, ok := base.PluginSettings[key]; ok && old == value {
			continue
		}
		if latest.PluginSettings == nil {
			latest.PluginSettings = make(map[string]string)
		}
		latest.PluginSettings[key] = value
	}
	if resetLayout || p.Tool != base.Tool || !slices.Equal(p.Tabs, base.Tabs) {
		latest.Tool, latest.Tabs = p.Tool, p.Tabs
	}
	if err := state.Write(dir.Name(), "desktop", latest); err != nil {
		return base, err
	}
	return latest, nil
}

func (d *Desktop) themeSelector(choices []themeChoice) W {
	selected := d.prefs.Theme
	if !slices.ContainsFunc(choices, func(c themeChoice) bool { return c.key == selected }) {
		selected = ""
	}
	options := make([]layout.FlexChild, 0, len(choices))
	for _, c := range choices {
		active := c.key == selected
		icon, tint := d.Theme.Icon.RadioUnchecked, d.colors.Muted
		if active {
			icon, tint = d.Theme.Icon.RadioChecked, d.colors.Accent
		}
		sample := box(c.colors.Surface, 5, inset(5, 4, box(c.colors.Accent, 3, layout.Spacer{Width: 21, Height: 7}.Layout)))
		item := inset(9, 6, row(7, fixed(glyph(icon, 18, tint)), grow(d.singleLine(c.title, d.colors.Text)), fixed(sample)))
		if active {
			item = box(d.colors.Selection, 7, item)
		}
		options = append(options, fixed(d.navButton("settings:theme:"+c.key, c.title, active, item, func() {
			d.selectTheme(c.key)
		})))
	}
	return func(g C) D {
		g.Constraints.Max.X = min(g.Dp(226), g.Constraints.Max.X/2)
		g.Constraints.Min.X = g.Constraints.Max.X
		return col(3, options...)(g)
	}
}

func Settings() Page {
	type section struct {
		id, name, keywords string
	}
	var fontMenu string
	back := navIcon(icons.NavigationArrowBack)
	var previousQuery, previousSection string
	navigation := widget.List{List: layout.List{Axis: layout.Vertical}}
	var alerts widget.Bool
	list := widget.List{List: layout.List{Axis: layout.Vertical}}
	return Page{ID: "apla.settings", Title: "设置", Description: "管理本机偏好、SSH 服务器、插件和通知。", Draw: func(g C, d *Desktop) D {
		builtins := []section{
			{"apla.settings", d.tr("偏好设置", "Preferences"), ""},
			{"apla.appearance", d.tr("外观", "Appearance"), "工作台主题 配色 自定义颜色 VS Code VSIX JSONC theme 导入主题 appearance colors import"},
			{"apla.connection", d.tr("SSH 服务器", "SSH servers"), "SSH服务器 连接管理 远端 主机 登录 server remote host connection login"},
			{"apla.plugins", d.tr("插件管理", "Plugins"), "安装 更新 启用 禁用 HTTPS 官方 远程 ZIP 拖入 plugin install update enable disable drop"},
			{"apla.notification", d.tr("通知中心", "Notifications"), "消息 错误 未读 notifications messages errors unread"},
		}
		plugins := slices.DeleteFunc(d.uiItems(UISettings), func(e *uiEntry) bool { return e.settingsLanguage != "" })
		nav := func(g C) D {
			entries := builtins
			for _, e := range plugins {
				entries = append(entries, section{id: e.key, name: e.label()})
			}
			g.Constraints.Min.X = min(g.Dp(243), g.Constraints.Max.X)
			g.Constraints.Max.X = g.Constraints.Min.X
			g.Constraints.Min.Y = g.Constraints.Max.Y
			backButton := d.navButton("settings:back", d.tr("返回工作台", "Back to workbench"), false,
				inset(8, 6, row(8, fixed(glyph(back, 16, d.listColors(false, false).muted)), grow(d.singleLine(d.tr("返回工作台", "Back to workbench"), d.listColors(false, false).muted)))), func() { d.show(d.tool) })
			selected := d.section
			if selected == "" {
				selected = "apla.settings"
			}
			if selected != previousSection {
				list.Position = layout.Position{}
				previousSection = selected
				fontMenu = ""
				pos := navigation.Position
				for i, entry := range entries {
					if entry.id == selected && (i < pos.First || i >= pos.First+pos.Count) {
						navigation.ScrollTo(i)
					}
				}
			}
			itemAt := func(g C, i int) D {
				entry := entries[i]
				g.Constraints.Min.X = g.Constraints.Max.X
				active := selected == entry.id && strings.TrimSpace(d.search.Text()) == ""
				icon := toolIcons[entry.id]
				if icon == nil {
					icon = toolIcons["apla.plugins"]
				}
				colors := d.listColors(active, false)
				children := []layout.FlexChild{fixed(glyph(icon, 16, colors.muted)), grow(d.label(entry.name, 13, colors.normal, active))}
				if entry.id == "apla.notification" && d.unread() > 0 {
					children = append(children, fixed(box(d.colors.Accent, 9, inset(6, 1, d.label(fmt.Sprint(d.unread()), 11, d.colors.OnAccent, true)))))
				}
				item := inset(10, 7, row(9, children...))
				if active {
					item = box(d.color("list.activeSelectionBackground", d.colors.shade(0xe4e4e5, d.colors.Selection)), 7, item)
				}
				button := d.navButton("settings:entry:"+entry.id, entry.name, active, item, func() {
					d.show(entry.id)
					list.Position = layout.Position{}
				})
				return inset(0, 1, button)(g)
			}
			return box(d.color("sideBar.background", d.colors.shade(0xf3f3f4, d.colors.Background)), 0, inset(12, 14, col(12,
				fixed(backButton), fixed(d.field(&d.search, d.tr("搜索设置", "Search settings"))), grow(func(g C) D {
					return d.themedList(&navigation).Layout(g, len(entries), itemAt)
				}),
			)))(g)
		}
		content := func(g C) D {
			g.Constraints.Min.Y = g.Constraints.Max.Y
			query := strings.ToLower(strings.TrimSpace(d.search.Text()))
			if previousQuery != query {
				if previousQuery == "" && d.section == "apla.appearance" {
					d.appearance.leave()
				}
				if previousQuery == "" && d.section == "apla.connection" {
					d.clearSSHSecrets()
					d.cancelWorkspaceIntent()
				}
				list.Position = layout.Position{}
				previousQuery = query
				fontMenu = ""
			}
			if query == "" && d.section != "" {
				if d.section == "apla.appearance" {
					return inset(22, 18, d.appearancePage)(g)
				}
				if e := d.uiEntry(d.section); e != nil && e.region == UISettings {
					return d.pluginSettings(g, e, &list)
				}
				// Each management page owns its scrolling and needs a bounded viewport.
				p := d.page(d.section)
				main := func(g C) D { return p.Draw(g, d) }
				if p.Side == nil {
					return inset(28, 22, main)(g)
				}
				return inset(18, 20, row(20,
					layout.Flexed(55, main),
					layout.Flexed(45, func(g C) D { return p.Side(g, d) }),
				))(g)
			}
			notifications := func(g C) D {
				alerts.Value = !d.prefs.Mute
				if alerts.Update(g) {
					d.prefs.Mute = !alerts.Value
					d.savePrefs()
				}
				return material.Switch(d.Theme, &alerts, d.tr("显示通知提示", "Show notifications")).Layout(g)
			}
			var rows []layout.FlexChild
			add := func(keywords, title, desc string, control W) {
				if query != "" && !strings.Contains(strings.ToLower(keywords+" "+title+" "+desc), query) {
					return
				}
				if len(rows) > 0 {
					rows = append(rows, fixed(d.rule))
				}
				left := col(4, fixed(d.label(title, 14, d.colors.Text, true)), fixed(d.sub(desc)))
				if control != nil {
					labels := left
					left = func(g C) D {
						if g.Constraints.Max.X < g.Sp(470) {
							return col(8, fixed(labels), fixed(control))(g)
						}
						return row(16, grow(labels), fixed(control))(g)
					}
				}
				rows = append(rows, fixed(inset(0, 11, left)))
			}
			segment := func(id, name string, active bool, click func()) W {
				item := inset(11, 5, d.label(name, 13, d.colors.Muted, false))
				if active {
					item = box(d.colors.Surface, 6, inset(11, 5, d.label(name, 13, d.colors.Text, true)))
				}
				return d.navButton("settings:"+id, name, active, item, click)
			}
			option := func(id, name string, desktop bool) W {
				active := d.prefs.StartOnDesktop == desktop
				return segment("start:"+id, name, active, func() {
					if !active {
						d.prefs.StartOnDesktop = desktop
						d.savePrefs()
					}
				})
			}
			startup := box(d.colors.Border, 8, inset(2, 2, row(0,
				fixed(option("workspace", d.tr("上次工作区", "Last workspace"), false)), fixed(option("desktop", d.tr("桌面", "Desktop"), true)),
			)))
			add("偏好设置 通用 startup desktop workspace general", d.tr("启动时打开", "On startup"), d.tr("启动时恢复上次工作区，或打开桌面文件夹。", "Reopen the last workspace or open the Desktop folder."), startup)
			hidden, count := d.paneControls()
			pane := func(i int, id, name string) W {
				visible := !*hidden[i]
				last := visible && count == 1
				button := segment("pane:"+id, name, visible, func() {
					if !last {
						*hidden[i] = visible
						d.savePrefs()
					}
				})
				if last {
					return func(g C) D { return button(g.Disabled()) }
				}
				return button
			}
			controls := []layout.FlexChild{fixed(pane(0, "left", d.tr("左栏", "Left"))), fixed(pane(1, "center", d.tr("中栏", "Center")))}
			paneKeywords := "偏好设置 布局 左栏 中栏 左侧工作区 中间内容区 侧边栏 layout sidebar left center panes"
			if hidden[2] != nil {
				controls = append(controls, fixed(pane(2, "right", d.tr("右栏", "Right"))))
				paneKeywords += " 三栏 右栏 显示右侧面板 right"
			}
			panes := box(d.colors.Border, 8, inset(2, 2, row(2, controls...)))
			add(paneKeywords, d.tr("工作台分栏", "Workbench panes"), d.tr("选择要显示的栏，至少保留一栏。拖动分隔线可调整宽度。", "Keep at least one pane visible. Drag a divider to resize."), panes)
			add("偏好设置 通知偏好 notifications alerts", d.tr("显示通知提示", "Show notifications"), d.tr("关闭后，仍可在通知中心查看消息和错误。", "When off, messages and errors remain in Notifications."), notifications)
			add("偏好设置 布局 reset layout", d.tr("恢复默认布局", "Restore default layout"), d.tr("显示可用的分栏并恢复默认宽度，保留其他偏好。", "Show available panes at their default widths. Other preferences are preserved."), d.action("settings:reset", d.tr("恢复布局", "Reset layout"), false, true, func() {
				d.resetUI()
				d.persistPrefs(true)
			}))
			d.textSettings(&fontMenu, add, segment)
			choices := append(d.themeChoices(), d.resolveTheme(darkKey))
			if selected := d.resolveTheme(d.prefs.Theme); selected.vs != nil {
				choices = append(choices, selected)
			}
			keywords := []string{"偏好设置 外观 配色 theme"}
			for _, choice := range choices {
				keywords = append(keywords, choice.title)
			}
			add(strings.Join(keywords, " "), d.tr("工作台主题", "Workbench theme"), d.tr("选择后立即生效。在「外观」中可导入、预览和管理全部主题。", "Applies immediately. Import, preview and manage themes in Appearance."), d.themeSelector(choices))
			endpoint := d.connectionLabel(d.endpoint)
			if d.disconnected {
				endpoint += d.tr(" · 已断开", " · Disconnected")
			}
			root := d.root
			if root == "" {
				root = d.tr("等待内核返回目录", "Waiting for the core directory")
			}
			add("偏好设置 通用 管理连接 core connection general", d.tr("当前内核", "Current core"), endpoint, d.action("settings:connection", d.tr("管理连接", "Connections"), false, true, func() { d.show("apla.connection") }))
			add("偏好设置 通用", d.tr("内核数据目录", "Core data directory"), root, nil)
			add("偏好设置 通用", d.tr("本机偏好", "Local preferences"), d.tr("保存在 ~/AplaResearch/Config/state.vscdb，切换内核后仍然有效。", "Saved in ~/AplaResearch/Config/state.vscdb and retained when switching cores."), nil)
			heading := d.tr("偏好设置", "Preferences")
			if query != "" {
				heading = d.tr("搜索结果", "Search results")
				for _, entry := range builtins[1:] {
					description := d.page(entry.id).Description
					switch entry.id {
					case "apla.notification":
						description = d.tr(description, "View progress, confirmations and errors.")
					case "apla.connection":
						description = d.tr(description, "Manage SSH servers and switch between local and remote cores.")
					case "apla.plugins":
						description = d.tr(description, "Install and configure plugins, read guides and manage versions.")
					case "apla.appearance":
						description = d.tr("导入 VS Code 颜色主题，预览配色或自定义颜色。", "Import VS Code themes, preview palettes or customize colors.")
						for _, choice := range d.appearance.local {
							if strings.Contains(strings.ToLower(choice.title+" "+choice.source), query) {
								entry.keywords += " " + query
								break
							}
						}
					}
					add(entry.keywords, entry.name, description, d.action("settings:open:"+entry.id, d.tr("打开", "Open"), false, true, func() { d.show(entry.id) }))
				}
				for _, e := range plugins {
					var match string
					var fields []layout.FlexChild
					for _, field := range e.Fields {
						text := field.Title + " " + field.Description + " " + strings.Join(field.Options, " ")
						if strings.Contains(strings.ToLower(text), query) {
							match = text
							fields = append(fields, fixed(d.rule), fixed(d.settingRow(e, field)))
						}
					}
					add(match, e.label(), e.Text, d.action("settings:open:"+e.key, d.tr("打开", "Open"), false, true, func() { d.show(e.key) }))
					rows = append(rows, fields...)
				}
			}
			if len(rows) == 0 {
				rows = append(rows, fixed(inset(0, 16, d.sub(d.tr("没有匹配的设置，请换个关键词。", "No matching settings. Try a different search.")))))
			}
			card := box(d.colors.Panel, 12, inset(16, 0, col(0, rows...)))
			return inset(28, 22, col(20, fixed(d.title(heading)), grow(func(g C) D {
				view := d.themedList(&list)
				view.AnchorStrategy = material.Overlay
				return view.Layout(g, 1, func(g C, _ int) D {
					g.Constraints.Min.X = g.Constraints.Max.X
					return card(g)
				})
			})))(g)
		}
		body := row(0, fixed(nav), grow(box(d.colors.Surface, 0, content)))
		if d.section != "apla.plugins" || d.pluginModal == nil {
			return body(g)
		}
		return layout.Stack{}.Layout(g, layout.Stacked(func(c C) D {
			c.Constraints = g.Constraints
			return body(c.Disabled())
		}), layout.Expanded(func(c C) D {
			// A completed install can close the dialog while drawing the plugin list.
			if d.pluginModal != nil {
				return d.pluginModal(c)
			}
			return D{Size: c.Constraints.Min}
		}))
	}}
}

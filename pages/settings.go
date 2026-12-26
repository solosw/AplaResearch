package pages

import (
	"errors"
	"fmt"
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
	StartOnDesktop bool
	HideLeft       bool
	HideCenter     bool
	HideRight      bool
	LeftWidth      float32
	RightWidth     float32
	PairRatio      float32
	Mute           bool
	Tool           string
	Tabs           []string
	Servers        []sshProfile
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
	}
	return p, err
}

func (d *Desktop) setPrefs(p preferences) {
	d.savedPrefs = p
	d.prefs = p
	// Editing and deleting a server can mutate the original slice in place.
	d.prefs.Servers = slices.Clone(p.Servers)
	d.prefs.Tabs = slices.Clone(p.Tabs)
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
		d.notify("读取本机偏好失败 · "+err.Error(), true)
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
		d.clearSSHSecrets()
		d.cancelWorkspaceIntent()
		d.ssh = sshState{}
		d.connectionError = errServersChanged.Error()
		d.notify(d.connectionError, true)
	} else if err != nil {
		message := "保存本机偏好失败 · " + err.Error()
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
	if resetLayout || p.Tool != base.Tool || !slices.Equal(p.Tabs, base.Tabs) {
		latest.Tool, latest.Tabs = p.Tool, p.Tabs
	}
	if err := state.Write(dir.Name(), "desktop", latest); err != nil {
		return base, err
	}
	return latest, nil
}

func Settings() Page {
	entries := []struct {
		id, name, keywords string
	}{
		{"apla.settings", "偏好设置", ""},
		{"apla.connection", "SSH 服务器", "SSH服务器 连接管理 远端 主机 登录"},
		{"apla.plugins", "插件管理", "安装 更新 启用 禁用 HTTPS Git 仓库 Git仓库"},
		{"apla.notification", "通知中心", "消息 错误 未读"},
	}
	back := navIcon(icons.NavigationArrowBack)
	var previousQuery string
	var alerts widget.Bool
	list := widget.List{List: layout.List{Axis: layout.Vertical}}
	return Page{ID: "apla.settings", Title: "设置", Description: "管理本机偏好、SSH 服务器、插件和通知。", Draw: func(g C, d *Desktop) D {
		nav := func(g C) D {
			g.Constraints.Min.X = min(g.Dp(243), g.Constraints.Max.X)
			g.Constraints.Max.X = g.Constraints.Min.X
			g.Constraints.Min.Y = g.Constraints.Max.Y
			backButton := d.navButton("settings:back", "返回工作台", false,
				inset(8, 6, row(8, fixed(glyph(back, 16, quiet)), grow(d.sub("返回工作台")))), func() { d.show(d.tool) })
			selected := d.section
			if selected == "" {
				selected = "apla.settings"
			}
			var items []layout.FlexChild
			for _, entry := range entries {
				active := selected == entry.id && strings.TrimSpace(d.search.Text()) == ""
				children := []layout.FlexChild{fixed(glyph(toolIcons[entry.id], 16, quiet)), grow(d.label(entry.name, 13, ink, active))}
				if entry.id == "apla.notification" && d.unread() > 0 {
					children = append(children, fixed(box(teal, 9, inset(6, 1, d.label(fmt.Sprint(d.unread()), 11, white, true)))))
				}
				item := inset(10, 7, row(9, children...))
				if active {
					item = box(rgb(0xe4e4e5), 7, item)
				}
				items = append(items, fixed(d.navButton("settings:entry:"+entry.id, entry.name, active, item, func() {
					d.show(entry.id)
					list.Position = layout.Position{}
				})))
			}
			return box(rgb(0xf3f3f4), 0, inset(12, 14, col(12,
				fixed(backButton), fixed(d.field(&d.search, "搜索设置")), fixed(col(2, items...)),
			)))(g)
		}
		content := func(g C) D {
			g.Constraints.Min.Y = g.Constraints.Max.Y
			query := strings.ToLower(strings.TrimSpace(d.search.Text()))
			if previousQuery != query {
				if previousQuery == "" && d.section == "apla.connection" {
					d.clearSSHSecrets()
					d.cancelWorkspaceIntent()
				}
				list.Position = layout.Position{}
				previousQuery = query
			}
			if query == "" && d.section != "" {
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
				return material.Switch(d.Theme, &alerts, "显示通知提示").Layout(g)
			}
			var rows []layout.FlexChild
			add := func(keywords, title, desc string, control W) {
				if query != "" && !strings.Contains(strings.ToLower(keywords+" "+title+" "+desc), query) {
					return
				}
				if len(rows) > 0 {
					rows = append(rows, fixed(rule))
				}
				left := col(4, fixed(d.label(title, 14, ink, true)), fixed(d.sub(desc)))
				if control != nil {
					left = row(16, grow(left), fixed(control))
				}
				rows = append(rows, fixed(inset(0, 11, left)))
			}
			segment := func(id, name string, active bool, click func()) W {
				item := inset(11, 5, d.label(name, 13, quiet, false))
				if active {
					item = box(white, 6, inset(11, 5, d.label(name, 13, ink, true)))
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
			startup := box(line, 8, inset(2, 2, row(0,
				fixed(option("workspace", "上次工作区", false)), fixed(option("desktop", "桌面", true)),
			)))
			add("偏好设置 通用", "启动时打开", "启动时恢复上次工作区，或打开桌面文件夹。", startup)
			hidden := [3]*bool{&d.prefs.HideLeft, &d.prefs.HideCenter, &d.prefs.HideRight}
			pane := func(i int, id, name string) W {
				visible := !*hidden[i]
				last := visible && *hidden[(i+1)%3] && *hidden[(i+2)%3]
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
			panes := box(line, 8, inset(2, 2, row(2,
				fixed(pane(0, "left", "左栏")), fixed(pane(1, "center", "中栏")), fixed(pane(2, "right", "右栏")),
			)))
			add("偏好设置 布局 三栏 左栏 中栏 右栏 左侧工作区 中间内容区 右侧信息栏 显示右侧面板 侧边栏", "工作台分栏", "选择要显示的栏，至少保留一栏。拖动分隔线可调整宽度。", panes)
			add("偏好设置 通知偏好", "显示通知提示", "关闭后，仍可在通知中心查看消息和错误。", notifications)
			add("偏好设置 布局", "恢复默认布局", "显示全部三栏并恢复默认宽度，保留其他偏好。", d.action("settings:reset", "恢复布局", false, true, func() {
				d.tool = "apla.workspace"
				d.tabs = []string{d.tool}
				d.persistPrefs(true)
			}))
			endpoint := d.endpoint
			if d.disconnected {
				endpoint += " · 已断开"
			}
			root := d.root
			if root == "" {
				root = "等待内核返回目录"
			}
			add("偏好设置 通用 管理连接", "当前内核", endpoint, d.action("settings:connection", "管理连接", false, true, func() { d.show("apla.connection") }))
			add("偏好设置 通用", "内核数据目录", root, nil)
			add("偏好设置 通用", "本机偏好", "保存在 ~/AplaResearch/Config/state.vscdb，切换内核后仍然有效。", nil)
			heading := "偏好设置"
			if query != "" {
				heading = "搜索结果"
				for _, entry := range entries[1:] {
					add(entry.keywords, entry.name, d.page(entry.id).Description, d.action("settings:open:"+entry.id, "打开", false, true, func() { d.show(entry.id) }))
				}
			}
			if len(rows) == 0 {
				rows = append(rows, fixed(inset(0, 16, d.sub("没有匹配的设置，请换个关键词。"))))
			}
			card := box(paper, 12, inset(16, 0, col(0, rows...)))
			return inset(28, 22, col(20, fixed(d.title(heading)), grow(func(g C) D {
				view := material.List(d.Theme, &list)
				view.AnchorStrategy = material.Overlay
				return view.Layout(g, 1, func(g C, _ int) D {
					g.Constraints.Min.X = g.Constraints.Max.X
					return card(g)
				})
			})))(g)
		}
		body := row(0, fixed(nav), grow(box(white, 0, content)))
		if d.section != "apla.plugins" || d.pickingPackage() || d.pluginModal == nil {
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

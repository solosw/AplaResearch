package pages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"aplaresearch/internal/state"
	"aplaresearch/internal/vstheme"
	"gioui.org/layout"
	"gioui.org/widget"
)

// Imported packages belong to this desktop, outside the core's plugin catalog.
type appearance struct {
	local           []themeChoice
	active          themeChoice
	activeOverrides string
	colors          themeColors

	preview                                bool
	key, overrides, checked, invalid       string
	tab, query, message, problem, removing string
	search, source, custom                 widget.Editor
	list                                   widget.List
	picker                                 *themePicker
	pending                                chan themeImport
	cancel                                 context.CancelFunc
}

type themeImport struct {
	pack vstheme.Pack
	err  error
}

func (d *Desktop) loadThemes() {
	dir, err := prefsDir(false)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		defer dir.Close()
		var packs []vstheme.Pack
		packs, err = state.ThemePacks(d.ctx, dir.Name())
		if err == nil {
			d.appearance.local = nil
			for _, pack := range packs {
				d.appearance.add(pack)
			}
		}
	}
	if err != nil {
		d.notify(d.tr("读取本机主题失败 · ", "Couldn’t load local themes · ")+err.Error(), true)
	}
}

func (a *appearance) add(pack vstheme.Pack) {
	source := pack.Name + " · " + pack.ID
	if pack.Version != "" {
		source += " · " + pack.Version
	}
	for i := range pack.Themes {
		v := &pack.Themes[i]
		preview := basePalette(v.Kind)
		if s := v.Colors["editor.background"]; s != "" {
			preview.Surface = themeColor(s)
		}
		if s := v.Colors["button.background"]; s != "" {
			preview.Accent = themeColor(s)
		}
		a.local = append(a.local, themeChoice{key: "vscode:" + pack.ID + ":" + v.ID, title: v.Label, vs: v, pack: pack.ID, source: source, colors: preview})
	}
}

func (a *appearance) stopImport() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
		a.pending = nil
	}
}

func (a *appearance) leave() {
	a.stopImport()
	a.picker.close()
	a.picker = nil
	a.preview = false
	a.tab, a.message, a.problem, a.invalid, a.removing = "", "", "", "", ""
}

func (d *Desktop) startThemeImport(source string) {
	a := &d.appearance
	ctx, cancel := context.WithTimeout(d.ctx, 60*time.Second)
	pending := make(chan themeImport, 1)
	a.pending, a.cancel, a.problem, a.message = pending, cancel, "", ""
	go func() {
		pack, err := vstheme.Load(ctx, source)
		pending <- themeImport{pack, err}
		d.invalidate()
	}()
}

func (d *Desktop) pollThemeImport() {
	a := &d.appearance
	select {
	case result := <-a.pending:
		a.stopImport()
		if result.err != nil {
			a.problem = result.err.Error()
			return
		}
		pack := result.pack
		dir, err := prefsDir(true)
		if err == nil {
			defer dir.Close()
			err = state.PutTheme(d.ctx, dir.Name(), pack)
		}
		if err != nil {
			a.problem = d.tr("保存主题失败 · ", "Couldn’t save theme · ") + err.Error()
			return
		}
		d.loadThemes()
		a.tab = ""
		a.search.SetText("")
		a.query = ""
		a.list.Position = layout.Position{}
		// Keep every package visible and start at the newly imported one.
		for i, choice := range a.local {
			if choice.pack == pack.ID {
				a.list.ScrollTo(len(d.themeChoices()) + 1 + i)
				break
			}
		}
		a.source.SetText("")
		a.message = fmt.Sprintf(d.tr("已导入 %s 的 %d 套配色，点击名称预览。", "Imported %s · %d themes. Select a name to preview."), pack.Name, len(pack.Themes))
	default:
	}
}

func (d *Desktop) removeTheme(id string) {
	a := &d.appearance
	dir, err := prefsDir(false)
	if err == nil {
		defer dir.Close()
		err = state.RemoveTheme(d.ctx, dir.Name(), id)
	}
	if err != nil {
		a.problem = d.tr("移除失败 · ", "Removal failed · ") + err.Error()
		return
	}
	if d.resolveTheme(d.prefs.Theme).pack == id {
		d.selectTheme("")
	}
	if d.resolveTheme(a.key).pack == id {
		a.key = d.prefs.Theme
	}
	d.loadThemes()
	a.removing, a.problem, a.message = "", "", d.tr("已从本机移除 ", "Removed from this device · ")+id
	a.search.SetText("")
}

func (d *Desktop) beginPreview() {
	a := &d.appearance
	a.preview = true
	a.key, a.overrides = d.prefs.Theme, d.prefs.ThemeOverrides
	a.search.SingleLine, a.source.SingleLine = true, true
	a.list.Axis = layout.Vertical
	a.custom.SetText(a.overrides)
	a.checked = a.overrides
}

func (d *Desktop) checkOverrides() {
	a := &d.appearance
	text := strings.TrimSpace(a.custom.Text())
	if a.checked == text {
		return
	}
	a.checked = text
	if text != "" {
		if _, err := vstheme.ParseColors([]byte(text)); err != nil {
			a.invalid = err.Error()
			return
		}
	}
	a.invalid, a.overrides, a.message = "", text, ""
	d.invalidate()
}

func (d *Desktop) appearancePage(g C) D {
	a := &d.appearance
	if !a.preview {
		d.beginPreview()
	}
	if a.picker != nil {
		return a.picker.draw(g, d, func(path string) {
			a.picker.close()
			a.picker = nil
			if path != "" {
				a.source.SetText(path)
				a.problem = ""
			}
		})
	}
	if a.removing != "" {
		return col(14, fixed(d.title(d.tr("移除主题包", "Remove theme pack"))), fixed(d.sub(fmt.Sprintf(d.tr("将移除 %s 的全部配色，源文件会保留。如果正在使用此包，将恢复默认主题。", "Remove all themes in %s? Source files will be kept. If this pack is active, the default theme will be restored."), a.removing))), fixed(row(8,
			fixed(d.action("appearance:keep", d.tr("取消", "Cancel"), false, true, func() { a.removing = "" })),
			fixed(d.action("appearance:confirm", d.tr("确认移除", "Remove"), true, true, func() { d.removeTheme(a.removing) })))), fixed(d.sub(a.problem)))(g)
	}
	if a.tab == "import" {
		return d.importPage(g)
	}
	manage := a.tab == "custom"
	toggle, tab := d.tr("自定义颜色", "Custom colors"), "custom"
	if manage {
		toggle, tab = d.tr("主题列表", "Themes"), ""
	}
	header := row(8, grow(d.title(d.tr("外观", "Appearance"))), fixed(d.action("appearance:custom", toggle, false, true, func() { a.tab = tab; a.message = "" })), fixed(d.action("appearance:import", d.tr("导入主题", "Import theme"), false, true, func() { a.tab = "import"; a.message = "" })))
	rows := []layout.FlexChild{fixed(header)}
	if g.Constraints.Max.Y >= g.Dp(460) {
		rows = append(rows, fixed(d.themePreview))
	}
	if manage {
		rows = append(rows, fixed(d.sub(d.tr("自定义颜色 · 对所有主题生效。填写 JSONC 对象，清空即可移除覆盖。", "Enter a JSONC object to override colors for all themes. Clear it to remove overrides."))), grow(d.field(&a.custom, `{"button.background": "#236958", "button.foreground": "#fff"}`)))
	} else {
		rows = append(rows, fixed(d.field(&a.search, d.tr("搜索主题、主题包或发布者", "Search themes, packs or publishers"))), grow(d.appearanceList))
	}
	footer := func(g C) D {
		d.checkOverrides()
		info := a.message
		tint := d.colors.Muted
		if info == "" {
			info = fmt.Sprintf(d.tr("预览 · %s　离开此页会取消未应用的更改。", "Preview · %s   Leaving discards unapplied changes."), d.resolveTheme(a.key).title)
		}
		if a.invalid != "" {
			info = d.tr("自定义颜色 · ", "Custom colors · ") + a.invalid
			tint = d.colors.Danger
		}
		return col(10, fixed(d.singleLine(info, tint)), fixed(row(8,
			fixed(d.action("appearance:reset", d.tr("恢复默认", "Reset"), false, true, func() {
				a.key, a.overrides, a.invalid, a.checked, a.message = "", "", "", "", ""
				a.custom.SetText("")
				a.search.SetText("")
				a.list.Position = layout.Position{}
			})), grow(layout.Spacer{}.Layout), fixed(d.action("appearance:cancel", d.tr("取消", "Cancel"), false, true, func() {
				a.leave()
				a.search.SetText("")
				a.list.Position = layout.Position{}
			})), fixed(d.action("appearance:apply", d.tr("应用", "Apply"), true, a.invalid == "", func() {
				d.prefs.Theme, d.prefs.ThemeOverrides = a.key, a.overrides
				if d.savePrefs() {
					a.message = d.tr("已应用 · ", "Applied · ") + d.resolveTheme(d.prefs.Theme).title
					a.key, a.overrides = d.prefs.Theme, d.prefs.ThemeOverrides
					a.custom.SetText(a.overrides)
				}
			})))))(g)
	}
	rows = append(rows, fixed(d.rule), fixed(footer))
	return col(12, rows...)(g)
}

// Show the workbench regions that are hidden while settings is open.
func (d *Desktop) themePreview(g C) D {
	p := d.colors
	fg, bg := d.tabColors(UITab, true, p.Text)
	other, inactive := d.tabColors(UITab, false, p.Muted)
	tabs := box(d.color("editorGroupHeader.tabsBackground", p.Background), 0, row(0,
		fixed(box(bg, 0, inset(12, 5, d.singleLine(d.tr("工作区", "Workspace"), fg)))),
		fixed(box(inactive, 0, inset(12, 5, d.singleLine(d.tr("笔记", "Notes"), other)))), grow(layout.Spacer{}.Layout)))
	selected := box(d.color("list.activeSelectionBackground", p.Selection), 4, inset(6, 4,
		row(6, fixed(glyph(folderIcon, 15, d.listColors(true, false).normal)), grow(d.singleLine(d.tr("示例项目", "Sample project"), d.listColors(true, false).normal)))))
	side := box(d.color("sideBar.background", p.Background), 0, inset(9, 6, col(6,
		fixed(d.singleLine(d.tr("工作目录", "Folders"), d.color("sideBarTitle.foreground", d.listColors(false, false).muted))), fixed(selected))))
	main := box(p.Surface, 0, col(0, fixed(tabs), fixed(inset(12, 6, d.singleLine(d.appearance.active.title, p.Text)))))
	status := box(d.color("statusBar.background", p.Background), 0, inset(10, 3, d.singleLine(d.tr("本机   ·   工作台预览", "Local   ·   Workbench preview"), d.color("statusBar.foreground", p.Text))))
	g.Constraints.Min.X = g.Constraints.Max.X
	return box(p.Border, 7, inset(1, 1, col(0, fixed(row(1, layout.Flexed(0.3, side), layout.Flexed(0.7, main))), fixed(status))))(g)
}

func (d *Desktop) importPage(g C) D {
	a := &d.appearance
	ready := a.pending == nil
	a.source.ReadOnly = !ready
	source := strings.TrimSpace(a.source.Text())
	message, tint := d.tr("仅保存配色，不运行扩展代码。再次导入同一 ID 会替换整包配色。", "Only colors are saved. No extension code runs. Importing the same ID replaces the entire pack."), d.colors.Muted
	if !ready {
		message = d.tr("正在读取主题…", "Loading theme…")
	} else if a.problem != "" {
		message, tint = a.problem, d.colors.Danger
	}
	return col(14, fixed(d.title(d.tr("导入主题", "Import theme"))), fixed(d.sub(d.tr("选择本机 .vsix、主题目录、package.json 或 JSON / JSONC 文件。也可以粘贴公开 HTTPS Git 仓库地址。", "Choose a local .vsix, theme folder, package.json or JSON / JSONC file, or paste a public HTTPS Git URL."))), fixed(row(8,
		grow(d.field(&a.source, d.tr("本机路径或 HTTPS Git 地址", "Local path or HTTPS Git URL"))), fixed(d.action("appearance:browse", d.tr("浏览", "Browse"), false, ready, func() { a.picker = d.newThemePicker(source) })))), fixed(row(8,
		fixed(d.action("appearance:back", d.tr("取消", "Cancel"), false, true, func() { a.stopImport(); a.tab = ""; a.problem = "" })), fixed(d.action("appearance:load", d.tr("导入", "Import"), true, ready && source != "", func() { d.startThemeImport(source) })))), fixed(d.label(message, 13, tint, false)))(g)
}

func (d *Desktop) appearanceList(g C) D {
	a := &d.appearance
	query := strings.ToLower(strings.TrimSpace(a.search.Text()))
	if query != a.query {
		a.list.Position = layout.Position{}
		a.query = query
	}
	choices := d.themeChoices()
	choices[0].title = d.tr("Apla Light · 默认", "Apla Light · Default")
	choices = append(choices, d.resolveTheme(darkKey))
	choices = append(choices, a.local...)
	filtered := choices[:0]
	for _, c := range choices {
		if strings.Contains(strings.ToLower(c.title+" "+c.source+" "+c.key), query) {
			filtered = append(filtered, c)
		}
	}
	if len(filtered) == 0 {
		return layout.Center.Layout(g, d.sub(d.tr("没有匹配的主题", "No matching themes")))
	}
	selected := d.resolveTheme(a.key).key
	return d.themedList(&a.list).Layout(g, len(filtered), func(g C, i int) D {
		c := filtered[i]
		active := selected == c.key
		icon, tint := d.Theme.Icon.RadioUnchecked, d.colors.Muted
		if active {
			icon, tint = d.Theme.Icon.RadioChecked, d.colors.Accent
		}
		source := c.source
		if source == "" {
			source = d.tr("内置", "Built-in")
			if c.key != "" && c.key != darkKey {
				source = d.tr("工作台插件", "Workbench plugin")
			}
		}
		sample := box(c.colors.Surface, 6, inset(7, 8, box(c.colors.Accent, 3, layout.Spacer{Width: 26, Height: 9}.Layout)))
		label := col(3, fixed(d.singleLine(c.title, d.colors.Text)), fixed(d.singleLine(source, d.colors.Muted)))
		item := inset(10, 8, row(10, fixed(glyph(icon, 17, tint)), fixed(sample), grow(label)))
		if active {
			item = box(d.colors.Selection, 8, item)
		}
		button := d.navButton("appearance:theme:"+c.key, c.title, active, item, func() { a.key = c.key; a.message = "" })
		if c.pack != "" {
			button = row(8, grow(button), fixed(d.action("appearance:remove:"+c.key, d.tr("移除包", "Remove pack"), false, true, func() { a.removing = c.pack })))
		}
		g.Constraints.Min.X = g.Constraints.Max.X
		return inset(0, 2, button)(g)
	})
}

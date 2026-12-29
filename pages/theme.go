package pages

import (
	"image/color"
	"strconv"

	"aplaresearch/internal/link"
	"aplaresearch/internal/vstheme"
	"gioui.org/widget/material"
	"github.com/solosw/AplaResearch/sdk/theme"
)

type palette theme.Palette

func defaultPalette() palette {
	p := palette(theme.Default())
	p.Surface, p.Panel, p.Border = rgb(0xfbfaf8), rgb(0xf5f3ef), rgb(0xdedcd6)
	p.Accent, p.Selection = rgb(0x955b08), rgb(0xfbeccc)
	return p
}

type themeChoice struct {
	key, title   string
	colors       palette
	pack, source string
	vs           *vstheme.Theme
}

// Decode once per snapshot. The source can be a remote core, so check its
// colors before offering them even when the local installer validates them.
func snapshotThemes(endpoint string, s *link.Snapshot) []themeChoice {
	var choices []themeChoice
	for _, plugin := range s.Plugins {
		if !plugin.Enabled || plugin.Protocol != "theme" {
			continue
		}
		colors := s.Themes[plugin.ID]
		if colors.Validate() != nil {
			continue
		}
		p := palette(theme.Default())
		for name, field := range map[string]*color.NRGBA{
			"background": &p.Background, "surface": &p.Surface, "text": &p.Text, "muted": &p.Muted,
			"accent": &p.Accent, "selection": &p.Selection, "border": &p.Border, "panel": &p.Panel,
			"danger": &p.Danger, "onAccent": &p.OnAccent,
		} {
			if value, ok := colors[name]; ok {
				n, _ := strconv.ParseUint(value[1:], 16, 24)
				*field = rgb(uint32(n))
			}
		}
		choices = append(choices, themeChoice{key: endpoint + "\x00" + plugin.ID, title: plugin.Name, colors: p})
	}
	return choices
}

func (d *Desktop) pluginThemeChoice(c themeChoice, endpoint string) themeChoice {
	c.title += " · " + d.connectionLabel(endpoint)
	return c
}

func (d *Desktop) themeChoices() []themeChoice {
	choices := []themeChoice{{title: d.tr("默认", "Default"), colors: defaultPalette()}}
	for _, e := range d.endpoints {
		for _, c := range e.themes {
			choices = append(choices, d.pluginThemeChoice(c, e.name))
		}
	}
	return choices
}

func (d *Desktop) selectTheme(key string) {
	if d.prefs.Theme != key {
		d.prefs.Theme = key
		d.savePrefs()
	}
}

func (d *Desktop) themeDetail(g C, plugin link.Plugin) D {
	key := d.endpoint + "\x00" + plugin.ID
	choice := d.resolveTheme(key)
	if choice.key == "" {
		msg := d.tr("启用后可预览并应用主题。主题只提供配色，不运行程序。", "Enable this theme to preview and apply it. Themes supply colors and run no code.")
		if plugin.Enabled {
			msg = d.tr("无法读取主题配色，请检查插件清单并重新扫描。", "Can’t load theme colors. Check the plugin manifest and rescan.")
		}
		return col(10, fixed(d.title(d.tr("工作台主题", "Workbench theme"))), fixed(d.sub(msg)), fixed(d.sub(plugin.Description)))(g)
	}
	p := choice.colors
	preview := box(p.Background, 10, inset(12, 12, box(p.Surface, 7, inset(12, 12, col(8,
		fixed(d.label(plugin.Name, 16, p.Text, true)),
		fixed(d.label(d.tr("工作台配色预览", "Color preview"), 13, p.Muted, false)),
		fixed(row(10, grow(box(p.Selection, 6, inset(10, 7, d.singleLine(d.tr("选中的工作目录", "Selected folder"), p.Accent)))),
			fixed(box(p.Accent, 6, inset(10, 7, d.label(d.tr("主按钮", "Primary"), 13, p.OnAccent, true)))))),
	)))))
	caption, target := d.tr("应用主题", "Apply theme"), key
	if d.prefs.Theme == key {
		caption, target = d.tr("恢复默认主题", "Restore default"), ""
	}
	return col(12, fixed(row(10, grow(d.title(d.tr("工作台主题", "Workbench theme"))), fixed(d.action("theme.apply:"+key, caption, true, !d.busy, func() {
		d.selectTheme(target)
	})))), fixed(preview), fixed(d.sub(plugin.Description)), fixed(d.sub(d.tr("也可以在设置中搜索「工作台主题」切换配色。", "You can also search for “theme” in Settings."))))(g)
}

func (d *Desktop) applyPalette(p palette) {
	if d.colors == p {
		return
	}
	d.colors = p
	d.Theme.Palette = material.Palette{Bg: p.Surface, Fg: p.Text, ContrastBg: p.Accent, ContrastFg: p.OnAccent}
}

// Only the built-in theme has extra shades for individual controls.
func (p palette) shade(original uint32, themed color.NRGBA) color.NRGBA {
	if p == defaultPalette() {
		return rgb(original)
	}
	return themed
}

func (p palette) hover() color.NRGBA { return theme.Palette(p).Hover() }

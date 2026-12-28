package pages

import (
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
)

const (
	minFontSize     = 12
	defaultFontSize = 14
	maxFontSize     = 22
)

type textPreferences struct {
	Language   string `json:",omitempty"`
	FontFamily string `json:",omitempty"`
	FontSize   int    `json:",omitempty"`
	FontStyle  string `json:",omitempty"`
}

func (p textPreferences) fontSize() int {
	if p.FontSize < minFontSize || p.FontSize > maxFontSize {
		return defaultFontSize
	}
	return p.FontSize
}

func (p *textPreferences) normalizeText() {
	if p.Language != "en" {
		p.Language = ""
	}
	if p.FontSize != p.fontSize() || p.FontSize == defaultFontSize {
		p.FontSize = 0
	}
	switch p.FontStyle {
	case "bold", "italic", "bold-italic":
	default:
		p.FontStyle = ""
	}
}

func (d *Desktop) tr(zh, en string) string {
	if d.prefs.Language == "en" {
		return en
	}
	return zh
}

// Keep the open menu local to the settings page. Only the chosen values are saved.
func (d *Desktop) textSettings(open *string, add func(string, string, string, W), segment func(string, string, bool, func()) W) {
	p := &d.prefs
	language := func(id, name, value string) layout.FlexChild {
		return fixed(segment("language:"+id, name, p.Language == value, func() {
			*open = ""
			if p.Language != value {
				p.Language = value
				d.savePrefs()
			}
		}))
	}
	languages := box(d.colors.Border, 8, inset(2, 2, row(0, language("zh", "简体中文", ""), language("en", "English", "en"))))
	add("语言 语言设置 中文 简体中文 英语 英文 language english chinese", d.tr("界面语言", "Language"), d.tr("切换工作台和设置中的显示语言。", "Choose the language for the workbench and settings."), languages)

	type choice struct{ value, label string }
	selector := func(id, title string, current *string, options []choice) W {
		selected := options[0]
		for _, opt := range options {
			if opt.value == *current {
				selected = opt
				break
			}
		}
		expanded := *open == id
		line := row(6, grow(d.singleLine(selected.label, d.color("dropdown.foreground", d.colors.Text))), fixed(glyph(downIcon, 16, d.colors.Muted)))
		toggle := d.navButton("settings:"+id, title+" · "+selected.label, expanded, inset(10, 6, line), func() {
			if expanded {
				*open = ""
			} else {
				*open = id
			}
		})
		items := []layout.FlexChild{fixed(box(d.color("dropdown.background", d.colors.Surface), 7, toggle))}
		if expanded {
			for _, opt := range options {
				active := opt == selected
				item := inset(10, 5, d.label(opt.label, 13, d.colors.Text, active))
				if active {
					item = box(d.colors.Selection, 6, item)
				}
				items = append(items, fixed(d.navButton("settings:"+id+":"+opt.value, opt.label, active, item, func() {
					*open = ""
					if opt.value != *current {
						*current = opt.value
						d.savePrefs()
					}
				})))
			}
		}
		return func(g C) D {
			g.Constraints.Max.X = min(g.Sp(210), g.Constraints.Max.X)
			g.Constraints.Min.X = g.Constraints.Max.X
			return col(2, items...)(g)
		}
	}
	families := d.fontFamilies()
	fonts := []choice{{"", d.tr("默认字体", "Default font")}}
	for _, name := range families {
		fonts = append(fonts, choice{name, name})
	}
	title := d.tr("界面字体", "Font family")
	desc := d.tr("工作台和插件页面共用界面字体。代码和终端保持等宽。", "Applies to the workbench and plugin pages. Code and terminals stay monospaced.")
	if p.FontFamily != "" && !slices.Contains(families, p.FontFamily) {
		desc = d.tr("所选字体不可用，已使用默认字体。", "The selected font is unavailable. Using the default.")
	}
	add("字体 字体族 font family "+strings.Join(families, " "), title, desc, selector("font", title, &p.FontFamily, fonts))

	size := p.fontSize()
	step := func(delta int, id, name, sign string) W {
		enabled := size+delta >= minFontSize && size+delta <= maxFontSize
		control := d.navButton("settings:size:"+id, name, false, inset(12, 4, d.label(sign, 15, d.colors.Text, true)), func() {
			if enabled {
				p.FontSize = size + delta
				d.savePrefs()
			}
		})
		if enabled {
			return control
		}
		return func(g C) D { return control(g.Disabled()) }
	}
	sizes := box(d.colors.Surface, 7, row(6, fixed(step(-1, "down", d.tr("减小字号", "Decrease font size"), "−")), fixed(d.label(strconv.Itoa(size), 14, d.colors.Text, true)), fixed(step(1, "up", d.tr("增大字号", "Increase font size"), "+"))))
	add("字体 字号 大小 font size", d.tr("字号", "Font size"), d.tr("调整界面和代码字号，范围 12–22，默认 14。", "Scale UI and code text from 12 to 22. Default 14."), sizes)
	title = d.tr("字体风格", "Font style")
	styles := []choice{{"", d.tr("常规", "Regular")}, {"bold", d.tr("粗体", "Bold")}, {"italic", d.tr("斜体", "Italic")}, {"bold-italic", d.tr("粗斜体", "Bold italic")}}
	add("字体风格 字形 字重 常规 加粗 粗体 斜体 font style regular bold italic", title, d.tr("缺少对应字形时使用最接近的样式。", "Uses the closest style the font supports."), selector("style", title, &p.FontStyle, styles))
	resetLabel := d.tr("恢复默认字体", "Reset font")
	reset := box(d.colors.Surface, 7, d.navButton("settings:reset-font", resetLabel, false, inset(11, 6, d.label(resetLabel, 13, d.colors.Text, false)), func() {
		*open = ""
		if p.FontFamily != "" || p.FontStyle != "" || size != defaultFontSize {
			p.FontFamily, p.FontStyle, p.FontSize = "", "", 0
			d.savePrefs()
		}
	}))
	add("字体 字号 字形 字体风格 font size style preview", d.tr("文字预览", "Preview"), "中文示例 · AplaResearch Aa Bb 0123", reset)
}

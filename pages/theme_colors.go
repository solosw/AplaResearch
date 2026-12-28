package pages

import (
	"image/color"
	"maps"
	"strconv"

	"aplaresearch/internal/theme"
	"aplaresearch/internal/vstheme"
	"aplaresearch/internal/vuepage"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const darkKey = "builtin:dark"

func basePalette(kind string) palette {
	switch kind {
	case "vs-dark":
		return palette{Background: rgb(0x1b2026), Surface: rgb(0x21272f), Text: rgb(0xe5ebf2), Muted: rgb(0xb2bdcb), Accent: rgb(0x80dcc9), OnAccent: rgb(0x102825), Selection: rgb(0x314849), Border: rgb(0x46515e), Panel: rgb(0x292f38), Danger: rgb(0xff968c)}
	case "hc-black":
		return palette{Background: rgb(0), Surface: rgb(0), Text: rgb(0xffffff), Muted: rgb(0xffffff), Accent: rgb(0xffff00), OnAccent: rgb(0), Selection: rgb(0x00376a), Border: rgb(0xffffff), Panel: rgb(0), Danger: rgb(0xff9a99)}
	case "hc-light":
		return palette{Background: rgb(0xffffff), Surface: rgb(0xffffff), Text: rgb(0), Muted: rgb(0), Accent: rgb(0x002a80), OnAccent: rgb(0xffffff), Selection: rgb(0xc1def9), Border: rgb(0), Panel: rgb(0xffffff), Danger: rgb(0x900000)}
	}
	return palette(theme.Default())
}

// Values have already passed vstheme.Validate or ParseColors.
func themeColor(s string) color.NRGBA {
	if len(s) <= 5 {
		expanded := []byte{'#'}
		for i := 1; i < len(s); i++ {
			expanded = append(expanded, s[i], s[i])
		}
		s = string(expanded)
	}
	n, _ := strconv.ParseUint(s[1:], 16, 32)
	if len(s) == 7 {
		return rgb(uint32(n))
	}
	c := rgb(uint32(n >> 8))
	c.A = uint8(n)
	return c
}

type themeColors map[string]color.NRGBA

func (c themeColors) get(id string, fallback color.NRGBA) color.NRGBA {
	if v, ok := c[id]; ok {
		return v
	}
	return fallback
}

func (c themeColors) palette(p palette) palette {
	p.Surface = c.get("editor.background", p.Surface)
	p.Text = c.get("editor.foreground", c.get("foreground", p.Text))
	p.Muted = c.get("descriptionForeground", p.Muted)
	p.Danger = c.get("errorForeground", p.Danger)
	p.Accent = c.get("textLink.foreground", c.get("focusBorder", p.Accent))
	p.Border = c.get("contrastBorder", c.get("panel.border", p.Border))
	p.Panel = c.get("editorWidget.background", p.Panel)
	p.Selection = c.get("selection.background", p.Selection)
	return p
}

func (d *Desktop) color(id string, fallback color.NRGBA) color.NRGBA {
	return d.appearance.colors.get(id, fallback)
}

func (d *Desktop) themedList(list *widget.List) material.ListStyle {
	s := material.List(d.Theme, list)
	s.Indicator.Color = d.color("scrollbarSlider.background", s.Indicator.Color)
	s.Indicator.HoverColor = d.color("scrollbarSlider.hoverBackground", s.Indicator.HoverColor)
	return s
}

func (d *Desktop) resolveTheme(key string) themeChoice {
	if key == darkKey {
		return themeChoice{key: key, title: "Apla Dark", colors: basePalette("vs-dark")}
	}
	for _, choice := range d.appearance.local {
		if choice.key == key {
			return choice
		}
	}
	for _, e := range d.endpoints {
		for _, c := range e.themes {
			if c.key == key {
				return d.pluginThemeChoice(c, e.name)
			}
		}
	}
	return themeChoice{title: d.tr("默认", "Default"), colors: defaultPalette()}
}

func (d *Desktop) syncTheme() {
	a := &d.appearance
	key, overrides := d.prefs.Theme, d.prefs.ThemeOverrides
	if a.preview {
		key, overrides = a.key, a.overrides
	}
	choice := d.resolveTheme(key)
	font := vuepage.Font{Family: d.prefs.FontFamily, Size: d.prefs.fontSize(), Style: d.prefs.FontStyle}
	if a.active == choice && a.activeOverrides == overrides && d.vue.font == font {
		return
	}
	d.vue.font = font
	a.active, a.activeOverrides = choice, overrides
	p, kind := choice.colors, "vs"
	if int(p.Surface.R)*299+int(p.Surface.G)*587+int(p.Surface.B)*114 < 128000 {
		kind = "vs-dark"
	}
	values := make(map[string]string)
	if v := choice.vs; v != nil {
		kind = v.Kind
		p = basePalette(kind)
		maps.Copy(values, v.Colors)
	}
	if overrides != "" {
		custom, err := vstheme.ParseColors([]byte(overrides))
		if err == nil {
			if choice.key == "" && len(custom) != 0 {
				p = basePalette(kind)
			}
			maps.Copy(values, custom)
		}
	}
	colors := make(themeColors, len(values))
	for k, v := range values {
		colors[k] = themeColor(v)
	}
	a.colors = colors
	p = colors.palette(p)
	d.applyPalette(p)
	css := colors.css(p)
	if choice.key == "" && len(values) == 0 {
		css["chat.requestBackground"] = "#eeece9"
		css["chat.requestBorder"] = "#d8d5cf"
		css["chat.sendBackground"] = "#e9b86d"
		css["chat.sendForeground"] = "#30271c"
	}
	d.syncVueTheme(kind, css)
}

func (c themeColors) css(p palette) map[string]string { return theme.Palette(p).CSS(c) }

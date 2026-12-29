// Package theme shares workbench colors between the desktop and standalone Vue windows.
package theme

import (
	"fmt"
	"image/color"
	"maps"
)

type Palette struct {
	Background, Surface, Text, Muted color.NRGBA
	Accent, Selection, Border, Panel color.NRGBA
	Danger, OnAccent                 color.NRGBA
}

func Default() Palette {
	rgb := func(v uint32) color.NRGBA {
		return color.NRGBA{R: byte(v >> 16), G: byte(v >> 8), B: byte(v), A: 255}
	}
	return Palette{
		Background: rgb(0xf0efed), Surface: rgb(0xffffff),
		Text: rgb(0x25272b), Muted: rgb(0x606572),
		Accent: rgb(0x24675c), Selection: rgb(0xe3eeea),
		Border: rgb(0xe3e4e7), Panel: rgb(0xf6f7f8),
		Danger: rgb(0xa9422b), OnAccent: rgb(0xffffff),
	}
}

func (p Palette) Hover() color.NRGBA {
	c := p.Text
	if p == Default() {
		c = color.NRGBA{}
	}
	c.A = 12
	return c
}

// CSS supplies every theme token plus defaults for common controls
// so native themes and partial VS Code themes work with the same page.
func (p Palette) CSS(c map[string]color.NRGBA) map[string]string {
	resolved := map[string]color.NRGBA{
		"editor.background": p.Surface, "editor.foreground": p.Text, "foreground": p.Text,
		"descriptionForeground": p.Muted, "errorForeground": p.Danger, "focusBorder": p.Accent,
		"sideBar.background": p.Background, "sideBar.foreground": p.Text, "textLink.foreground": p.Accent,
		"titleBar.activeBackground": p.Background, "titleBar.activeForeground": p.Text,
		"button.background": p.Accent, "button.foreground": p.OnAccent,
		"button.secondaryBackground": p.Selection, "button.secondaryForeground": p.Text,
		"input.background": p.Surface, "input.foreground": p.Text, "input.border": p.Border, "input.placeholderForeground": p.Muted,
		"list.activeSelectionBackground": p.Selection, "list.activeSelectionForeground": p.Text,
		"list.hoverBackground": p.Hover(), "list.hoverForeground": p.Text,
		"panel.background": p.Surface, "panel.border": p.Border, "editorWidget.background": p.Panel,
		"statusBar.background": p.Background, "statusBar.foreground": p.Text,
		"tab.activeBackground": p.Surface, "tab.activeForeground": p.Text, "tab.inactiveBackground": p.Panel, "tab.inactiveForeground": p.Muted,
		"notifications.background": p.Surface, "notifications.foreground": p.Text,
		"menu.background": p.Surface, "menu.foreground": p.Text,
	}
	maps.Copy(resolved, c)
	out := make(map[string]string, len(resolved))
	for k, v := range resolved {
		s := fmt.Sprintf("#%02x%02x%02x", v.R, v.G, v.B)
		if v.A != 255 {
			s += fmt.Sprintf("%02x", v.A)
		}
		out[k] = s
	}
	return out
}

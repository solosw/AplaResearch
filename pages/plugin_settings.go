package pages

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// SettingField describes a single desktop preference. Values are always strings.
type SettingField struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type"`
	Default     string   `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"`
}

const maxSettingText = 512

func validSettingText(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxSettingText &&
		strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.ContainsAny(s, "\u2028\u2029")
}

func (f SettingField) accepts(value string) bool {
	switch f.Type {
	case "toggle":
		return value == "true" || value == "false"
	case "text":
		return validSettingText(value)
	case "select":
		return slices.Contains(f.Options, value)
	}
	return false
}

func (f SettingField) initial() string {
	if f.Default == "" {
		switch f.Type {
		case "toggle":
			return "false"
		case "select":
			return f.Options[0]
		}
	}
	return f.Default
}

func validateSettingFields(fields []SettingField) error {
	if len(fields) < 1 || len(fields) > 16 {
		return errors.New("设置分类需要 1 至 16 个配置项")
	}
	ids := make(map[string]bool)
	for _, f := range fields {
		if !validUIID(f.ID) || ids[f.ID] || !validUITitle(f.Title) || !validSettingText(f.Description) {
			return errors.New("配置项标识重复或标识、标题、说明无效")
		}
		ids[f.ID] = true
		if f.Type == "select" {
			if len(f.Options) < 1 || len(f.Options) > 16 {
				return errors.New("选择框需要 1 至 16 个选项")
			}
			for i, option := range f.Options {
				if !validUITitle(option) || slices.Contains(f.Options[:i], option) {
					return errors.New("选项重复或名称无效")
				}
			}
		} else if len(f.Options) != 0 {
			return errors.New("仅选择框可以指定选项")
		}
		if !f.accepts(f.initial()) {
			return errors.New("配置项类型或默认值无效")
		}
	}
	return nil
}

func (d *Desktop) settingValue(e *uiEntry, id string) (string, error) {
	if e != nil && e.region == UISettings {
		for _, f := range e.Fields {
			if f.ID == id {
				// An upgrade may have removed an option or changed the field type.
				if value, ok := d.prefs.PluginSettings[e.prefKey()+":"+id]; ok && f.accepts(value) {
					return value, nil
				}
				return f.initial(), nil
			}
		}
	}
	return "", errors.New("找不到已注册的配置项")
}

// Each registered section keeps its own widgets across navigation and searches.
type settingForm map[string]*settingInput

type settingInput struct {
	toggle   widget.Bool
	expanded bool
	editor   *widget.Editor
	saved    string
}

func (d *Desktop) settingRow(e *uiEntry, f SettingField) W {
	return inset(0, 11, func(g C) D {
		if e.form == nil {
			e.form = make(settingForm)
		}
		control := e.form[f.ID]
		if control == nil {
			control = new(settingInput)
			e.form[f.ID] = control
		}
		id := e.key + ":" + f.ID
		value, _ := d.settingValue(e, f.ID)
		save := func(v string) {
			if d.prefs.PluginSettings == nil {
				d.prefs.PluginSettings = make(map[string]string)
			}
			d.prefs.PluginSettings[e.prefKey()+":"+f.ID] = v
			d.savePrefs()
		}
		labels := []layout.FlexChild{fixed(d.label(f.Title, 14, d.colors.Text, true))}
		if f.Description != "" {
			labels = append(labels, fixed(d.sub(f.Description)))
		}
		title := col(4, labels...)
		switch f.Type {
		case "toggle":
			control.toggle.Value = value == "true"
			if control.toggle.Update(g) {
				save(strconv.FormatBool(control.toggle.Value))
			}
			return row(16, grow(title), fixed(material.Switch(d.Theme, &control.toggle, f.Title).Layout))(g)
		case "text":
			if control.editor == nil {
				control.editor = &widget.Editor{SingleLine: true, Submit: true, MaxLen: maxSettingText}
			}
			if control.saved != value {
				if control.editor.Text() == control.saved {
					control.editor.SetText(value)
				}
				control.saved = value
			}
			editor := control.editor
			for ev, ok := editor.Update(g); ok; ev, ok = editor.Update(g) {
				if submit, ok := ev.(widget.SubmitEvent); ok && submit.Text != value && f.accepts(submit.Text) {
					save(submit.Text)
				}
			}
			text := editor.Text()
			button := d.action("settings:save:"+id, d.tr("保存", "Save"), false, text != value && f.accepts(text), func() { save(text) })
			return col(8, fixed(title), fixed(row(8, grow(d.field(editor, "")), fixed(button))))(g)
		default:
			current := row(8, grow(d.singleLine(value, d.color("dropdown.foreground", d.colors.Text))), fixed(glyph(downIcon, 16, d.color("dropdown.foreground", d.colors.Muted))))
			choose := d.navButton("settings:select:"+id, f.Title+" · "+value, control.expanded, inset(9, 6, current), func() {
				control.expanded = !control.expanded
			})
			items := []layout.FlexChild{fixed(title), fixed(box(d.color("dropdown.background", d.colors.Surface), 7, choose))}
			if control.expanded {
				for i, option := range f.Options {
					optionLabel := func(hot bool) W {
						fg := d.color("dropdown.foreground", d.colors.Text)
						bg := d.color("dropdown.listBackground", d.colors.Panel)
						if hot {
							fg = d.color("list.hoverForeground", fg)
							bg = d.color("list.hoverBackground", d.colors.hover())
						} else if option == value {
							fg = d.color("list.activeSelectionForeground", fg)
							bg = d.color("list.activeSelectionBackground", bg)
						}
						return box(bg, 7, inset(9, 6, d.label(option, 13, fg, option == value)))
					}
					items = append(items, fixed(d.navControl("settings:option:"+id+":"+strconv.Itoa(i), option, option == value, optionLabel, func() {
						control.expanded = false
						if option != value {
							save(option)
						}
					})))
				}
			}
			return col(6, items...)(g)
		}
	})
}

func (d *Desktop) pluginSettings(g C, e *uiEntry, list *widget.List) D {
	heading := fixed(d.title(e.label()))
	if e.page != nil {
		return inset(28, 22, col(12, heading, grow(func(g C) D { return e.drawPanel(g, d) })))(g)
	}
	if e.Draw != nil {
		if e.Text != "" {
			heading = fixed(col(5, heading, fixed(d.sub(e.Text))))
		}
		return inset(28, 22, col(12, heading, grow(func(g C) D { return e.Draw(g, d) })))(g)
	}
	var rows []W
	if e.Text != "" {
		rows = append(rows, inset(0, 6, d.sub(e.Text)))
	}
	for _, f := range e.Fields {
		rows = append(rows, inset(0, 3, box(d.colors.Panel, 10, inset(16, 0, d.settingRow(e, f)))))
	}
	return inset(28, 22, col(12, heading, grow(func(g C) D {
		return d.themedList(list).Layout(g, len(rows), func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			return rows[i](g)
		})
	})))(g)
}

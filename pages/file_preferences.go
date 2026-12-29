package pages

import (
	"strconv"

	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"github.com/oligo/gvcode"
	"github.com/oligo/gvcode/gutter"
	"github.com/oligo/gvcode/gutter/providers"
)

const (
	fileWrapKey    = ":editor:wrap"
	fileNumbersKey = ":editor:lineNumbers"
)

func (d *Desktop) filePreferences(e *uiEntry) []W {
	if e == nil || e.page == nil || e.page.registration == nil || !e.pinnedEditor() {
		return nil
	}
	if e.form == nil {
		e.form = make(settingForm)
	}
	toggle := func(suffix, title, description string, initial bool) W {
		key := e.prefKey() + suffix
		if e.form[suffix] == nil {
			e.form[suffix] = new(settingInput)
		}
		control := &e.form[suffix].toggle
		return func(g C) D {
			value := d.prefs.PluginSettings[key]
			control.Value = value == "true" || initial && value != "false"
			if control.Update(g) {
				if d.prefs.PluginSettings == nil {
					d.prefs.PluginSettings = make(map[string]string)
				}
				d.prefs.PluginSettings[key] = strconv.FormatBool(control.Value)
				d.savePrefs()
			}
			text := col(4, fixed(d.label(title, 14, d.colors.Text, true)), fixed(d.sub(description)))
			return row(16, grow(text), fixed(inset(10, 10, material.Switch(d.Theme, control, title).Layout)))(g)
		}
	}
	return []W{
		toggle(fileWrapKey, d.tr("自动折行", "Word wrap"), d.tr("长行按窗口宽度显示。按 Alt+Z 可单独切换当前文件。", "Wrap long lines to fit the editor. Alt+Z toggles the current file."), false),
		toggle(fileNumbersKey, d.tr("显示行号", "Show line numbers"), d.tr("在编辑器左侧显示每行的编号。", "Show line numbers to the left of the text."), true),
	}
}

func (p *codePage) applyFilePreferences(doc *codeDocument) {
	if p.filePrefKey == "" || doc == nil || doc.ed == nil {
		return
	}
	settings := p.d.prefs.PluginSettings
	// Keep a tab's Alt+Z override until the shared wrap preference changes.
	wrap := settings[p.filePrefKey+fileWrapKey] == "true"
	if doc.defaultWrap != wrap {
		doc.defaultWrap, doc.wrap = wrap, wrap
		doc.ed.WithOptions(gvcode.WrapLine(wrap))
	}
	numbers := settings[p.filePrefKey+fileNumbersKey] != "false"
	gutters := doc.ed.GutterManager()
	if gutters == nil {
		return
	}
	_, hidden := gutters.GetProvider(providers.LineNumberProviderID).(*hiddenLineNumbers)
	if numbers && hidden {
		doc.ed.WithOptions(gvcode.WithDefaultGutters(), gvcode.WithGutterGap(12))
	} else if !numbers && !hidden {
		doc.ed.WithOptions(gvcode.WithGutter(&hiddenLineNumbers{}), gvcode.WithGutterGap(0))
	}
}

// gvcode 0.8.2 keeps the last GutterWidth when its only provider is removed.
// A zero-width replacement keeps right-click hit testing aligned with the text.
type hiddenLineNumbers struct{ providers.LineNumberProvider }

func (*hiddenLineNumbers) Width(C, *text.Shaper, text.Parameters, int) unit.Dp { return 0 }
func (*hiddenLineNumbers) Layout(C, gutter.GutterContext) D                    { return D{} }

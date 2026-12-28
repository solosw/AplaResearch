package pages

import (
	"image"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestPluginSettingsValidation(t *testing.T) {
	text := SettingField{ID: "name", Type: "text", Title: "姓名", Default: strings.Repeat("名", 512)}
	if err := validateSettingFields([]SettingField{text}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]SettingField{
		nil, make([]SettingField, 17), {text, text},
		{{ID: "a:b", Type: "text", Title: "姓名"}},
		{{ID: "a", Type: "text", Title: " "}},
		{{ID: "a", Type: "text", Title: "姓名", Description: "a\x00b"}},
		{{ID: "a", Type: "text", Title: "姓名", Default: text.Default + "字"}},
		{{ID: "a", Type: "text", Title: "姓名", Options: []string{"红"}}},
		{{ID: "a", Type: "password", Title: "密码"}},
		{{ID: "a", Type: "toggle", Title: "开启", Default: "yes"}},
		{{ID: "a", Type: "select", Title: "颜色"}},
		{{ID: "a", Type: "select", Title: "颜色", Options: []string{"红", "红"}}},
		{{ID: "a", Type: "select", Title: "颜色", Options: []string{"红"}, Default: "蓝"}},
	} {
		if validateSettingFields(invalid) == nil {
			t.Errorf("accepted invalid fields %+v", invalid)
		}
	}
}

func TestPluginSettingsControls(t *testing.T) {
	setTestHome(t, t.TempDir())
	item := UIItem{ID: "view", Title: "图像预览", Text: "调整缩略图外观", Fields: []SettingField{
		{ID: "grid", Title: "显示网格", Type: "toggle"},
		{ID: "size", Title: "尺寸", Type: "select", Options: []string{"小图", "大图"}},
		{ID: "tag", Title: "图注", Description: "显示在图片下方", Type: "text", Default: "原图"},
	}}
	open := func(owner string) (*Desktop, *uiEntry) {
		t.Helper()
		d := newDesktop(t.Context(), func() {})
		t.Cleanup(d.Close)
		if err := d.RegisterUI(owner, UISettings, item); err != nil {
			t.Fatal(err)
		}
		return d, d.uiItems(UISettings)[0]
	}
	d, e := open("preview")
	check := func(d *Desktop, e *uiEntry, grid, size, tag string) {
		t.Helper()
		for id, want := range map[string]string{"grid": grid, "size": size, "tag": tag} {
			if got, err := d.settingValue(e, id); err != nil || got != want {
				t.Fatalf("%s = %q, %v, want %q", id, got, err, want)
			}
		}
	}
	check(d, e, "false", "小图", "原图")
	if _, err := d.settingValue(e, "missing"); err == nil {
		t.Fatal("accepted missing field")
	}
	var ops op.Ops
	var router input.Router
	settings := d.page("apla.settings")
	draw := func() {
		t.Helper()
		ops.Reset()
		size := image.Pt(920, 530)
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		if got := settings.Draw(g, d).Size; got != size {
			t.Fatalf("settings size %v", got)
		}
		router.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatalf("missing control %q", id)
		}
		d.buttons[id].Click()
		draw()
		draw()
	}
	d.show("apla.settings")
	draw()
	click("layout:settings:entry:" + e.key)
	if !d.settings || d.section != e.key {
		t.Fatal("section did not open")
	}
	for _, node := range router.AppendSemantics(nil) {
		if node.Desc.Class == semantic.Switch && node.Desc.Description == "显示网格" {
			b := node.Desc.Bounds
			p := b.Min.Add(b.Max).Div(2)
			pos := f32.Pt(float32(p.X), float32(p.Y))
			router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
			draw()
			break
		}
	}
	check(d, e, "true", "小图", "原图")
	click("layout:settings:select:" + e.key + ":size")
	click("layout:settings:option:" + e.key + ":size:1")
	check(d, e, "true", "大图", "原图")
	for _, query := range []string{"图像预览", "缩略图外观", "显示网格", "大图", "图片下方"} {
		clear(d.buttons)
		d.search.SetText(query)
		draw()
		if d.buttons["settings:open:"+e.key] == nil {
			t.Fatalf("search for %q did not find settings", query)
		}
	}
	e.form["tag"].editor.SetText("")
	if err := d.RegisterUI("preview", UISettings, item); err != nil {
		t.Fatal(err)
	}
	draw()
	check(d, e, "true", "大图", "原图")
	click("settings:save:" + e.key + ":tag")
	click("settings:open:" + e.key)
	if d.search.Text() != "" || d.section != e.key {
		t.Fatal("search result did not reopen the section")
	}
	restored, restoredEntry := open("preview")
	check(restored, restoredEntry, "true", "大图", "")
	other, otherEntry := open("viewer")
	check(other, otherEntry, "false", "小图", "原图")
	restored.prefs.PluginSettings[restoredEntry.prefKey()+":size"] = "已移除的选项"
	check(restored, restoredEntry, "true", "小图", "")
}

func TestPluginSettingsTwoWindows(t *testing.T) {
	setTestHome(t, t.TempDir())
	a, b := newDesktop(t.Context(), func() {}), newDesktop(t.Context(), func() {})
	defer a.Close()
	defer b.Close()
	a.prefs.PluginSettings = map[string]string{"preview:grid": "true"}
	b.prefs.PluginSettings = map[string]string{"preview:name": ""}
	if !a.savePrefs() || !b.savePrefs() || b.prefs.PluginSettings["preview:grid"] != "true" {
		t.Fatal("second window lost another field")
	}
	a.prefs.PluginSettings["preview:grid"] = "false"
	if a.savedPrefs.PluginSettings["preview:grid"] != "true" || !a.savePrefs() {
		t.Fatal("saved preferences were mutated in place or failed to save")
	}
	b.prefs.Mute = true
	if !b.persistPrefs(true) {
		t.Fatal("layout reset failed")
	}
	var restored Desktop
	restored.loadPrefs()
	if p := restored.prefs; !p.Mute || len(p.PluginSettings) != 2 || p.PluginSettings["preview:grid"] != "false" {
		t.Fatalf("layout reset overwrote settings: %+v", p)
	}
}

func TestPluginSettingsScrollingNavigation(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	var viewport image.Point
	for i := range 12 {
		item := UIItem{ID: "view", Title: "图像预览" + strconv.Itoa(i), Draw: func(g C, d *Desktop) D {
			viewport = g.Constraints.Max
			return D{Size: viewport}
		}}
		if err := d.RegisterUI("preview"+strconv.Itoa(i), UISettings, item); err != nil {
			t.Fatal(err)
		}
	}
	sections := d.uiItems(UISettings)
	last := sections[len(sections)-1]
	settings := d.page("apla.settings")
	draw := func() {
		settings.Draw(C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 360))}, d)
	}
	d.show("apla.settings")
	draw()
	lastButton := "layout:settings:entry:" + last.key
	if d.buttons[lastButton] != nil {
		t.Fatal("expected last entry below the fold")
	}
	d.show(last.key)
	draw()
	if d.buttons[lastButton] == nil || viewport.X <= 0 || viewport.Y <= 0 || viewport.Y >= 360 {
		t.Fatalf("selected section was not revealed or viewport not bounded: %v", viewport)
	}
}

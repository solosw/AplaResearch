package pages

import (
	"encoding/json"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/state"

	"gioui.org/f32"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (p preferences) write() error {
	_, err := p.save(preferences{}, false)
	return err
}

func storedPrefs(configDir string) (string, error) {
	var raw json.RawMessage
	err := state.Read(configDir, "desktop", &raw)
	return string(raw), err
}

func TestSettingsPreferences(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	d := Desktop{invalidate: func() {}, root: t.TempDir(), endpoint: "SSH · test", tool: "apla.plugins", tabs: []string{"apla.plugins"}}
	d.loadPrefs()
	if d.unread() != 0 {
		t.Fatal("first launch reported an error")
	}
	d.savePrefs()
	d.prefs.HideRight = true
	d.prefs.HideCenter = true
	d.prefs.LeftWidth, d.prefs.RightWidth, d.prefs.PairRatio = 220.5, 355.25, 0.375
	d.prefs.Mute = true
	d.tool = "apla.connection"
	d.tabs = append(d.tabs, d.tool)
	d.savePrefs()
	restored := Desktop{invalidate: func() {}}
	restored.loadPrefs()
	p := restored.prefs
	if !p.Mute || !p.HideRight || !p.HideCenter || p.HideLeft || p.LeftWidth != 220.5 || p.RightWidth != 355.25 || p.PairRatio != 0.375 || p.Tool != d.tool || !slices.Equal(p.Tabs, d.tabs) {
		t.Fatalf("wrong preferences: %+v", p)
	}
	if entries, err := os.ReadDir(d.root); err != nil || len(entries) != 0 {
		t.Fatalf("remote data changed: %v %v", entries, err)
	}
	dir := filepath.Join(home, "AplaResearch", "Config")
	if _, err := os.Stat(filepath.Join(dir, "state.vscdb")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "desktop.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected desktop.json: %v", err)
	}
}

func TestSettingsLegacyPreferences(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	dir := filepath.Join(home, "AplaResearch", "Config")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "desktop.json")
	const legacy = `{"Mute":true,"HideRight":true,"Tool":"apla.workspace","Tabs":["apla.workspace"]}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	restored := Desktop{invalidate: func() {}}
	restored.loadPrefs()
	if p := restored.prefs; p.StartOnDesktop || p.HideLeft || p.HideCenter || !p.HideRight || p.LeftWidth != 0 || p.RightWidth != 0 || p.PairRatio != 0 || !p.Mute || len(p.Servers) != 0 || restored.unread() != 0 {
		t.Fatalf("legacy preferences did not restore: %+v", p)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != legacy {
		t.Fatal("migration changed legacy preferences", err)
	}
	const changed = `{"Mute":false}`
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	next := Desktop{invalidate: func() {}}
	next.loadPrefs()
	if !next.prefs.Mute || !next.prefs.HideRight || next.unread() != 0 {
		t.Fatal("legacy file overrode migrated preferences")
	}
	next.prefs.StartOnDesktop = true
	if !next.savePrefs() {
		t.Fatal("save after migration failed")
	}
	restored.loadPrefs()
	if !restored.prefs.StartOnDesktop || !restored.prefs.Mute || !restored.prefs.HideRight {
		t.Fatal("save did not update migrated preferences")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != changed {
		t.Fatal("save changed legacy preferences", err)
	}
}

func TestSettingsMalformedPreferences(t *testing.T) {
	for _, source := range []string{"desktop.json", "state.vscdb"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			setTestHome(t, home)
			dir := filepath.Join(home, "AplaResearch", "Config")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			const invalid = `{"Mute":false,"Tool":123}`
			path := filepath.Join(dir, source)
			if source == "desktop.json" {
				if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := state.Write(dir, "desktop", json.RawMessage(invalid)); err != nil {
				t.Fatal(err)
			}
			d := Desktop{invalidate: func() {}}
			d.setPrefs(preferences{Mute: true})
			d.loadPrefs()
			if d.unread() != 1 || !d.prefs.Mute {
				t.Fatal("invalid preferences were applied without an error")
			}
			if d.savePrefs() || d.unread() != 2 {
				t.Fatal("save did not report malformed preferences")
			}
			if source == "desktop.json" {
				if data, err := os.ReadFile(path); err != nil || string(data) != invalid {
					t.Fatal("malformed legacy preferences changed", err)
				}
			} else if data, err := storedPrefs(dir); err != nil || data != invalid {
				t.Fatal("malformed database preferences changed", err)
			}
		})
	}
}

func TestSettingsInvalidPaneSizes(t *testing.T) {
	setTestHome(t, t.TempDir())
	dir, err := prefsDir(true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	data := []byte(`{"HideLeft":true,"HideCenter":true,"HideRight":true,"LeftWidth":-12,"RightWidth":1e20,"PairRatio":1,"Mute":true}`)
	if err := dir.WriteFile("desktop.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	d := Desktop{invalidate: func() {}}
	d.loadPrefs()
	if p := d.prefs; !p.HideLeft || p.HideCenter || !p.HideRight || p.LeftWidth != 0 || p.RightWidth != 0 || p.PairRatio != 0 || !p.Mute {
		t.Fatalf("invalid stored layout was not normalized: %+v", p)
	}
	d.prefs.LeftWidth = float32(math.Inf(1))
	d.prefs.RightWidth = float32(math.NaN())
	d.prefs.PairRatio = -0.2
	d.prefs.HideCenter = true
	if !d.savePrefs() {
		t.Fatal("invalid dimensions prevented saving preferences")
	}
	if p := d.prefs; p.HideCenter || p.LeftWidth != 0 || p.RightWidth != 0 || p.PairRatio != 0 {
		t.Fatalf("invalid layout committed: %+v", p)
	}
}

func TestSettingsTwoWindows(t *testing.T) {
	setTestHome(t, t.TempDir())
	a := newDesktop(t.Context(), func() {})
	b := newDesktop(t.Context(), func() {})
	a.prefs.Servers = []sshProfile{{Target: "dev@lab", Port: 22, Auth: "password"}}
	if !a.savePrefs() {
		t.Fatal("failed to add server")
	}
	a.prefs.Servers[0].Fingerprint = "SHA256:lab"
	a.prefs.HideRight = true
	a.prefs.LeftWidth = 259
	a.prefs.Theme = "night"
	if !a.savePrefs() {
		t.Fatal("failed to confirm fingerprint")
	}
	b.prefs.Mute = true
	b.prefs.HideCenter, b.prefs.RightWidth, b.prefs.PairRatio = true, 316, 0.42
	if !b.savePrefs() || !b.prefs.HideRight || b.prefs.LeftWidth != 259 || b.prefs.Theme != "night" || !slices.Equal(b.prefs.Servers, a.prefs.Servers) {
		t.Fatalf("notification change lost latest settings: %+v", b.prefs)
	}
	a.prefs.StartOnDesktop = true
	a.prefs.Servers[0].Name = "实验室"
	a.prefs.HideLeft = true
	a.prefs.LeftWidth = 266
	if !a.savePrefs() || !a.prefs.Mute || a.prefs.RightWidth != 316 || a.prefs.PairRatio != 0.42 {
		t.Fatal("profile edit lost another window's changes")
	}
	if !a.prefs.HideLeft || !a.prefs.HideRight || a.prefs.HideCenter {
		t.Fatal("merging two valid layouts hid all three panes")
	}
	b.show("apla.settings")
	var ops op.Ops
	settings := b.page("apla.settings")
	b.button("settings:reset").Click()
	settings.Draw(C{Ops: &ops, Now: time.Now(), Constraints: layout.Exact(image.Pt(920, 530))}, b)
	var restored Desktop
	restored.loadPrefs()
	if p := restored.prefs; p.HideLeft || p.HideCenter || p.HideRight || p.LeftWidth != 0 || p.RightWidth != 0 || p.PairRatio != 0 ||
		!p.Mute || !p.StartOnDesktop || p.Theme != "night" || !slices.Equal(p.Servers, a.prefs.Servers) || p.Servers[0].Fingerprint != "SHA256:lab" {
		t.Fatalf("layout reset replaced another window's settings: %+v", p)
	}
	b.ssh = sshState{mode: "verify", index: 0, fingerprint: "SHA256:pending"}
	b.intent = workspaceIntent{endpoint: "SSH · dev@lab"}
	a.prefs.Servers = nil
	if !a.savePrefs() {
		t.Fatal("failed to remove server")
	}
	b.prefs.Mute = false
	if !b.savePrefs() || b.ssh.mode != "" || b.intent.endpoint != "" || b.connectionError == "" || b.unread() == 0 {
		t.Fatal("stale SSH verification survived a profile refresh")
	}
	restored.loadPrefs()
	if restored.prefs.Mute || len(restored.prefs.Servers) != 0 {
		t.Fatal("stale window resurrected deleted server or lost preference")
	}
}

func TestSettingsConcurrentUpdates(t *testing.T) {
	setTestHome(t, t.TempDir())
	a := Desktop{invalidate: func() {}}
	b := Desktop{invalidate: func() {}}
	a.prefs.Mute = true
	b.prefs.Servers = []sshProfile{{Target: "dev@lab", Port: 22, Fingerprint: "SHA256:lab"}}
	done := make(chan bool, 1)
	go func() { done <- a.savePrefs() }()
	ok := b.savePrefs()
	if !<-done || !ok {
		t.Fatal("concurrent save failed")
	}
	var restored Desktop
	restored.loadPrefs()
	if !restored.prefs.Mute || !slices.Equal(restored.prefs.Servers, b.prefs.Servers) {
		t.Fatalf("lost concurrent update: %+v", restored.prefs)
	}
}

func TestSettingsRejectLinks(t *testing.T) {
	for _, name := range []string{"AplaResearch", "AplaResearch/Config", "AplaResearch/Config/desktop.json", "AplaResearch/Config/state.vscdb"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			setTestHome(t, home)
			path := filepath.Join(home, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			target := t.TempDir()
			switch filepath.Base(path) {
			case "state.vscdb":
				if err := state.Write(target, "desktop", preferences{Mute: true}); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(target, "state.vscdb")
			case "desktop.json":
				target = filepath.Join(target, "desktop.json")
				if err := os.WriteFile(target, []byte(`{"Mute":true}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			d := Desktop{invalidate: func() {}}
			d.loadPrefs()
			d.savePrefs()
			if d.unread() != 2 || d.prefs.Mute {
				t.Fatal("linked preferences were accepted")
			}
			if _, err := os.Readlink(path); err != nil {
				t.Fatal("link was replaced")
			}
		})
	}
}

func TestSettingsSearchLayout(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := &Desktop{Theme: material.NewTheme(), buttons: make(map[string]*widget.Clickable), endpoint: "本机", invalidate: func() {}}
	d.Theme.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	d.search.SingleLine = true
	settings := Settings()
	var ops op.Ops
	var router input.Router
	size := image.Pt(920, 530)
	draw := func() {
		t.Helper()
		ops.Reset()
		g := layout.Context{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		if got := settings.Draw(g, d); got.Size != size {
			t.Fatalf("settings size %v for %q", got.Size, d.search.Text())
		}
		router.Frame(&ops)
	}
	draw()
	if d.buttons["layout:settings:pane:right"] != nil {
		t.Fatal("right toggle shown without any panels")
	}
	if err := d.RegisterUI("demo", UIRight, UIItem{ID: "inspector", Title: "Inspector", Text: "test"}); err != nil {
		t.Fatal(err)
	}
	draw()
	var nav []string
	controls := make(map[string]image.Point)
	for _, n := range router.AppendSemantics(nil) {
		b := n.Desc.Bounds
		if n.Desc.Class == semantic.Button && b.Max.X <= 243 {
			nav = append(nav, n.Desc.Description)
		}
		if n.Desc.Class == semantic.Switch || n.Desc.Class == semantic.Button {
			controls[n.Desc.Description] = b.Min.Add(b.Max).Div(2)
		}
	}
	if !slices.Equal(nav, []string{"返回工作台", "偏好设置", "外观", "SSH 服务器", "插件管理", "通知中心"}) {
		t.Fatalf("unexpected navigation: %v", nav)
	}
	click := func(name string) {
		t.Helper()
		pos, ok := controls[name]
		if !ok || !pos.In(image.Rectangle{Max: size}) {
			t.Fatalf("missing or off-screen preference: %q", name)
		}
		p := f32.Pt(float32(pos.X), float32(pos.Y))
		router.Queue(pointer.Event{Kind: pointer.Press, Position: p, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: p})
		draw()
		draw() // Apply the invalidated frame so the next click sees newly enabled panes.
	}
	click("显示通知提示")
	for _, tc := range []struct {
		name                string
		left, center, right bool
	}{
		{"右栏", false, false, true}, {"左栏", true, false, true}, {"中栏", true, false, true},
		{"左栏", false, false, true}, {"中栏", false, true, true}, {"左栏", false, true, true},
		{"右栏", false, true, false}, {"左栏", true, true, false}, {"右栏", true, true, false},
		{"左栏", false, true, false}, {"中栏", false, false, false}, {"右栏", false, false, true},
	} {
		click(tc.name)
		if p := d.prefs; p.HideLeft != tc.left || p.HideCenter != tc.center || p.HideRight != tc.right {
			t.Fatalf("unexpected pane visibility after clicking %q: %+v", tc.name, p)
		}
	}
	if !d.prefs.HideRight || !d.prefs.Mute {
		t.Fatal("preferences did not respond to switch clicks")
	}
	servers := []sshProfile{{Name: "开发机", Target: "dev@example.test", Port: 22, Auth: "password"}}
	d.prefs.Servers = slices.Clone(servers)
	d.buttons["layout:settings:start:desktop"].Click()
	draw()
	restored := Desktop{invalidate: func() {}}
	restored.loadPrefs()
	if !restored.prefs.StartOnDesktop || !restored.prefs.Mute || !restored.prefs.HideRight {
		t.Fatalf("preferences did not persist: %+v", restored.prefs)
	}
	for _, tc := range []struct{ query, button string }{
		{"工作台主题", "layout:settings:theme:"}, {"外观", "layout:settings:theme:"},
		{"通用", "settings:connection"}, {"布局", "settings:reset"}, {"桌面", "layout:settings:start:desktop"},
		{"左栏", "layout:settings:pane:left"}, {"中栏", "layout:settings:pane:center"}, {"显示右侧面板", "layout:settings:pane:right"},
		{"通知", "settings:open:apla.notification"}, {"  sSh ", "settings:open:apla.connection"},
		{"连接管理", "settings:open:apla.connection"}, {"安装", "settings:open:apla.plugins"},
		{"Git仓库", "settings:open:apla.plugins"}, {"https git 仓库", "settings:open:apla.plugins"},
	} {
		clear(d.buttons)
		d.search.SetText(tc.query)
		draw()
		if d.buttons[tc.button] == nil {
			t.Fatalf("search for %q missing result %q", tc.query, tc.button)
		}
	}
	clear(d.buttons)
	d.search.SetText("无结果")
	draw()
	if len(d.buttons) != len(nav) {
		t.Fatal("unexpected controls in empty search")
	}
	d.buttons["layout:settings:entry:apla.settings"].Click()
	draw()
	if d.search.Text() != "" || d.section != "" {
		t.Fatal("preference entry did not clear search")
	}
	d.tool = "apla.plugins"
	d.tabs = []string{d.tool}
	d.buttons["settings:reset"].Click()
	draw()
	restored.loadPrefs()
	if p := restored.prefs; p.HideRight || !p.Mute || !p.StartOnDesktop || !slices.Equal(p.Servers, servers) || p.Tool != "apla.workspace" || len(p.Tabs) != 0 {
		t.Fatalf("layout reset failed or changed other preferences: %+v", p)
	}
	d.buttons["layout:settings:start:workspace"].Click()
	draw()
	restored.loadPrefs()
	if restored.prefs.StartOnDesktop {
		t.Fatal("last workspace option did not persist")
	}
}

func TestTextPreferences(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	t.Cleanup(d.Close)
	other := newDesktop(t.Context(), func() {})
	t.Cleanup(other.Close)
	d.show("apla.settings")
	var ops op.Ops
	var router input.Router
	size := image.Pt(920, 530)
	draw := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		d.Layout(g)
		router.Frame(&ops)
	}
	search := func(query string) { d.search.SetText(query); draw(); draw() }
	bounds := func(name string) image.Rectangle {
		t.Helper()
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Class == semantic.Button && n.Desc.Description == name && !n.Desc.Bounds.Empty() && n.Desc.Bounds.In(image.Rectangle{Max: size}) {
				return n.Desc.Bounds
			}
		}
		t.Fatalf("missing button %q at %v with search %q", name, size, d.search.Text())
		return image.Rectangle{}
	}
	click := func(name string) {
		t.Helper()
		b := bounds(name)
		pos := b.Min.Add(b.Max).Div(2)
		p := f32.Pt(float32(pos.X), float32(pos.Y))
		router.Queue(pointer.Event{Kind: pointer.Press, Position: p, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: p})
		draw()
		draw()
	}
	search("语言")
	bounds("偏好设置")
	click("English")
	for _, name := range []string{"Preferences", "Appearance", "SSH servers", "Plugins", "Notifications"} {
		bounds(name)
	}
	search("font family")
	click("Font family · Default font")
	click("Go Mono")
	search("字号")
	click("Increase font size")
	search("font style")
	click("Font style · Regular")
	click("Bold italic")
	want := textPreferences{Language: "en", FontFamily: "Go Mono", FontStyle: "bold-italic", FontSize: 15}
	if d.prefs.textPreferences != want || d.Theme.Face != desktopFonts().typeface("Go Mono") {
		t.Fatalf("live settings: %+v, %q", d.prefs.textPreferences, d.Theme.Face)
	}
	other.prefs.FontSize = maxFontSize
	if !other.savePrefs() {
		t.Fatal("could not change size in second window")
	}
	want.FontSize = maxFontSize
	restored := newDesktop(t.Context(), func() {})
	t.Cleanup(restored.Close)
	if restored.prefs.textPreferences != want || restored.Theme.Face != d.Theme.Face {
		t.Fatalf("merged preferences after restart: %+v", restored.prefs.textPreferences)
	}
	d.loadPrefs()
	for _, section := range []string{"apla.appearance", "apla.connection", "apla.plugins", "apla.notification", "apla.workspace", "apla.settings"} {
		d.show(section)
		draw()
		draw()
		if section == "apla.workspace" {
			bounds("Settings")
			bounds("Open folder")
		} else {
			bounds("Preferences")
		}
	}
	search("font size")
	click("Decrease font size")
	if d.prefs.fontSize() != maxFontSize-1 {
		t.Fatal("font size did not decrease")
	}
	search("preview")
	click("Reset font")
	if d.prefs.textPreferences != (textPreferences{Language: "en"}) {
		t.Fatalf("reset changed language: %+v", d.prefs.textPreferences)
	}
	search("language")
	click("简体中文")
	search("")
	click("返回工作台")
	bounds("设置")
	restored.loadPrefs()
	if restored.prefs.textPreferences != (textPreferences{}) {
		t.Fatalf("reset defaults were not persisted: %+v", restored.prefs.textPreferences)
	}
}

func TestTextPreferenceDefaults(t *testing.T) {
	for _, size := range []int{-1, 0, 11, 14, 23, 1000} {
		p := textPreferences{Language: "unknown", FontStyle: "unknown", FontSize: size}
		p.normalizeText()
		if p != (textPreferences{}) || p.fontSize() != 14 {
			t.Fatalf("invalid values not normalized: %+v", p)
		}
	}
}

func TestThemeSelector(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	t.Cleanup(d.Close)
	other := newDesktop(t.Context(), func() {})
	t.Cleanup(other.Close)
	light := defaultPalette()
	dark := palette{
		Background: rgb(0x15181f), Surface: rgb(0x20252f), Text: rgb(0xf4f6fa), Muted: rgb(0xc3cedb),
		Accent: rgb(0x82edcc), OnAccent: rgb(0x123329), Selection: rgb(0x2c4351),
		Border: rgb(0x52627d), Panel: rgb(0x242c39), Danger: rgb(0xff998e),
	}
	choices := []themeChoice{{title: "默认", colors: light}, {key: "night", title: "夜色", colors: dark}}
	var ops op.Ops
	var router input.Router
	draw := func(options []themeChoice) string {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Constraints: layout.Exact(image.Pt(600, 100))}
		d.themeSelector(options)(g)
		router.Frame(&ops)
		var selected []string
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Class == semantic.Button && n.Desc.Selected {
				selected = append(selected, n.Desc.Description)
			}
		}
		if len(selected) != 1 {
			t.Fatalf("selected themes = %v", selected)
		}
		return selected[0]
	}
	if draw(choices) != "默认" {
		t.Fatal("default theme was not selected")
	}
	d.buttons["layout:settings:theme:night"].Click()
	draw(choices)
	if draw(choices) != "夜色" || draw(choices[:1]) != "默认" || d.prefs.Theme != "night" {
		t.Fatal("an unavailable theme must fall back without losing the preference")
	}
	d.applyPalette(dark)
	if d.colors != dark || d.Theme.Bg != dark.Surface || d.Theme.Fg != dark.Text || d.Theme.ContrastBg != dark.Accent || d.Theme.ContrastFg != dark.OnAccent || other.colors != light || other.Theme.Fg != light.Text {
		t.Fatal("theme was not applied to just the selected window")
	}
	other.loadPrefs()
	if other.prefs.Theme != "night" {
		t.Fatal("theme choice did not persist")
	}
	d.buttons["layout:settings:theme:"].Click()
	draw(choices[:1])
	d.applyPalette(light)
	other.loadPrefs()
	if draw(choices) != "默认" || other.prefs.Theme != "" || d.Theme.Palette != other.Theme.Palette {
		t.Fatal("returning to the default theme did not clear the stored choice")
	}
}

func TestSettingsPluginModal(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	d.show("apla.plugins")
	var ops op.Ops
	size := image.Pt(920, 530)
	settings := d.page("apla.settings")
	draw := func() {
		ops.Reset()
		settings.Draw(C{Ops: &ops, Now: time.Now(), Constraints: layout.Exact(size)}, d)
	}
	var shown int
	d.pluginModal = func(g C) D {
		if g.Constraints != layout.Exact(size) {
			t.Errorf("dialog constrained to part of window: %v", g.Constraints)
		}
		shown++
		return D{Size: size}
	}
	draw()
	d.picker.onPackage = func(string) {}
	draw()
	d.clearPicker()
	draw()
	modal := d.pluginModal
	d.show("apla.settings")
	draw()
	if d.pluginModal != nil {
		t.Fatal("leaving plugins kept the previous dialog")
	}
	d.pluginModal = modal
	d.setClient(nil)
	if shown != 2 || d.pluginModal != nil {
		t.Fatalf("unexpected modal count %d or modal retained on disconnect", shown)
	}
}

func TestSettingsManagement(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	d.prefs.HideRight = true
	d.disconnected = false
	d.plugins = []link.Plugin{{ID: "test", Name: "外部示例", Enabled: true, Protocol: "jsonrpc"}}
	d.selected = "test"
	d.notify("示例消息", false)
	d.show("apla.settings")
	settings := d.page("apla.settings")
	var ops op.Ops
	for _, size := range []image.Point{image.Pt(920, 530), image.Pt(1160, 700)} {
		draw := func() {
			t.Helper()
			ops.Reset()
			g := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
			if got := settings.Draw(g, d); got.Size != size {
				t.Fatalf("settings %q, got size %v, want %v", d.section, got.Size, size)
			}
		}
		d.buttons = make(map[string]*widget.Clickable)
		d.search.SetText("插件管理")
		draw()
		d.buttons["settings:open:apla.plugins"].Click()
		draw()
		if d.section != "apla.plugins" || d.search.Text() != "" {
			t.Fatal("plugin search result did not open management")
		}
		draw()
		if d.buttons["plugin.pick:test"] == nil {
			t.Fatal("plugin manager did not render the plugin list")
		}
		d.buttons["plugin.pick:test"].Click()
		draw()
		draw()
		for _, id := range []string{"plugin.back", "plugin.settings", "plugin.usage", "plugin.advanced"} {
			if d.buttons[id] == nil {
				t.Fatalf("plugin detail missing %s", id)
			}
		}
		d.buttons["plugin.back"].Click()
		draw()
		d.buttons = make(map[string]*widget.Clickable)
		draw()
		if d.buttons["plugin.pick:test"] == nil || d.buttons["plugin.back"] != nil {
			t.Fatal("back did not return to the plugin list")
		}
		for _, id := range []string{"apla.connection", "apla.notification", "apla.plugins", "apla.settings"} {
			d.buttons["layout:settings:entry:"+id].Click()
			draw()
			if id == "apla.connection" {
				d.clearSSHSecrets()
				secret := d.ssh.secret
				secret.SetText("test draft")
				d.intent = workspaceIntent{endpoint: "SSH · dev@lab"}
				d.search.SetText("插件")
				draw()
				if d.intent.endpoint != "" {
					t.Fatal("search retained pending workspace selection")
				}
				if d.ssh.secret == secret || d.ssh.secret.Text() != "" {
					t.Fatal("search retained SSH input or its undo history")
				}
			}
			want := id
			if id == "apla.settings" {
				want = ""
			}
			if d.section != want || !d.settings || d.tool != "apla.workspace" || !d.prefs.HideRight {
				t.Fatalf("settings entry %q changed workbench state or did not render", id)
			}
		}
		if d.buttons["notify:read"] == nil || d.buttons["settings:reset"] == nil {
			t.Fatal("missing notification or preference controls")
		}
		d.buttons["layout:settings:back"].Click()
		draw()
		if d.settings || len(d.tabs) != 0 {
			t.Fatal("management page opened as workbench tab")
		}
		d.show("apla.settings")
	}
}

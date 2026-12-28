package pages

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestAppearanceWorkflow(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.setClient(desktopCore(t))
	d.show("apla.settings")
	var ops op.Ops
	var events input.Router
	draw := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Source: events.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(960, 580))})
		events.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatalf("control %q missing on %q, %s", id, d.section, d.appearance.problem)
		}
		d.buttons[id].Click()
		draw()
		draw()
	}
	draw()
	click("layout:settings:entry:apla.appearance")
	click("appearance:import")
	click("appearance:browse")
	click("theme-picker:cancel")
	path := t.TempDir()
	for name, data := range map[string]string{
		"package.json": `{"publisher":"apla","name":"harbor","version":"1.0.0","contributes":{"themes":[
			{"id":"harbor-dark","label":"港湾夜间","uiTheme":"vs-dark","path":"./dark.json"},
			{"id":"harbor-light","label":"港湾白天","uiTheme":"vs","path":"./light.json"}
		]}}`,
		"dark.json":  `{"colors":{"editor.background":"#10212d","sideBar.background":"#0d1c28"}}`,
		"light.json": `{"colors":{"editor.background":"#ffffff"}}`,
	} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := &d.appearance
	a.source.SetText(path)
	draw()
	click("appearance:load")
	deadline := time.Now().Add(5 * time.Second)
	for a.pending != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		draw()
	}
	if len(a.local) != 2 || a.problem != "" {
		t.Fatalf("import failed: %v %s", a.local, a.problem)
	}
	const dark = "vscode:apla.harbor:harbor-dark"
	const light = "vscode:apla.harbor:harbor-light"
	delete(d.buttons, "layout:appearance:theme:"+light)
	a.search.SetText("夜间")
	draw()
	if d.buttons["layout:appearance:theme:"+light] != nil {
		t.Fatal("search failed")
	}
	click("layout:appearance:theme:" + dark)
	if d.prefs.Theme != "" || d.colors.Surface != rgb(0x10212d) || d.color("sideBar.background", color.NRGBA{}) != rgb(0x0d1c28) {
		t.Fatal("preview did not apply mapped colors")
	}
	click("appearance:cancel")
	if d.colors != defaultPalette() {
		t.Fatal("did not cancel preview")
	}
	click("layout:appearance:theme:" + dark)
	click("appearance:custom")
	a.custom.SetText(`{ /* tint */ "button.background":"#123a", }`)
	draw()
	draw()
	if d.color("button.background", color.NRGBA{}) != (color.NRGBA{0x11, 0x22, 0x33, 0xaa}) {
		t.Fatal("missing alpha override")
	}
	good := a.overrides
	a.custom.SetText(`{"button.background":"oops"}`)
	draw()
	draw()
	if a.invalid == "" || a.overrides != good {
		t.Fatal("invalid edit replaced working colors")
	}
	a.custom.SetText(good)
	draw()
	draw()
	click("appearance:apply")
	if d.prefs.Theme != dark || d.prefs.ThemeOverrides != good {
		t.Fatalf("not saved %q, %q", d.prefs.Theme, d.prefs.ThemeOverrides)
	}
	click("appearance:custom")
	click("layout:appearance:theme:" + light)
	click("layout:settings:entry:apla.settings")
	if d.colors.Surface != rgb(0x10212d) {
		t.Fatal("leaving settings leaked preview")
	}
	other := newDesktop(t.Context(), func() {})
	defer other.Close()
	other.attach("SSH · lab", desktopCore(t), &link.Snapshot{})
	other.syncTheme()
	if other.colors != d.colors || other.appearance.active.key != dark || other.appearance.colors["button.background"].A != 170 {
		t.Fatal("did not restore local theme across restart and core change")
	}
	click("layout:settings:entry:apla.appearance")
	click("appearance:reset")
	if d.prefs.Theme != dark || d.colors != defaultPalette() {
		t.Fatal("reset must be previewed first")
	}
	click("appearance:cancel")
	click("appearance:remove:" + dark)
	click("appearance:confirm")
	if d.prefs.Theme != "" || len(a.local) != 0 || d.prefs.ThemeOverrides != good {
		t.Fatal("removing pack corrupted preferences")
	}
}

func TestThemeKindsAndFallback(t *testing.T) {
	for _, kind := range []string{"vs", "vs-dark", "hc-light", "hc-black"} {
		p := basePalette(kind)
		if p.Surface == p.Text || p.Accent == p.OnAccent {
			t.Fatal(kind)
		}
		css := themeColors{"editor.background": themeColor("#abcd"), "custom.test": themeColor("#123")}.css(p)
		if css["editor.background"] != "#aabbccdd" || css["custom.test"] != "#112233" || css["input.foreground"] == "" {
			t.Fatal(kind)
		}
	}
}

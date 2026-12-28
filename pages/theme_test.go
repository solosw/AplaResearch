package pages

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestNightTheme(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.setClient(desktopCore(t))
	var ops op.Ops
	var router input.Router
	draw := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))})
		router.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatalf("missing control: %s", id)
		}
		d.buttons[id].Click()
		draw()
		draw()
	}
	manage := func(req link.Request) {
		t.Helper()
		d.manage(req)
		completeOperation(t, d)
		if d.warning != "" {
			t.Fatal(d.warning)
		}
		draw()
	}
	pkg := t.TempDir()
	const manifest = `{"id":"night","name":"夜色","version":"1.0.0","protocol":"theme","colors":{"text":"#f4f6fa","accent":"#82edcc"}}`
	if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	installTestArchive(t, d, testplugin.Archive(t, pkg))
	draw()
	if len(d.themeChoices()) != 1 {
		t.Fatal("newly installed theme was offered before enable")
	}
	activate := link.Request{Op: "enable", ID: "night", Enabled: true}
	manage(activate)
	choices := d.themeChoices()
	if len(choices) != 2 || d.colors != defaultPalette() || choices[1].colors.Accent != rgb(0x82edcc) {
		t.Fatalf("unexpected themes: %+v", choices)
	}
	if err := d.Call(t.Context(), "night", "", nil, nil); err == nil {
		t.Fatal("theme accepted a method call")
	}
	if conn, err := d.OpenStream(t.Context(), "night"); err == nil {
		conn.Close()
		t.Fatal("theme accepted a stream")
	}
	d.show("apla.plugins")
	draw()
	click("plugin.pick:night")
	if d.buttons["methods"] != nil {
		t.Fatal("theme opened RPC console")
	}
	key := choices[1].key
	click("theme.apply:" + key)
	if d.colors != choices[1].colors || d.Theme.Fg != rgb(0xf4f6fa) || d.prefs.Theme != key {
		t.Fatal("applying the selected theme failed")
	}
	d.show("apla.workspace")
	manage(link.Request{Op: "enable", ID: "night"})
	if d.colors != defaultPalette() || d.prefs.Theme != key || len(d.themeChoices()) != 1 {
		t.Fatal("disabled theme did not fall back")
	}
	manage(activate)
	if d.colors != choices[1].colors {
		t.Fatal("re-enabling did not restore the theme")
	}
	d.show("apla.settings")
	d.search.SetText("夜色")
	draw()
	click("layout:settings:theme:")
	if d.colors != defaultPalette() || d.prefs.Theme != "" {
		t.Fatal("selecting default did not clear theme")
	}
}

func TestThemeSource(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	attach := func(name, accent string) {
		d.attach(name, desktopCore(t), &link.Snapshot{
			Plugins: []link.Plugin{{ID: "ocean", Name: "海蓝", Enabled: true, Protocol: "theme"}},
			Themes:  map[string]link.Theme{"ocean": {"accent": accent}},
		})
		d.syncTheme()
	}
	attach("本机", "#123456")
	attach("SSH · lab", "#abcdef")
	choices := d.themeChoices()
	if len(choices) != 3 || choices[1].key == choices[2].key || choices[1].title == choices[2].title {
		t.Fatalf("ambiguous sources: %+v", choices)
	}
	d.selectTheme(choices[2].key)
	d.loadPrefs()
	d.syncTheme()
	if d.colors.Accent != rgb(0xabcdef) || d.colors.Text != defaultPalette().Text {
		t.Fatal("partial theme did not override just accent")
	}
	d.detach(d.connectionFor(d.client))
	d.syncTheme()
	if d.colors != defaultPalette() || d.prefs.Theme != choices[2].key {
		t.Fatal("same ID on another host replaced disconnected theme")
	}
	attach("SSH · lab", "invalid")
	if len(d.themeChoices()) != 2 || d.colors != defaultPalette() {
		t.Fatal("offered malformed remote colors")
	}
	attach("SSH · lab", "#654321")
	if d.colors.Accent != rgb(0x654321) {
		t.Fatal("did not apply updated theme on reconnect")
	}
}

package pages

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

func TestPluginControls(t *testing.T) {
	for _, size := range []image.Point{image.Pt(920, 530), image.Pt(1160, 700)} {
		t.Run(size.String(), func(t *testing.T) {
			setTestHome(t, t.TempDir())
			d := newDesktop(t.Context(), func() {})
			d.disconnected = false
			d.show("apla.plugins")
			if d.page("apla.plugins").Side != nil {
				t.Fatal("plugin service still needs a second pane")
			}
			page := d.page("apla.settings")
			var ops op.Ops
			var router input.Router
			frame := func() {
				t.Helper()
				ops.Reset()
				g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
				if got := page.Draw(g, d).Size; got != size {
					t.Fatalf("page size %v, want %v", got, size)
				}
				router.Frame(&ops)
			}
			click := func(id string) {
				t.Helper()
				b := d.buttons[id]
				if b == nil {
					t.Fatalf("missing control %q", id)
				}
				b.Click()
				frame()
				d.buttons = make(map[string]*widget.Clickable)
				frame()
			}
			frame()
			empty := false
			for _, n := range router.AppendSemantics(nil) {
				if n.Desc.Class == semantic.Switch || strings.Contains(n.Desc.Label, "公开方法") || strings.HasPrefix(n.Desc.Label, "apla.") {
					t.Errorf("unexpected built-in entry: %q", n.Desc.Label)
				}
				if n.Desc.Label == "还没有安装插件" {
					empty = true
				}
			}
			if !empty || d.detailList.Position.Count != 1 {
				t.Fatal("expected only the empty state without external plugins")
			}
			click("plugin.install")
			click("plugin.confirm:install:")
			if d.busy || d.buttons["plugin.browse"] != nil || d.buttons["plugin.zip.browse"] != nil || d.buttons["plugin.source:remote"] == nil || d.buttons["plugin.source:official"] == nil {
				t.Fatal("empty URL started install or ZIP source controls incorrect")
			}
			click("plugin.cancel")
			d.plugins = []link.Plugin{{ID: "first", Name: strings.Repeat("One", 100), Protocol: "jsonrpc", Enabled: true}, {ID: "second", Name: "Two", Protocol: "stream", Version: "2"}}
			d.selected = "first"
			d.methods = []string{"list", "info"}
			d.method = "list"
			d.output = strings.Repeat("previous result\n", 100)
			frame()
			click("plugin.filter:已停用")
			if d.buttons["plugin.pick:first"] != nil || d.buttons["plugin.pick:second"] == nil || d.detailList.Position.Count != 2 {
				t.Fatal("disabled filter should only show the disabled external plugin")
			}
			click("plugin.filter:已启用")
			if d.buttons["plugin.pick:first"] == nil || d.buttons["plugin.pick:second"] != nil {
				t.Fatal("enabled filter did not select the enabled plugin")
			}
			click("plugin.filter:全部")
			click("plugin.pick:first")
			if d.buttons["methods"] != nil || d.buttons["call"] != nil {
				t.Fatal("plugin settings exposed the RPC console before opening Advanced")
			}
			click("plugin.advanced")
			if d.buttons["methods"] == nil || d.buttons["call"] == nil || d.outputList.Position.Count == 0 {
				t.Fatal("RPC console or result missing")
			}
			click("method:info")
			d.params.SetText("invalid")
			click("call")
			if d.method != "info" || !strings.Contains(d.output, "JSON") {
				t.Fatal("service selection or argument validation missing")
			}
			click("plugin.back")
			click("plugin.pick:second")
			if d.selected != "second" || d.method != "" || d.output != "" || d.params.Text() != "{}" || d.buttons["call"] != nil {
				t.Fatal("selection leaked prior service state")
			}
			for _, n := range router.AppendSemantics(nil) {
				if strings.Contains(n.Desc.Label, "Desktop.OpenStream") {
					t.Error("stream details contain an internal Go API")
				}
			}
			click("plugin.update:second")
			click("plugin.confirm:update:second")
			click("plugin.cancel")
			click("plugin.remove:second")
			if d.buttons["plugin.confirm:uninstall:second"] == nil || d.busy {
				t.Fatal("uninstall requires confirmation")
			}
			click("plugin.cancel")
			click("plugin.back")
			d.disconnected = true
			click("plugin.enable:second")
			if d.busy {
				t.Fatal("disconnected action started")
			}
		})
	}
}

func TestPluginDetailSettings(t *testing.T) {
	u := newPluginSourceUI(t)
	d, m := u.d, &u.m
	w := d.active
	p := link.Plugin{ID: "demo", Name: "Demo", Protocol: "jsonrpc", Enabled: true, UsageEn: "Choose a folder.\nOpen the panel."}
	d.plugins = []link.Plugin{p}
	d.selected = p.ID
	d.syncSessionUI(w, &link.Snapshot{Plugins: d.plugins}, false)
	for _, owner := range []string{"demo", "other"} {
		item := UIItem{ID: "prefs", Title: owner, Fields: []SettingField{{ID: "option", Title: "Test option", Type: "toggle"}}}
		if err := d.registerUI(w, owner, UISettings, item, nil); err != nil {
			t.Fatal(err)
		}
	}
	u.frame()
	u.click("plugin.pick:demo")
	u.expect("Test option")
	if d.uiEntry("rpc:other:prefs").form != nil {
		t.Fatal("rendered another plugin's controls")
	}
	u.click("plugin.back")
	d.plugins[0].Enabled = false
	d.plugins[0].SettingsPage = true
	u.click("plugin.pick:demo")
	u.expect("启用后即可配置插件")
	u.click("plugin.usage")
	u.expect("Choose a folder.", "Open the panel.")
	if m.loading != nil {
		t.Fatal("disabled plugin requested settings")
	}
}

func TestPluginSettingsReplyIsolation(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	p := link.Plugin{ID: "demo", Name: "Demo", Enabled: true, Protocol: "jsonrpc", SettingsPage: true}
	snapshot := &link.Snapshot{Workspace: "/a", OpenWorkspaces: []string{"/a"}, Plugins: []link.Plugin{p}}
	d.attach("本机", desktopCore(t), snapshot)
	w := d.active
	var m pluginManager
	var ops op.Ops
	draw := func(ready bool) {
		ops.Reset()
		g := C{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(610, 330))}
		m.settings(g, d, p, ready)
	}
	for _, placement := range []string{`"region":"tab"`, `"region":"settings","open":true`, `"region":"settings"`} {
		ctx, cancel := context.WithCancel(w.bind(w.ctx))
		r := &settingsRequest{bound: ctx, language: "zh-CN", cancel: cancel, done: make(chan settingsResult, 1)}
		m.loading = r
		r.done <- settingsResult{raw: []byte(`{"id":"custom","title":"Custom","entry":"settings.js","source":"export default {}",` + placement + "}")}
		stale := placement == `"region":"settings"`
		if stale {
			d.syncSessionUI(w, snapshot, true)
		}
		draw(!stale)
		if stale {
			if ctx.Err() == nil || m.loading != nil {
				t.Fatal("stale installation retained a settings request")
			}
		} else if r.err == nil || d.buttons["plugin.retry"] == nil {
			t.Fatal("expected retry for invalid region or open flag")
		}
		if len(w.ui) > 0 {
			t.Fatal("invalid or stale page was registered")
		}
		m.leaveDetail()
	}
}

func TestPluginSearchExternalOnly(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.disconnected = false
	d.plugins = []link.Plugin{{ID: "system", Name: "系统信息", Description: "运行环境", Enabled: true, Protocol: "jsonrpc"}}
	d.warning = "插件扫描失败"
	var m pluginManager
	m.search.SingleLine = true
	var ops op.Ops
	var router input.Router
	for _, test := range []struct {
		query string
		match bool
	}{
		{"", true}, {"  SYSTEM  ", true}, {"系统信息", true}, {"运行环境", true},
		{"apla.layout", false}, {"apla.plugins.list", false}, {"apla.storage", false},
		{"插件存储", false}, {"按键读取", false}, {"通知中心", false},
	} {
		m.search.SetText(test.query)
		d.buttons = make(map[string]*widget.Clickable)
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))}
		m.draw(g, d)
		router.Frame(&ops)
		labels := make(map[string]bool)
		for _, n := range router.AppendSemantics(nil) {
			labels[n.Desc.Label] = true
		}
		if !labels[d.warning] {
			t.Errorf("search %q hid a scan error", test.query)
		}
		if (d.buttons["plugin.pick:system"] != nil) != test.match || labels["没有匹配的插件。"] == test.match {
			t.Errorf("unexpected plugin results for %q", test.query)
		}
	}
}

func TestPluginConsoleWhileCalling(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	snapshot := &link.Snapshot{Workspace: "/first", OpenWorkspaces: []string{"/first", "/second"},
		Plugins: []link.Plugin{{ID: "demo", Name: "Demo", Protocol: "jsonrpc", Enabled: true}, {ID: "other", Name: "Other"}}}
	d.attach("本机", desktopCore(t), snapshot)
	d.show("apla.plugins")
	d.methods, d.method = []string{"one", "two"}, "one"
	var ops op.Ops
	var router input.Router
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))}
		d.page("apla.plugins").Draw(g, d)
		router.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		frame()
		if d.buttons[id] == nil {
			t.Fatalf("missing %s", id)
		}
		d.buttons[id].Click()
		frame()
	}
	click("plugin.pick:demo")
	click("plugin.advanced")
	frame()
	router.Source().Execute(key.FocusCmd{Tag: &d.params})
	frame()
	if !router.Source().Focused(&d.params) {
		t.Fatal("parameter editor did not receive focus")
	}
	click("call")
	if !d.rpcBusy() || d.busy {
		t.Fatal("console call did not use workspace-local progress")
	}
	first := d.active
	status := d.output
	frame()
	router.Queue(key.EditEvent{Text: "changed"})
	frame()
	if d.params.Text() != "{}" {
		t.Fatal("parameter editor changed during the call")
	}
	click("method:two")
	click("methods")
	click("call")
	click("plugin.back")
	click("plugin.pick:other")
	click("plugin.install")
	click("plugin.enable:demo")
	if d.selected != "demo" || d.method != "one" || d.output != status || d.pluginModal != nil || d.busy {
		t.Fatal("active call allowed the form or plugin to change")
	}
	d.apply(&link.Snapshot{Workspace: "/second", OpenWorkspaces: snapshot.OpenWorkspaces, Plugins: snapshot.Plugins})
	click("plugin.pick:other")
	if d.selected != "other" || d.rpcBusy() || !d.sessionRunning(first) {
		t.Fatal("first workspace blocked the second workspace's plugin controls")
	}
}

func TestPluginPackageForms(t *testing.T) {
	u := newPluginSourceUI(t)
	d, m := u.d, &u.m
	workspace := d.workspace
	complete := func(id string) {
		t.Helper()
		u.click(id)
		completeOperation(t, d)
		u.frame()
	}
	src := t.TempDir()
	testplugin.Write(t, filepath.Join(src, "noop.exe"))
	writePackage := func(version int) string {
		t.Helper()
		manifest := fmt.Sprintf(`{"id":"demo","name":"Demo","version":"%d","entry":"noop.exe","protocol":"stream"}`, version)
		if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		return testplugin.Archive(t, src)
	}
	m.search.SetText("unmatched")
	u.frame()
	u.click("plugin.install")
	if d.pluginModal == nil || m.source != "remote" || !u.router.Source().Focused(&m.path) {
		t.Fatal("install dialog did not focus the ZIP URL")
	}
	// The back button is behind the window-wide modal.
	pos := f32.Pt(60, 28)
	u.router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
	u.frame()
	u.click("plugin.filter:已停用")
	u.click("plugin.scan")
	if m.filter != 0 || d.busy || !d.settings || d.section != "apla.plugins" || d.pluginModal == nil {
		t.Fatal("modal did not block background controls")
	}
	u.drop(testplugin.Archive(t, src))
	if m.problem == "" || m.form.Op != "install" || m.search.Text() != "unmatched" || len(d.plugins) != 0 {
		t.Fatal("ZIP without a manifest did not keep the form and search")
	}
	u.drop(writePackage(1))
	if m.problem != "" || m.form.Op != "install" || m.form.ID != "" || d.workspace != workspace {
		t.Fatalf("bad install preview: %+v %s", m.form, m.problem)
	}
	complete("plugin.confirm:install:")
	if d.pluginModal != nil || m.form.Op != "" || m.search.Text() != "" || d.current().Version != "1" || d.current().Enabled {
		t.Fatalf("install did not return to the plugin list: %s", m.problem)
	}
	m.search.SetText("unmatched")
	d.buttons = make(map[string]*widget.Clickable)
	u.frame()
	if d.buttons["plugin.pick:demo"] != nil {
		t.Fatal("search did not filter plugin rows")
	}
	m.search.SetText("  DEMO  ")
	complete("plugin.scan")
	complete("plugin.enable:demo")
	u.click("plugin.pick:demo")
	u.click("plugin.remove:demo")
	if !d.current().Enabled || m.form.Op != "" {
		t.Fatal("enabled plugin removable")
	}
	u.click("plugin.back")
	upgrade := writePackage(2)
	u.drop(upgrade)
	if m.problem != "" || !d.current().Enabled || d.current().Version != "1" || m.form.Op != "update" {
		t.Fatal("idle enabled plugin update was blocked")
	}
	u.click("plugin.cancel")
	u.click("plugin.pick:demo")
	u.click("plugin.update:demo")
	if m.source != "remote" {
		t.Fatal("update without a cached newer release should default to a ZIP URL")
	}
	u.drop(upgrade)
	if m.problem != "" || m.form.ID != "demo" || m.form.Op != "update" {
		t.Fatalf("bad update preview: %+v %s", m.form, m.problem)
	}
	complete("plugin.confirm:update:demo")
	if d.current().Version != "2" || !d.current().Enabled || m.detail != "demo" || m.form.Op != "" {
		t.Fatalf("did not return to updated details: %s", m.problem)
	}
	complete("plugin.enable:demo")
	u.click("plugin.remove:demo")
	complete("plugin.confirm:uninstall:demo")
	if len(d.plugins) != 0 || m.detail != "" || m.form.Op != "" || d.workspace != workspace {
		t.Fatal("uninstall did not return to the plugin list or changed workspace")
	}
	u.click("plugin.install")
	m.path.SetText("https://example.invalid/draft.zip")
	d.setClient(nil)
	d.buttons = make(map[string]*widget.Clickable)
	u.frame()
	if !d.disconnected || d.pluginModal != nil || d.buttons["plugin.install"] == nil || d.buttons["plugin.confirm:install:"] != nil {
		t.Fatal("disconnect did not return to the plugin list")
	}
	for _, n := range u.router.AppendSemantics(nil) {
		if strings.Contains(n.Desc.Label+n.Desc.Description, "https://example.invalid/draft.zip") {
			t.Fatal("disconnected plugin page still shows the previous draft")
		}
	}
}

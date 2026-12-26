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
			labels := make(map[string]bool)
			for _, n := range router.AppendSemantics(nil) {
				if n.Desc.Class == semantic.Switch {
					t.Fatal("built-in plugin has an enable switch")
				}
				labels[n.Desc.Label] = true
			}
			for _, method := range []string{"apla.workspace.current", "apla.layout.get", "apla.settings.get", "apla.plugins.list", "apla.connection.status", "apla.notification.show"} {
				id := method[:strings.LastIndexByte(method, '.')]
				if !labels[method] || methodDescriptions[method] == "" || !labels[methodDescriptions[method]] {
					t.Errorf("missing method or description for %s", method)
				}
				for _, action := range []string{"pick", "enable", "update", "remove"} {
					if d.buttons["plugin."+action+":"+id] != nil {
						t.Errorf("unexpected %s control for %s", action, id)
					}
				}
			}
			wantRows := 4 // One heading plus six built-ins in two columns.
			if size.X == 1160 {
				wantRows = 3
			}
			if got := d.detailList.Position.Count; got < wantRows {
				t.Fatalf("only %d rows visible, want at least %d for the built-ins", got, wantRows)
			}
			d.detailList.ScrollTo(wantRows)
			frame()
			for _, n := range router.AppendSemantics(nil) {
				labels[n.Desc.Label] = true
			}
			for _, method := range publicMethods("apla.storage") {
				if !labels[method] || !labels[methodDescriptions[method]] {
					t.Errorf("storage method or description missing after scrolling: %s", method)
				}
			}
			d.detailList.ScrollTo(0)
			frame()
			click("plugin.install")
			click("plugin.confirm:install:")
			if d.busy || d.buttons["plugin.browse"] == nil {
				t.Fatal("empty path started install or directory picker missing")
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

func TestPluginConsoleWhileCalling(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	snapshot := &link.Snapshot{Workspace: "/first", OpenWorkspaces: []string{"/first", "/second"},
		Plugins: []link.Plugin{{ID: "demo", Name: "Demo", Enabled: true}, {ID: "other", Name: "Other"}}}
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
	setTestHome(t, t.TempDir())
	t.Setenv("PATH", t.TempDir()) // Exercise Git failure and retry without invoking a network client.
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.setClient(desktopCore(t))
	d.show("apla.plugins")
	d.Refresh()
	completeOperation(t, d)
	workspace := d.workspace
	var m pluginManager
	m.search.SingleLine, m.path.SingleLine = true, true
	for i, page := range d.pages {
		if page.ID == "apla.plugins" {
			d.pages[i].Draw = m.draw
		}
	}
	var ops op.Ops
	var router input.Router
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))}
		d.page("apla.settings").Draw(g, d)
		router.Frame(&ops)
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatalf("missing control %q", id)
		}
		d.buttons[id].Click()
		frame()
		frame()
	}
	complete := func(id string) {
		t.Helper()
		click(id)
		completeOperation(t, d)
		frame()
	}
	checkRepository := func(confirm string) {
		t.Helper()
		var text strings.Builder
		for _, n := range router.AppendSemantics(nil) {
			text.WriteString(n.Desc.Label)
		}
		for _, want := range []string{"当前内核", "本地目录", "匿名", "HTTPS Git 仓库", "默认分支", "根目录", "预制包", "plugin.json", "可执行入口", "不会构建"} {
			if !strings.Contains(text.String(), want) {
				t.Errorf("package instructions missing %q", want)
			}
		}
		before := d.unread()
		for _, source := range []string{
			"https://user:secret@example.invalid/demo.git", "https://secret@example.invalid/demo.git",
			"https://example.invalid/demo.git?token=secret", "https://example.invalid/demo.git#secret",
			"http://example.invalid/demo.git", "ssh://example.invalid/demo.git", "file:///tmp/demo.git",
		} {
			m.path.SetText(source)
			click(confirm)
			if d.busy || d.pluginModal == nil || d.unread() != before || m.problem == "" || strings.Contains(m.problem, "secret") || strings.Contains(m.form.Path, "secret") || m.path.Text() != "" {
				t.Fatal("unsafe repository address submitted, echoed or dismissed")
			}
		}
		const repo = "https://example.invalid/demo.git"
		m.path.SetText(repo)
		complete(confirm)
		if d.pluginModal == nil || m.path.Text() != repo || m.form.Path != repo || !strings.Contains(m.problem, "Git") {
			t.Fatal("unavailable Git did not leave the repository ready to retry")
		}
	}
	src := filepath.Join(os.Getenv("HOME"), "package")
	if err := os.Mkdir(src, 0700); err != nil {
		t.Fatal(err)
	}
	old := nativeFolder
	defer func() { nativeFolder = old }()
	browse := func(chosen string) {
		t.Helper()
		nativeFolder = func(context.Context) (string, error) { return chosen, nil }
		want := chosen
		if chosen == "" {
			want = m.path.Text()
		}
		click("plugin.browse")
		deadline := time.After(3 * time.Second)
		for d.pickingPackage() {
			select {
			case <-wake:
				d.processPicker()
			case <-deadline:
				t.Fatal("directory picker did not return")
			}
		}
		frame()
		if d.busy || d.workspace != workspace || m.path.Text() != want || d.pluginModal == nil || !router.Source().Focused(&m.path) {
			t.Fatal("choosing a directory must only fill in the package path")
		}
	}
	writePackage := func(version int) {
		t.Helper()
		manifest := fmt.Sprintf(`{"id":"demo","name":"Demo","version":"%d","entry":"run","protocol":"stream"}`, version)
		if err := os.WriteFile(filepath.Join(src, "plugin.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "run"), []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m.search.SetText("unmatched")
	frame()
	click("plugin.install")
	if d.pluginModal == nil || !router.Source().Focused(&m.path) {
		t.Fatal("install dialog did not focus the package directory")
	}
	// The back button is behind the window-wide modal.
	pos := f32.Pt(60, 28)
	router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
	frame()
	click("plugin.filter:已停用")
	click("plugin.scan")
	if m.filter != 0 || d.busy || !d.settings || d.section != "apla.plugins" || d.pluginModal == nil {
		t.Fatal("modal did not block background controls")
	}
	checkRepository("plugin.confirm:install:")
	m.path.SetText("~/draft")
	browse("")
	browse(src)
	complete("plugin.confirm:install:")
	if m.problem == "" || m.form.Op != "install" || m.path.Text() != src || m.search.Text() != "unmatched" {
		t.Fatal("failed install did not keep the form, path and search")
	}
	writePackage(1)
	complete("plugin.confirm:install:")
	if d.pluginModal != nil || m.form.Op != "" || m.search.Text() != "" || d.current().Version != "1" || d.current().Enabled {
		t.Fatalf("install did not return to the plugin list: %s", m.problem)
	}
	m.search.SetText("unmatched")
	d.buttons = make(map[string]*widget.Clickable)
	frame()
	if d.buttons["plugin.pick:demo"] != nil {
		t.Fatal("search did not filter plugin rows")
	}
	m.search.SetText("  DEMO  ")
	complete("plugin.scan")
	complete("plugin.enable:demo")
	click("plugin.pick:demo")
	click("plugin.remove:demo")
	if !d.current().Enabled || m.form.Op != "" {
		t.Fatal("enabled plugin removable")
	}
	complete("plugin.enable:demo")
	click("plugin.update:demo")
	checkRepository("plugin.confirm:update:demo")
	browse(src)
	m.path.SetText(filepath.Join(src, "missing"))
	complete("plugin.confirm:update:demo")
	if m.problem == "" || m.form.Op != "update" || m.path.Text() != filepath.Join(src, "missing") {
		t.Fatal("failed update cleared the manually entered directory")
	}
	writePackage(2)
	m.path.SetText("~/package")
	complete("plugin.confirm:update:demo")
	if d.current().Version != "2" || m.detail != "demo" || m.form.Op != "" {
		t.Fatalf("did not return to updated details: %s", m.problem)
	}
	click("plugin.remove:demo")
	complete("plugin.confirm:uninstall:demo")
	if len(d.plugins) != 0 || m.detail != "" || m.form.Op != "" || d.workspace != workspace {
		t.Fatal("uninstall did not return to the plugin list or changed workspace")
	}
	click("plugin.install")
	m.path.SetText("~/draft")
	d.setClient(nil)
	d.buttons = make(map[string]*widget.Clickable)
	frame()
	if !d.disconnected || d.pluginModal != nil || d.buttons["plugin.install"] == nil || d.buttons["plugin.confirm:install:"] != nil {
		t.Fatal("disconnect did not return to the plugin list")
	}
	for _, n := range router.AppendSemantics(nil) {
		if strings.Contains(n.Desc.Label+n.Desc.Description, "~/draft") {
			t.Fatal("disconnected plugin page still shows the previous draft")
		}
	}
}

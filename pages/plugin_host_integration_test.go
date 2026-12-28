package pages

import (
	"encoding/json"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestPluginHostUIDemo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the system plugin")
	}
	pkg := t.TempDir()
	manifest, err := os.ReadFile("../plugins/system/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var plugin struct{ Entries map[string]string }
	if err := json.Unmarshal(manifest, &plugin); err != nil {
		t.Fatal(err)
	}
	entry := plugin.Entries[runtime.GOOS+"-"+runtime.GOARCH]
	if entry == "" {
		t.Skip("system plugin has no entry for this platform")
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", filepath.Join(pkg, entry), "../plugins/system")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build system: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	setTestHome(t, t.TempDir())
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.setClient(desktopCore(t))
	manage := func(req link.Request) {
		t.Helper()
		d.manage(req)
		completeOperation(t, d)
		if d.warning != "" {
			t.Fatalf("%s: %s", req.Op, d.warning)
		}
	}
	manage(link.Request{Op: "install", Path: pkg})
	manage(link.Request{Op: "enable", ID: "system", Enabled: true})
	workspace := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workspace, "子目录", "下级"), 0700); err != nil {
		t.Fatal(err)
	}
	manage(link.Request{Op: "workspace.open", Path: workspace})
	var router input.Router
	var ops op.Ops
	draw := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1080, 640))})
		router.Frame(&ops)
	}
	await := func(done func() bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for !done() {
			select {
			case <-wake:
				draw()
			case <-deadline:
				t.Fatalf("system stalled: %s, %s", d.output, d.events.text)
			}
		}
	}
	call := func(method, params string) {
		t.Helper()
		d.params.SetText(params)
		d.request(method)
		if !d.rpcBusy() {
			t.Fatalf("%s did not start", method)
		}
		await(func() bool { return !d.rpcBusy() })
		var result struct{ OK bool }
		if json.Unmarshal([]byte(d.output), &result) != nil || !result.OK {
			t.Fatalf("%s(%s): %s", method, params, d.output)
		}
	}
	check := func(count int) {
		t.Helper()
		for _, region := range []UIRegion{UITab, UISidebar, UIStatus, UIBottom, UISettings} {
			if got := len(d.uiItems(region)); got != count {
				t.Fatalf("%s has %d entries, want %d", region, got, count)
			}
		}
		if len(d.openTabs()) != count || count == 0 && (d.tool != "apla.workspace" || d.bottomPanel != "") {
			t.Fatalf("unexpected active views: %v, %s, %s", d.tabs, d.tool, d.bottomPanel)
		}
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatalf("button not rendered: %s", id)
		}
		d.buttons[id].Click()
		draw()
		draw()
	}
	// Rendering the open directory invokes sidebar.items through the real core.
	w := d.active
	loaded := func() bool {
		_, ok := d.events.folders[w.path]["system"]
		return ok
	}
	draw()
	await(loaded)
	if len(w.folders.entries) != 4 || len(d.events.folders[w.path]["system"]) != 0 {
		t.Fatalf("expected just the new folder tree: %+v, %v", w.folders.entries, d.events.folders)
	}
	entryButton := func(id string) string {
		t.Helper()
		item := w.folders.find("system", id)
		if item == nil {
			t.Fatalf("missing folder entry: %s", id)
		}
		return "layout:" + item.key(w)
	}
	activate := func(id, title, text string) {
		t.Helper()
		click(entryButton(id))
		await(func() bool { return !d.events.activating() })
		if got, body := d.sidebarResult(); got != title || !strings.Contains(body, text) {
			t.Fatalf("%s: %q, %q", id, got, body)
		}
	}
	if d.buttons[entryButton("path")] != nil || d.buttons[entryButton("environment")] != nil {
		t.Fatal("group did not start collapsed")
	}
	click(entryButton("workspaceInfo"))
	activate("environment", "运行环境", runtime.Version())
	activate("path", "工作区路径", w.path)
	click("layout:folder-actions:" + folderKey(w.endpoint, w.path))
	activate("check", "检查目录", "直接子项共 1 个")
	call("folderDemo", `{"action":"remove"}`)
	if len(w.folders.entries) != 1 || !w.folders.hasActions() {
		t.Fatal("removing the group should leave only the directory action")
	}
	call("folderDemo", `{"action":"clear"}`)
	if len(w.folders.entries) != 0 || d.events.active.Plugin != "" {
		t.Fatal("clearing the directory left an entry or a stale result")
	}
	call("folderDemo", "{}")
	if len(w.folders.entries) != 4 {
		t.Fatal("folderDemo did not restore the tree")
	}
	click("layout:refresh")
	await(loaded)
	if len(w.folders.entries) != 4 {
		t.Fatal("refresh duplicated the tree")
	}
	check(0)
	call("uiDemo", "{}")
	check(1)
	click("layout:ui:" + d.uiItems(UISidebar)[0].key)
	click("layout:ui:" + d.uiItems(UIStatus)[0].key)
	bottom := d.uiItems(UIBottom)[0]
	if d.tool != d.uiItems(UITab)[0].key || d.bottomPanel != bottom.key || !strings.Contains(bottom.Text, "Go  ") {
		t.Fatalf("unexpected tab %s, panel %s, summary %q", d.tool, d.bottomPanel, bottom.Text)
	}
	click("layout:apla.settings")
	section := d.uiItems(UISettings)[0]
	click("layout:settings:entry:" + section.key)
	for _, node := range router.AppendSemantics(nil) {
		if node.Desc.Class == semantic.Switch && node.Desc.Description == "显示 Go 版本" {
			b := node.Desc.Bounds
			p := b.Min.Add(b.Max).Div(2)
			pos := f32.Pt(float32(p.X), float32(p.Y))
			router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
			draw()
			break
		}
	}
	var restored Desktop
	restored.loadPrefs()
	if value, err := restored.settingValue(section, "showGo"); err != nil || value != "false" {
		t.Fatalf("switch did not persist: %q, %v", value, err)
	}
	click("layout:settings:back")
	call("uiDemo", "{}")
	check(1)
	if text := d.uiItems(UIBottom)[0].Text; strings.Contains(text, "Go  ") || !strings.Contains(text, "GOMAXPROCS") {
		t.Fatalf("unexpected refreshed summary: %q", text)
	}
	call("uiDemo", `{"action":"remove"}`)
	check(0)
	call("uiDemo", "{}")
	check(1)
	manage(link.Request{Op: "enable", ID: "system", Enabled: false})
	check(0)
	if len(w.folders.entries) != 0 {
		t.Fatal("disabled plugin still has directory entries")
	}
}

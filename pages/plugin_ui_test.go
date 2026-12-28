package pages

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"strconv"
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

func TestPluginUILayout(t *testing.T) {
	for _, scale := range []int{1, 2} {
		t.Run(strconv.Itoa(scale)+"x", func(t *testing.T) {
			setTestHome(t, t.TempDir())
			d := newDesktop(t.Context(), func() {})
			defer d.Close()
			drawn := make(map[string]image.Point)
			view := func(id, title string) UIItem {
				return UIItem{ID: id, Title: title, Draw: func(g C, d *Desktop) D {
					if g.Constraints.Max.X <= 0 || g.Constraints.Max.Y <= 0 {
						t.Fatalf("%s has empty bounds: %v", id, g.Constraints)
					}
					drawn[id] = g.Constraints.Max
					return D{Size: g.Constraints.Max}
				}}
			}
			add := func(region UIRegion, item UIItem) {
				t.Helper()
				if err := d.RegisterUI("demo", region, item); err != nil {
					t.Fatal(err)
				}
			}
			add(UITab, view("file", "笔记"))
			add(UIRight, view("index", "目录"))
			add(UIBottom, view("output", "输出"))
			add(UISettings, view("options", "显示选项"))
			add(UISidebar, UIItem{ID: "side", Title: "写笔记", Target: "file"})
			add(UIStatus, UIItem{ID: "status", Title: "查看输出", Target: "output"})
			add(UIToolbar, UIItem{ID: "top", Title: "查看目录", Target: "index"})
			clicks := 0
			add(UIToolbar, UIItem{ID: "refresh", Title: "刷新预览", OnClick: func(*Desktop) { clicks++ }})
			var router input.Router
			var ops op.Ops
			size := image.Pt(920*scale, 530*scale)
			draw := func() {
				clear(drawn)
				ops.Reset()
				d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: float32(scale), PxPerSp: float32(scale)}, Constraints: layout.Exact(size)})
				router.Frame(&ops)
			}
			click := func(title string) {
				t.Helper()
				var visible []string
				for _, node := range router.AppendSemantics(nil) {
					if node.Desc.Class != semantic.Button {
						continue
					}
					visible = append(visible, node.Desc.Description)
					if node.Desc.Description != title {
						continue
					}
					b := node.Desc.Bounds
					p := b.Min.Add(b.Max).Div(2)
					if !p.In(image.Rectangle{Max: size}) || b.Empty() {
						t.Fatalf("off-screen %s %v", title, b)
					}
					pos := f32.Pt(float32(p.X), float32(p.Y))
					router.Queue(pointer.Event{Kind: pointer.Press, Position: pos, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: pos})
					draw()
					draw()
					return
				}
				t.Fatalf("missing %q in %v", title, visible)
			}
			draw()
			click("写笔记")
			click("查看目录")
			click("查看输出")
			click("刷新预览")
			if len(drawn) != 3 || clicks != 1 || drawn["output"].Y >= size.Y/2 {
				t.Fatalf("panels=%v clicks=%d", drawn, clicks)
			}
			click("输出")
			before := drawn["file"].X
			click("隐藏右侧面板")
			if !d.prefs.HideRight || d.rightPanel == "" || drawn["file"].X <= before {
				t.Fatal("hiding right panel lost selection or failed to expand the editor", drawn)
			}
			click("展开右侧面板")
			if drawn["file"].X != before || drawn["index"].X == 0 {
				t.Fatal("failed to restore panel", drawn)
			}
			click("关闭 目录")
			if len(drawn) != 1 || d.rightPanel != "" || d.bottomPanel != "" || drawn["file"].X <= before {
				t.Fatal(drawn)
			}
			for _, node := range router.AppendSemantics(nil) {
				if node.Desc.Class == semantic.Button && (node.Desc.Description == "工作区" || strings.Contains(node.Desc.Description, "右侧面板") || node.Desc.Description == "文件夹信息") {
					t.Fatal("unexpected workspace or right panel control", node.Desc.Description)
				}
			}
			click("笔记")
			click("关闭 笔记")
			add(UITab, view("file", "新笔记"))
			if d.tool != "apla.workspace" || len(d.openTabs()) != 0 {
				t.Fatal("closed tab reopened")
			}
			draw()
			click("写笔记")
			if len(d.openTabs()) != 1 || drawn["file"].X == 0 {
				t.Fatal("tab did not reopen")
			}
			click("设置")
			click("显示选项")
			if drawn["options"].Y == 0 {
				t.Fatal("missing settings")
			}
			if err := d.OpenUI("demo", "output"); err != nil || d.settings || d.bottomPanel == "" {
				t.Fatal("opening output left settings on screen", err)
			}
			d.CloseUI("demo", "output")
			d.prefs.HideCenter, d.prefs.HideRight = true, true
			draw()
			click("写笔记")
			click("查看目录")
			if d.prefs.HideCenter || d.prefs.HideRight || len(drawn) != 2 {
				t.Fatal("hidden panel not revealed", drawn)
			}
			d.UnregisterUI("demo", "file")
			if len(d.uiItems(UISidebar)) != 0 || d.tool != "apla.workspace" || len(d.openTabs()) != 0 {
				t.Fatal("orphaned tab or button")
			}
			if err := d.OpenUI("demo", "options"); err != nil {
				t.Fatal(err)
			}
			d.UnregisterUI("demo", "")
			draw()
			if d.section != "" || len(d.ui) != 0 || d.rightPanel != "" {
				t.Fatal("registration survived removal")
			}
			for key := range d.buttons {
				if strings.Contains(key, ":go:demo:") {
					t.Fatal("stale widget", key)
				}
			}
			for _, region := range []UIRegion{UITab, UIRight, UIBottom} {
				name := func(i int) string { return string(region) + strconv.Itoa(i) + strings.Repeat("长标题", 9) }
				for i := range 9 {
					add(region, view(strconv.Itoa(i), name(i)))
				}
				if err := d.OpenUI("demo", "8"); err != nil {
					t.Fatal(err)
				}
				draw()
				click("上一个标签")
				if drawn["7"].X == 0 {
					t.Fatalf("%s: previous panel not selected", region)
				}
				click("下一个标签")
				click("关闭 " + name(8))
				if drawn["7"].X == 0 || len(d.uiItems(region)) != 8 {
					t.Fatalf("%s: closing last panel did not restore previous", region)
				}
				d.UnregisterUI("demo", "")
			}
		})
	}
}

func TestPluginUIValidation(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	tab := UIItem{ID: "notes", Title: "笔记", Text: "正文"}
	if err := d.RegisterUI("a", UITab, tab); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		owner  string
		region UIRegion
		item   UIItem
	}{
		{"b", UISidebar, UIItem{ID: "show", Title: "打开", Target: "notes"}},
		{"a", UIToolbar, UIItem{ID: "show", Title: "打开", Target: "apla.settings"}},
		{"a", UITab, UIItem{ID: "notes", Title: "新标题"}},
		{"a", UIRight, tab}, {"a", UIRegion("other"), tab}, {"a:b", UITab, tab},
		{"a", UIStatus, UIItem{ID: "button", Title: "注入\n标题", Target: "notes"}},
		{"a", UISettings, UIItem{ID: "cfg", Title: "选项"}},
	} {
		if d.RegisterUI(tc.owner, tc.region, tc.item) == nil {
			t.Error("accepted", tc)
		}
	}
	if len(d.ui) != 1 || d.ui[0].Title != "笔记" {
		t.Fatal("invalid update changed registry")
	}
	for _, raw := range []string{`{}`, `[]`, `{"id":"a","plugin":"victim"}`, `{"id":"a","draw":"foo"}`, `{"id":"a","field":"b"}`, `{"id":"a:b"}`, `{"id":"a"}{}`} {
		if _, err := decodeUIRequest("apla.layout.unregister", json.RawMessage(raw)); err == nil {
			t.Error("accepted", raw)
		}
	}
}

func TestPluginUIMultiplePages(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	d.attach("本机", client, &link.Snapshot{Root: "/root", Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"},
		Plugins: []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc"}}})
	a, b := d.active, d.sessionFor(client, "/b")
	open := func(region UIRegion, suffix string) *uiEntry {
		t.Helper()
		id := string(region) + suffix
		page := &pageRegistration{Region: region, ID: id, Title: id, Entry: "page.js", Source: "export default {}", Methods: []string{"read"}, Open: true}
		req := &uiRequest{UIItem: UIItem{ID: id, Title: id}, page: page}
		if _, err := d.handleUI(d.active, "demo", registerPage, req); err != nil {
			t.Fatal(err)
		}
		return d.uiEntry(uiKey(d.active, "demo", id))
	}
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))}
		d.Layout(g)
		router.Frame(&ops)
		if len(vueBounds(g)) != 3 {
			t.Fatal("expected one visible Vue page per region")
		}
	}
	regions := []UIRegion{UITab, UIRight, UIBottom}
	var first, second []*uiEntry
	var urls []string
	for _, region := range regions {
		first = append(first, open(region, "1"))
	}
	frame()
	for i, region := range regions {
		urls = append(urls, first[i].page.server.URL())
		second = append(second, open(region, "2"))
	}
	frame()
	for i, e := range first {
		if d.pageVisible(e) || !d.pageVisible(second[i]) || second[i].page.server == e.page.server {
			t.Fatal("independent page missing", e.key)
		}
		d.activateUI(e)
	}
	frame()
	d.display(d.connectionFor(client), b)
	if d.rightPanel != "" || d.bottomPanel != "" || d.tool != "apla.workspace" {
		t.Fatal("selection leaked to a new session")
	}
	for _, region := range regions {
		open(region, "1")
		open(region, "2")
	}
	frame()
	// An inactive page stays mounted but cannot route calls through the new session.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, urls[0]+"call", strings.NewReader(`{"method":"read"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://"+req.URL.Host)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply struct{ Error string }
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil || !strings.Contains(reply.Error, "工作区或插件已失效") {
		t.Fatalf("background call: %v %v", err, reply)
	}
	d.display(d.connectionFor(client), a)
	frame()
	for i, e := range first {
		if !d.pageVisible(e) || e.page.server.URL() != urls[i] {
			t.Fatal("lost selection or restarted page", e.key)
		}
		d.closeUI(e)
		if d.uiEntry(e.key) != nil || e.page.server != nil || !d.pageVisible(second[i]) {
			t.Fatal("close failed to release page or select neighbour", e.key)
		}
	}
	frame()
	for i := range 90 {
		id := "temp" + strconv.Itoa(i)
		region := regions[i%3]
		d.closeUI(open(region, id))
		if err := d.registerUI(a, "demo", region, UIItem{ID: id, Title: id, Text: "text"}, nil); err != nil {
			t.Fatal(err)
		}
		d.closeUI(d.uiEntry(uiKey(a, "demo", id)))
	}
	if len(a.ui) != 3 || len(b.ui) != 6 {
		t.Fatalf("unexpected registrations %d/%d", len(a.ui), len(b.ui))
	}
	target := second[1]
	if err := d.registerUI(a, "demo", UIToolbar, UIItem{ID: "show", Title: "打开", Target: target.ID}, nil); err != nil {
		t.Fatal(err)
	}
	d.closeUI(target)
	if len(d.uiItems(UIRight)) != 0 || target.page.server != nil {
		t.Fatal("closed panel is still mounted")
	}
	d.activateUI(d.uiEntry(uiKey(a, "demo", "show")))
	frame()
	if d.uiEntry(d.rightPanel) != target {
		t.Fatal("button lost its registered target")
	}
	d.removeSession(b)
	for _, e := range b.ui {
		if e.page.server != nil {
			t.Fatal("inactive session leaked page", e.key)
		}
	}
}

func TestPluginUISessionLifecycle(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	plugin := link.Plugin{ID: "demo", Enabled: true, Protocol: "jsonrpc", Version: "1"}
	snap := func(p link.Plugin) *link.Snapshot {
		return &link.Snapshot{Root: "/root", Plugins: []link.Plugin{p}, Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"}}
	}
	d.attach("本机", client, snap(plugin))
	a, b := d.active, d.sessionFor(client, "/b")
	first := a.bind(a.ctx)
	register := func(ctx context.Context, title string) error {
		const method = "apla.layout.registerTab"
		req, err := decodeUIRequest(method, json.RawMessage(`{"id":"view","title":"`+title+`","text":"ok"}`))
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.dispatchHost(hostCall{ctx: ctx, client: client, pluginID: plugin.ID, method: method, ui: req})
		return err
	}
	if err := register(first, "A"); err != nil {
		t.Fatal(err)
	}
	d.activateUI(a.ui[0])
	d.display(d.connectionFor(client), b)
	if len(d.openTabs()) != 0 || d.tool != "apla.workspace" {
		t.Fatal("stale selection")
	}
	if err := register(b.bind(b.ctx), "B"); err != nil {
		t.Fatal(err)
	}
	d.activateUI(b.ui[0])
	d.activateUI(a.ui[0])
	d.closeUI(a.ui[0])
	if err := register(first, "A2"); err != nil {
		t.Fatal(err)
	}
	if len(d.openTabs()) != 1 || d.openTabs()[0].Title != "B" || d.tool != b.ui[0].key {
		t.Fatal("background change leaked")
	}
	d.display(d.connectionFor(client), a)
	if d.openTabs()[0].Title != "A2" || d.uiEntry(d.tool) != a.ui[0] {
		t.Fatal("wrong session restored")
	}
	d.apply(snap(plugin))
	if err := register(first, "unchanged"); err != nil {
		t.Fatal(err)
	}
	plugin.Version = "2"
	d.apply(snap(plugin))
	if len(a.ui)+len(b.ui) != 0 || register(first, "old version") == nil {
		t.Fatal("old version survived")
	}
	second := a.bind(a.ctx)
	if err := register(second, "version 2"); err != nil {
		t.Fatal(err)
	}
	plugin.Enabled = false
	d.apply(snap(plugin))
	plugin.Enabled = true
	d.apply(snap(plugin))
	if register(second, "late") == nil || len(a.ui) > 0 {
		t.Fatal("disabled invocation was revived")
	}
	if err := register(a.bind(a.ctx), "re-enabled"); err != nil {
		t.Fatal(err)
	}
	d.setClient(nil)
	if len(d.openTabs()) > 0 || d.active != nil || len(d.tabs) != 0 {
		t.Fatal("disconnect left stale UI")
	}
}

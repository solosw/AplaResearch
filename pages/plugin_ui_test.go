package pages

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
	"aplaresearch/internal/vuepage"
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
	home := t.TempDir()
	setTestHome(t, home)
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	localPath, otherPath := t.TempDir(), t.TempDir()
	client := desktopCore(t)
	dir := filepath.Join(home, "AplaResearch", "Plugins", "demo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"id":"demo","name":"Demo","version":"1","entry":"where.exe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	testplugin.Write(t, filepath.Join(dir, "where.exe"))
	if _, err := client.Update(t.Context(), link.Request{Op: "enable", ID: "demo", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Update(t.Context(), link.Request{Op: "workspace.open", Path: otherPath}); err != nil {
		t.Fatal(err)
	}
	snap, err := client.Update(t.Context(), link.Request{Op: "workspace.open", Path: localPath})
	if err != nil {
		t.Fatal(err)
	}
	d.attach("本机", client, snap)
	a, b := d.active, d.sessionFor(client, otherPath)
	open := func(region UIRegion, suffix string) *uiEntry {
		t.Helper()
		id := string(region) + suffix
		page := &pageRegistration{Region: region, ID: id, Title: id, Entry: "page.js", Source: "export default {}", Methods: []string{"where"}, Open: true}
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
	// The background page must still reach its own plugin, including callbacks
	// on an inactive window where Gio wakes the event loop without a frame.
	checkBackground := func() {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, urls[0]+"call", strings.NewReader(`{"method":"where"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+req.URL.Host)
		req.Header.Set("Content-Type", "application/json")
		var reply struct {
			Result struct {
				Env  string
				Host struct{ Result struct{ Path string } }
			}
			Error string
		}
		done := make(chan error, 1)
		go func() {
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				defer resp.Body.Close()
				err = json.NewDecoder(resp.Body).Decode(&reply)
			}
			done <- err
		}()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case <-wake:
				d.ProcessHostCalls()
			case err := <-done:
				if err != nil || reply.Result.Env != a.path || reply.Result.Host.Result.Path != a.path || a.calls.Load() != 0 {
					t.Fatalf("background call: %v %+v", err, reply)
				}
				return
			case <-deadline:
				t.Fatal("background call stalled without a frame")
			}
		}
	}
	checkBackground()
	setTestHome(t, t.TempDir())
	remote := desktopCore(t)
	remoteSnap, err := remote.Update(t.Context(), link.Request{Op: "workspace.open", Path: localPath})
	if err != nil {
		t.Fatal(err)
	}
	// Identical path and page ID, but only the local core has where.exe.
	remoteSnap.Plugins = snap.Plugins
	d.attach(sshPrefix+"test", remote, remoteSnap)
	open(UITab, "1")
	checkBackground()
	if d.client != remote || d.active.path != a.path {
		t.Fatal("background RPC changed focus")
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

func TestPluginUIBackground(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	path := t.TempDir()
	attach := func(endpoint string) {
		d.attach(endpoint, desktopCore(t), &link.Snapshot{Workspace: path, OpenWorkspaces: []string{path}})
	}
	lease := func(server *vuepage.Page, body string) json.RawMessage {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "POST", server.URL()+"lease", strings.NewReader(body))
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
		var reply struct{ Result json.RawMessage }
		if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil || reply.Result == nil {
			t.Fatal(resp.Status, err)
		}
		return reply.Result
	}
	stopped := make(chan string, 3)
	open := func(owner string, region UIRegion) (*uiEntry, json.RawMessage) {
		t.Helper()
		w := d.active
		reg := &pageRegistration{ID: "same", Title: "Example", Region: region, Source: "export default {}", Entry: "page.js", Methods: []string{"ping", "stop"}, Open: true}
		if _, err := d.handleUI(w, owner, registerPage, &uiRequest{UIItem: UIItem{ID: reg.ID, Title: reg.Title}, page: reg}); err != nil {
			t.Fatal(err)
		}
		e := d.uiEntry(uiKey(w, owner, reg.ID))
		server, err := vuepage.Open(reg.Source, reg.Methods, func(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method == "stop" && vuepage.IsCleanup(ctx) {
				stopped <- w.endpoint
			}
			return json.RawMessage("true"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		e.page.server = server
		id := lease(server, `{"method":"ping","params":{},"close":"stop"}`)
		d.closeUI(e)
		if !e.background || !e.closed || d.pageVisible(e) || len(d.uiItems(region)) != 0 || len(d.openTabs()) != 0 || e.page.server != server || !server.KeepingAlive() {
			t.Fatal("live page was not hidden intact", region)
		}
		return e, id
	}
	attach("本机")
	local := d.active
	a, _ := open("terminal", UIBottom)
	b, id := open("acp", UITab)
	server, other := a.page.server, b.page.server
	shown := workspaceTreeFrame(t, d, "")
	if !shown["恢复 terminal · Example"] || !shown["结束 acp · Example"] {
		t.Fatal("missing background controls", shown)
	}
	attach(sshPrefix + "test")
	remote := d.active
	c, _ := open("terminal", UIBottom)
	d.prefs.Language = "en"
	shown = workspaceTreeFrame(t, d, "")
	if !shown["Reopen terminal · Example"] || !shown["End acp · Example"] {
		t.Fatal("missing English controls", shown)
	}
	d.filterWorkspaces(remote.endpoint)
	if workspaceTreeFrame(t, d, "")["End acp · Example"] || d.active != remote || !b.background {
		t.Fatal("host filter exposed or ended the local worker")
	}
	d.filterWorkspaces("")
	workspaceTreeFrame(t, d, "")
	key := folderKey(local.endpoint, path) + ":" + a.key
	workspaceTreeFrame(t, d, "resume:"+key)
	if d.active != local || a.background || !d.pageVisible(a) || a.page.server != server || !c.background {
		t.Fatal("reopened a different page or workspace")
	}
	d.closeUI(a)
	d.focusSession(remote)
	lease(other, `{"release":`+string(id)+`}`)
	if !d.pruneBackground() || findUI(local.ui, b.key) != nil || b.page.server != nil {
		t.Fatal("finished worker retained a background tab")
	}
	other.WaitForWorkers()
	workspaceTreeFrame(t, d, "")
	workspaceTreeFrame(t, d, "end:"+key)
	if d.active != remote || len(local.ui) != 0 || a.page.server != nil || !c.page.server.KeepingAlive() {
		t.Fatal("ending a task affected the other workspace")
	}
	server.WaitForWorkers()
	if len(stopped) != 1 || <-stopped != local.endpoint {
		t.Fatal("unexpected cleanup")
	}
	d.Close()
	if c.page.server != nil || len(stopped) != 1 || <-stopped != remote.endpoint {
		t.Fatal("desktop exit left a hidden page")
	}
}

func TestCenterToolAndShellTabs(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	snap := link.Snapshot{Workspace: "/test", Root: "/core", OpenWorkspaces: []string{"/test"}, Plugins: []link.Plugin{
		{ID: "files", Enabled: true, Protocol: "jsonrpc"}, {ID: "terminal", Enabled: true, Protocol: "jsonrpc"},
	}}
	d.attach("本机", client, &snap)
	w := d.active
	tools, shells := d.centerTabs(d.openTabs())
	if len(tools) != 2 || !tools[0].pinnedFiles() || tools[1] != w.terminal.tab || len(shells) != 0 || len(d.sidebarButtons()) != 0 {
		t.Fatalf("unexpected center tools: %v, shells %v", tools, shells)
	}
	files := tools[0]
	p := newCodePage(d, files.page, files.key)
	p.tree.root = &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
	files.page.editor = p
	var ops op.Ops
	var router input.Router
	width := 980
	frame := func(id string) map[string]image.Rectangle {
		t.Helper()
		if id != "" {
			b := d.buttons["layout:"+id]
			if b == nil {
				t.Fatal("missing button", id)
			}
			b.Click()
		}
		for range 3 {
			ops.Reset()
			d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(width, 560))})
			router.Frame(&ops)
		}
		nodes := map[string]image.Rectangle{}
		for _, node := range router.AppendSemantics(nil) {
			if node.Desc.Class == semantic.Button {
				nodes[node.Desc.Description] = node.Desc.Bounds
			}
		}
		return nodes
	}
	nodes := frame("")
	if nodes[files.label()].Empty() || nodes["终端"].Empty() || nodes[files.label()].Max.X > nodes["终端"].Min.X || d.tool != files.key {
		t.Fatal("missing pinned tabs", nodes)
	}
	add := func(id, title string) *uiEntry {
		reg := &pageRegistration{ID: "shell-" + id, Title: title, Open: true, Region: UITab, Source: "export default {}", Entry: "page.js", Methods: []string{"terminal.poll"}}
		if _, err := d.handleUI(w, "terminal", registerPage, &uiRequest{UIItem: UIItem{ID: reg.ID, Title: reg.Title}, page: reg}); err != nil {
			t.Fatal(err)
		}
		frame("")
		return d.uiEntry(d.tool)
	}
	a, b := add("a", "zsh"), add("b", "bash")
	nodes = frame("")
	if nodes["终端"].Empty() || nodes[a.label()].Empty() || nodes[b.label()].Empty() || nodes["新建终端"].Empty() || nodes["终端"].Max.Y > nodes[a.label()].Min.Y || nodes["新建终端"].Min.X < width-70 || !nodes["关闭 "+a.label()].Empty() || nodes["关闭 "+b.label()].Empty() {
		t.Fatal("wrong shell strip", nodes)
	}
	bridge := b.page.server
	frame("ui:" + files.key)
	if d.tool != files.key || files.page.editor != p || d.pageVisible(b) {
		t.Fatal("files not restored")
	}
	frame("ui:" + terminalTabKey)
	if d.tool != b.key || b.page.server != bridge || w.terminal.opening != nil {
		t.Fatal("switch started a new terminal")
	}
	s := a.page.shell
	params := json.RawMessage(`{"session":"a"}`)
	s.record("terminal.start", nil, params)
	data, _ := json.Marshal(map[string][]byte{"data": []byte(strings.Repeat("text\r\n", 101))})
	if !s.record("terminal.poll", params, data) || s.unread != 100 {
		t.Fatal("missing capped unread count")
	}
	frame("terminal:list")
	if !w.terminal.menu.visible {
		t.Fatal("terminal list did not open")
	}
	frame("terminal:pick:" + a.key)
	if d.tool != a.key || w.terminal.menu.visible || s.unread != 0 {
		t.Fatal("list did not restore session or reset count")
	}
	if !s.record("terminal.poll", params, json.RawMessage(`{"done":true}`)) || !s.done || s.failed {
		t.Fatal("missing normal exit state")
	}
	s.record("terminal.start", nil, json.RawMessage(`{"session":"new"}`))
	if s.record("terminal.poll", params, data) || s.unread != 0 || s.done {
		t.Fatal("stale shell updated a new session")
	}
	frame("ui-close:" + a.key)
	if d.tool != b.key || b.page.server != bridge {
		t.Fatal("closing shell lost sibling")
	}
	width = 510
	frame("")
	frame("ui-close:" + b.key)
	if d.tool != files.key || files.page.editor != p || len(d.openTabs()) != 1 {
		t.Fatal("closing last shell lost editor")
	}
	snap.Plugins = snap.Plugins[:1]
	d.apply(&snap)
	if w.terminal.tab != nil {
		t.Fatal("selector survived plugin disable")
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

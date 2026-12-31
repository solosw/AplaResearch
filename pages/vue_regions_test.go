package pages

import (
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestPageTitleUpdate(t *testing.T) {
	if !isUIMethod(updatePage) {
		t.Fatal("missing UI callback")
	}
	for _, bad := range []string{`{"id":"chat","title":" "}`, `{"id":"chat","title":"Hi","open":true}`, `{"id":"other:chat","title":"Hi"}`} {
		if _, err := decodeUIRequest(updatePage, json.RawMessage(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	req, err := decodeUIRequest(updatePage, json.RawMessage(`{"id":"chat","title":"新标题"}`))
	if err != nil {
		t.Fatal(err)
	}
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	w := &workspaceSession{}
	p := &pluginPage{registration: &pageRegistration{ID: "chat", Title: "原标题"}}
	e := &uiEntry{key: uiKey(w, "acp", "chat"), UIItem: UIItem{ID: "chat", Title: "原标题"}, page: p}
	w.ui = []*uiEntry{e}
	for _, owner := range []string{"other", "acp"} {
		if _, err := d.handleUI(w, owner, updatePage, req); err != nil {
			t.Fatal(err)
		}
		want := "原标题"
		if owner == "acp" {
			want = req.Title
		}
		if len(w.ui) != 1 || e.page != p || e.Title != want || p.registration.Title != want {
			t.Fatal("wrong page renamed or replaced", owner, e.Title)
		}
	}
}

func TestVuePageRegions(t *testing.T) {
	for _, region := range []string{"", "left", "tab", "right", "bottom", "settings", "toolbar", "status", "sidebar", "unknown"} {
		for _, editor := range []bool{false, true} {
			m := map[string]any{"id": "test", "title": "Test"}
			if region != "" {
				m["region"] = region
			}
			if editor {
				m["kind"] = "editor"
			} else {
				m["entry"] = "app.js"
				m["source"] = "export default {}"
			}
			raw, _ := json.Marshal(m)
			req, err := decodeUIRequest(registerPage, raw)
			valid := region == "" || region == "tab" || !editor && (region == "left" || region == "right" || region == "bottom" || region == "settings")
			if (err == nil) != valid {
				t.Errorf("editor=%v region=%q: %v", editor, region, err)
				continue
			}
			if valid && (region == "" && req.page.Region != UITab || region != "" && string(req.page.Region) != region) {
				t.Fatal("incorrect destination", region)
			}
		}
	}
}

func TestPageDataLimit(t *testing.T) {
	for _, n := range []int{16<<10 + 1, 128 << 10, 128<<10 + 1} {
		data := `{"value":"` + strings.Repeat("a", n-len(`{"value":""}`)) + `"}`
		raw := `{"id":"test","title":"Test","entry":"app.js","source":"export default {}","methods":["demo.take"],"data":` + data + "}"
		if _, err := decodeUIRequest(registerPage, json.RawMessage(raw)); (err == nil) != (n <= 128<<10) {
			t.Fatalf("data size %d: %v", n, err)
		}
	}
}

func TestVueCapabilityScope(t *testing.T) {
	const base = `{"id":"test","title":"Test","entry":"app.js","source":"export default {}",`
	for _, fields := range []string{
		`"region":"left","background":true`, `"region":"settings","background":true`,
		`"region":"right","sshMethod":"demo.open","methods":["demo.open"]`,
		`"sshMethod":"demo.open","methods":["demo.close"]`,
	} {
		if _, err := decodeUIRequest(registerPage, json.RawMessage(base+fields+"}")); err == nil {
			t.Errorf("accepted invalid page capabilities %s", fields)
		}
	}
	d, w := &Desktop{}, &workspaceSession{}
	for _, method := range []string{"other.open", "demo.badge", "demo.take", "demo.open"} {
		raw := fmt.Sprintf(base+`"background":true,"sshMethod":%q,"methods":[%q]}`, method, method)
		req, err := decodeUIRequest(registerPage, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		if method != "demo.open" {
			if _, err := d.handleUI(w, "demo", registerPage, req); err == nil || len(w.ui) != 0 {
				t.Errorf("accepted unauthorized method %s", method)
			}
			continue
		}
		page := &pluginPage{registration: req.page}
		next := *req.page
		next.SSHMethod = ""
		if page.matches(&next) {
			t.Fatal("reused page after revoking SSH method")
		}
		next = *req.page
		next.Background = false
		if page.matches(&next) {
			t.Fatal("reused page after revoking background permission")
		}
	}
}

func TestVueSettingsValidation(t *testing.T) {
	const base = `{"region":"settings","id":"options","title":"Options","entry":"options.js","source":"export default {}",`
	for _, extra := range []string{
		`"kind":"editor"`, `"kind":"html"`, `"owner":"other"`, `"fields":[]`,
		`"methods":["apla.settings.get"]`, `"methods":["load","load"]`,
	} {
		if _, err := decodeUIRequest(registerPage, json.RawMessage(base+extra+"}")); err == nil {
			t.Errorf("accepted settings page with %s", extra)
		}
	}
}

func TestVueSettingsPage(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client := desktopCore(t)
	snap := &link.Snapshot{Root: "/root", Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"}, Plugins: []link.Plugin{
		{ID: "demo", Enabled: true, Protocol: "jsonrpc"}, {ID: "other", Enabled: true, Protocol: "jsonrpc"},
	}}
	d.attach("本机", client, snap)
	a, b := d.active, d.sessionFor(client, "/b")
	register := func(w *workspaceSession, owner string) *uiEntry {
		t.Helper()
		raw := json.RawMessage(`{"id":"options","title":"Options","region":"settings","kind":"vue","entry":"options.js","source":"export default {}","methods":["load"],"open":true}`)
		req, err := decodeUIRequest(registerPage, raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.dispatchHost(hostCall{ctx: w.bind(w.ctx), client: client, pluginID: owner, method: registerPage, ui: req}); err != nil {
			t.Fatal(err)
		}
		e := findUI(w.ui, uiKey(w, owner, "options"))
		if e == nil || e.page == nil || e.region != UISettings || e.page.session != w || e.page.owner != owner {
			t.Fatal("incorrect settings page registration")
		}
		return e
	}
	var ops op.Ops
	size := image.Pt(920, 530)
	frame := func() image.Rectangle {
		ops.Reset()
		g := C{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		d.Layout(g)
		return vueBounds(g)[UISettings]
	}
	first := register(a, "demo")
	background := register(b, "demo")
	if !d.settings || d.section != first.key || !d.pageVisible(first) || d.pageVisible(background) || len(d.tabs) != 0 {
		t.Fatal("settings opened outside the active session")
	}
	if bounds := frame(); bounds.Empty() || bounds.Min.X < 243 || !bounds.In(image.Rectangle{Max: size}) || first.page.server == nil || background.page.server != nil {
		t.Fatal("missing or unbounded settings page", bounds)
	}
	server := first.page.server
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL()+"call", strings.NewReader(`{"method":"save"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+req.URL.Host)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unlisted method returned %d", resp.StatusCode)
	}
	other := register(a, "other")
	if frame().Empty() || d.pageVisible(first) || other.page.server == nil || other.page.server == server {
		t.Fatal("settings shared between owners")
	}
	d.search.SetText("options")
	if d.pageVisible(other) || !frame().Empty() {
		t.Fatal("settings covered search results")
	}
	d.show("apla.plugins")
	d.pluginSettingsPage = first
	if !d.pageVisible(first) || d.pageVisible(other) || d.pageVisible(background) {
		t.Fatal("detail page did not select exactly one owner")
	}
	d.pluginModal = func(C) D { return D{} }
	if d.pageVisible(first) {
		t.Fatal("settings covered modal")
	}
	d.pluginModal = nil
	if !frame().Empty() || d.pageVisible(first) {
		t.Fatal("detail selection leaked to the plugin list")
	}
	d.openUI(first)
	if frame().Empty() || first.page.server != server {
		t.Fatal("navigation restarted the page")
	}
	d.display(d.connectionFor(client), b)
	d.openUI(background)
	if d.pageVisible(first) || frame().Empty() || background.page.server == server {
		t.Fatal("workspace switch shared a page")
	}
	d.unregisterUI(a, "demo", "options")
	if first.page.server != nil || other.page.server == nil || background.page.server == nil {
		t.Fatal("unregister crossed a workspace or owner boundary")
	}
	d.unregisterUI(b, "demo", "")
	if background.page.server != nil || d.section != "" || !frame().Empty() {
		t.Fatal("active settings page survived unregistration")
	}
}

// An isolated ACP peer used by the desktop-to-plugin integration test.
func TestWorkspaceChatPeer(t *testing.T) {
	if os.Args[len(os.Args)-1] != "workspace-chat-peer" {
		return
	}
	in := json.NewDecoder(os.Stdin)
	for {
		var req struct {
			ID     int
			Method string
		}
		if in.Decode(&req) != nil {
			return
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"protocolVersion":1}`
		case "session/new":
			result = `{"sessionId":"sample"}`
		case "session/prompt":
			if err := os.WriteFile("review.txt", []byte("<new>"+strings.Repeat("x", 20<<10)+"\n"), 0600); err != nil {
				os.Exit(3)
			}
			fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sample","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"收到"}}}}`)
			result = `{"stopReason":"end_turn"}`
		default:
			os.Exit(2)
		}
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", req.ID, result)
	}
}

// Use real plugin binaries, core, page bridge and Gio frames.
func TestEmbeddedACP(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	if testing.Short() {
		t.Skip("builds the files and acp plugins")
	}
	packages := map[string]string{}
	for _, id := range []string{"files", "acp"} {
		packages[id] = buildPluginArchive(t, id)
	}
	setTestHome(t, t.TempDir())
	wake := make(chan struct{}, 1)
	invalidate := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	d := newDesktop(t.Context(), invalidate)
	defer d.Close()
	d.setClient(desktopCore(t))
	manage := func(req link.Request) {
		t.Helper()
		d.manage(req)
		completeOperation(t, d)
		if d.warning != "" {
			t.Fatal(d.warning)
		}
	}
	for _, id := range []string{"files", "acp"} {
		installTestArchive(t, d, packages[id])
		manage(link.Request{Op: "enable", ID: id, Enabled: true})
	}
	manage(link.Request{Op: "workspace.open", Path: t.TempDir()})
	var router input.Router
	var ops op.Ops
	size := image.Pt(1240, 760)
	frame := func() map[UIRegion]image.Rectangle {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		d.Layout(g)
		router.Frame(&ops)
		return vueBounds(g)
	}
	await := func(ready func() bool) {
		t.Helper()
		timeout := time.After(15 * time.Second)
		for !ready() {
			select {
			case <-wake:
				frame()
			case <-timeout:
				t.Fatalf("timed out: %s %s", d.warning, d.events.text)
			}
		}
		frame()
	}
	open := func(id string) {
		t.Helper()
		for _, item := range d.sidebarButtons() {
			if item.Plugin == id {
				d.activateSidebar(item)
				await(func() bool { return !d.events.activating() })
				return
			}
		}
		t.Fatal("missing sidebar button", id)
	}
	frame()
	editor := d.tool
	if e := d.uiEntry(editor); e == nil || e.page.editor == nil {
		t.Fatal("missing editor")
	}
	d.prefs.HideRight = true
	open("acp")
	if d.tool != editor || d.prefs.HideRight || d.rightPanel != "rpc:acp:chat-right" {
		t.Fatalf("opening chat displaced editor: %s %s %s", d.tool, d.rightPanel, d.events.text)
	}
	right := d.uiEntry(d.rightPanel).page
	if right.server == nil {
		t.Fatal("missing right server", right.err)
	}
	size = image.Pt(1280, 614)
	if bounds := frame()[UIRight]; bounds.Min.X != 916 || bounds.Max.X != 1266 || bounds.Max.Y != 600 || bounds.Min.Y < 24 {
		t.Fatalf("right web view did not clear the rounded frame: %v", bounds)
	}
	url := right.server.URL()
	open("acp")
	if right.server == nil || right.server.URL() != url || d.tool != editor {
		t.Fatal("reopening created a new page")
	}
	invoke := func(pageURL, method string, params map[string]any) json.RawMessage {
		t.Helper()
		route := "call"
		payload := map[string]any{"method": method, "params": params}
		if method == "chat.ping" {
			route = "lease"
			payload["close"] = "chat.reset"
		}
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), "POST", pageURL+route, strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://"+req.URL.Host)
		done := make(chan string, 1)
		go func() {
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				done <- err.Error()
			} else {
				data, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				done <- string(data)
			}
			invalidate()
		}()
		await(func() bool { return len(done) > 0 })
		var reply struct{ Result json.RawMessage }
		if result := <-done; json.Unmarshal([]byte(result), &reply) != nil || reply.Result == nil {
			t.Fatalf("%s: %s", method, result)
		}
		return reply.Result
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatal("missing control", id)
		}
		d.buttons[id].Click()
		frame()
		frame()
	}
	d.show("apla.plugins")
	frame()
	if d.uiEntry("rpc:acp:preferences") != nil {
		t.Fatal("listing plugins requested settings")
	}
	click("plugin.pick:acp")
	await(func() bool { return d.pluginSettingsPage != nil && d.pluginSettingsPage.page.server != nil })
	settings := d.pluginSettingsPage
	if settings.key != "rpc:acp:preferences" || settings.settingsLanguage != "zh-CN" || strings.Join(settings.page.registration.Methods, ",") != "chat.info,chat.save,chat.deleteAgents" {
		t.Fatal("unexpected settings registration", settings.key)
	}
	for _, size = range []image.Point{image.Pt(920, 530), image.Pt(1240, 760)} {
		regions := frame()
		if b := regions[UISettings]; len(regions) != 1 || b.Min.X < 243 || b.Dy() < 200 || !b.In(image.Rectangle{Max: size}) {
			t.Fatal("incorrect settings bounds", regions)
		}
	}
	settingsURL := settings.page.server.URL()
	invoke(settingsURL, "chat.save", map[string]any{"folder": d.active.path, "agent": map[string]any{"name": "Settings test", "command": "test-agent"}})
	if !strings.Contains(string(invoke(settingsURL, "chat.info", map[string]any{})), "Settings test") {
		t.Fatal("profile was not saved")
	}
	click("plugin.usage")
	if len(frame()) != 0 || d.pluginSettingsPage != nil || d.buttons["plugin.launch:chat"] == nil {
		t.Fatal("guide was covered or missing chat shortcut")
	}
	click("plugin.settings")
	if d.pluginSettingsPage != settings || settings.page.server.URL() != settingsURL {
		t.Fatal("lost settings on navigation")
	}
	d.prefs.Language = "en"
	frame()
	await(func() bool { return d.pluginSettingsPage != nil && d.pluginSettingsPage.settingsLanguage == "en" })
	if d.pluginSettingsPage.page.server.URL() == settingsURL {
		t.Fatal("language change reused old module")
	}
	click("plugin.back")
	d.prefs.Language = ""
	click("plugin.pick:files")
	if len(frame()) != 0 || d.uiEntry(editor).form[fileWrapKey] == nil || d.uiEntry(editor).form[fileNumbersKey] == nil {
		t.Fatal("missing editor preferences")
	}
	click("plugin.usage")
	click("plugin.open:files")
	if d.settings || d.tool != editor || right.server.URL() != url {
		t.Fatal("guide did not restore the editor and chat")
	}
	call := func(region string) { invoke(url, "chat.open", map[string]any{"region": region}) }
	call("bottom")
	if d.tool != editor {
		t.Fatal("opening bottom displaced editor")
	}
	call("tab")
	for _, size = range []image.Point{image.Pt(1240, 760), image.Pt(920, 530)} {
		regions := frame()
		a, b, c := regions[UITab], regions[UIRight], regions[UIBottom]
		if a.Empty() || b.Empty() || c.Empty() || b.Min.X-a.Max.X != 20 || b.Max.X != size.X-14 || a.Max.Y != b.Max.Y || b.Max.Y > c.Min.Y-14 || !c.In(image.Rectangle{Max: size}) {
			t.Fatalf("invalid pane bounds at %v: %v", size, regions)
		}
	}
	bottom := d.uiEntry(d.bottomPanel)
	center := d.uiEntry(d.tool)
	if bottom.page.server == center.page.server || right.server == center.page.server {
		t.Fatal("shared page servers")
	}
	// Each region can open a second ACP panel without replacing its first one.
	for _, first := range []*uiEntry{center, bottom, d.uiEntry(d.rightPanel)} {
		server := first.page.server
		call(string(first.region))
		second := d.uiEntry(map[UIRegion]string{UITab: d.tool, UIRight: d.rightPanel, UIBottom: d.bottomPanel}[first.region])
		if second == nil || second == first || second.page.server == nil || second.page.server == server || first.page.server != server {
			t.Fatal("second panel replaced first", first.region)
		}
		d.openUI(first)
		frame()
		d.closeUI(second)
		frame()
		if first.page.server != server || second.page.server != nil {
			t.Fatal("closing a sibling affected the original panel", first.region)
		}
	}
	bottomURL := bottom.page.server.URL()
	d.activateUI(bottom)
	d.openUI(d.uiEntry(editor))
	if bounds := frame(); len(bounds) != 1 || bounds[UIRight].Empty() {
		t.Fatal("hidden views covered editor", bounds)
	}
	d.openUI(bottom)
	frame()
	if bottom.page.server.URL() != bottomURL {
		t.Fatal("collapse restarted chat")
	}
	d.show("apla.settings")
	if bounds := frame(); len(bounds) != 0 {
		t.Fatal("settings covered by web content")
	}
	d.show(editor)
	frame()
	d.closeUI(center)
	if center.page.server != nil || right.server == nil || bottom.page.server == nil {
		t.Fatal("close affected another pane")
	}
	// Preload the empty list. Only a successful host callback can invalidate it.
	items := func() []sidebarItem { return d.sessionItems(d.active) }
	await(func() bool { return len(items()) == 1 && items()[0].ID == "new" })
	d.activateSessionItem(d.active, items()[0])
	await(func() bool { return !d.events.activating() })
	draft, ok := strings.CutPrefix(d.rightPanel, "rpc:acp:chat-")
	if d.tool != editor || !ok || len(draft) != 32 {
		t.Fatal("workspace chat displaced editor", d.tool, d.rightPanel)
	}
	recordURL := d.uiEntry(d.rightPanel).page.server.URL()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]any{"window": "acp-workbench-chat-" + draft, "draft": draft, "instance": strings.Repeat("a", 32), "agent": map[string]any{"name": "Local test", "command": exe, "args": []string{"-test.run=^TestWorkspaceChatPeer$", "--", "workspace-chat-peer"}}, "refresh": true, "text": "验证工作区历史"}
	invoke(recordURL, "chat.save", params)
	var sent struct {
		Thread   string
		Revision int
	}
	if json.Unmarshal(invoke(recordURL, "chat.send", params), &sent) != nil || sent.Thread != draft {
		t.Fatal("missing conversation id")
	}
	delete(params, "draft")
	params["thread"], params["revision"] = sent.Thread, sent.Revision
	await(func() bool { return len(items()) == 2 })
	if saved := items()[1]; saved.ID != sent.Thread || !strings.HasPrefix(saved.Title, "验证工作区历史") {
		t.Fatal(saved)
	}
	for {
		var poll struct {
			Busy  bool
			After int
		}
		if err := json.Unmarshal(invoke(recordURL, "chat.poll", params), &poll); err != nil {
			t.Fatal(err)
		}
		if !poll.Busy {
			break
		}
		params["after"] = poll.After
	}
	// A non-Git workspace still opens the exact conversation diff in a read-only
	// editor-owned tab. The caller cannot replace its contents with arbitrary text.
	preview := map[string]any{"thread": sent.Thread, "revision": sent.Revision, "window": params["window"], "instance": params["instance"], "kind": "conversation", "action": "preview", "value": "review.txt", "text": "forged"}
	openPatch := func() *uiEntry {
		t.Helper()
		var view struct{ Detail struct{ Opened bool } }
		result := invoke(recordURL, "chat.changes", preview)
		if json.Unmarshal(result, &view) != nil || !view.Detail.Opened {
			t.Fatalf("preview failed: %.280s", result)
		}
		e := d.uiEntry(d.tool)
		if e == nil || e.owner != "files" || e.page == nil || strings.Join(e.page.registration.Methods, ",") != "files.take" || len(e.page.inbox) != 1 {
			t.Fatal("unexpected snapshot tab", d.tool)
		}
		var data struct{ Caller, Path, Diff string }
		if json.Unmarshal(<-e.page.inbox, &data) != nil || data.Caller != "acp" || data.Path != "review.txt" || !strings.Contains(data.Diff, "+<new>"+strings.Repeat("x", 20<<10)) || strings.Contains(data.Diff, "forged") {
			t.Fatal("unexpected snapshot payload")
		}
		return e
	}
	patch := openPatch()
	if openPatch() != patch {
		t.Fatal("replaced snapshot tab")
	}
	preview["instance"] = strings.Repeat("b", 32)
	other := openPatch()
	if other == patch {
		t.Fatal("snapshot crossed windows")
	}
	d.closeUI(other)
	d.closeUI(patch)
	d.openUI(d.uiEntry(editor))
	frame()
	invoke(recordURL, "chat.ping", map[string]any{"window": params["window"], "instance": params["instance"]})
	if !d.sessionRunning(d.active) {
		t.Fatal("idle page lost the live ACP worker")
	}
	// Changing desktop text preferences must not replace a mounted conversation
	// or translate its user-supplied title.
	d.show("apla.settings")
	d.prefs.Language, d.prefs.FontFamily, d.prefs.FontSize = "en", "Go Mono", 18
	frame()
	d.show(editor)
	frame()
	await(func() bool { return len(items()) == 2 })
	if d.sidebarItemTitle(items()[0]) != "New chat" || d.sidebarItemTitle(items()[1]) != items()[1].Title {
		t.Fatal("unexpected localized chat labels", d.sidebarItemTitle(items()[0]), items()[1])
	}
	record := d.uiEntry(d.rightPanel)
	d.closeUI(record)
	frame()
	if !record.background || d.pageVisible(record) || !d.sessionRunning(d.active) {
		t.Fatal("closing the conversation did not leave its worker in the background")
	}
	d.activateSessionItem(d.active, items()[1])
	await(func() bool { return !d.events.activating() })
	if d.uiEntry(d.rightPanel) != record || record.background || !d.pageVisible(record) {
		t.Fatal("history did not reopen the original conversation")
	}
	page := d.uiEntry(d.rightPanel).page
	if page.server.URL() != recordURL || !strings.Contains(page.registration.Source, sent.Thread) || d.tool != editor {
		t.Fatal("selected chat not opened alongside files")
	}
	result := invoke(page.server.URL(), "chat.read", params)
	if !strings.Contains(string(result), "收到") || !strings.Contains(string(result), "验证工作区历史") {
		t.Fatal(string(result))
	}
	d.closeUI(record)
	manage(link.Request{Op: "enable", ID: "acp", Enabled: false})
	frame()
	if page.server != nil || right.server != nil || bottom.page.server != nil || d.rightPanel != "" || d.bottomPanel != "" || d.tool != editor {
		t.Fatal("disabled plugin left active views")
	}

	// Reconstruct the sidebar and chat from disk with no relay or live view.
	manage(link.Request{Op: "enable", ID: "acp", Enabled: true})
	var alive bool
	if err := d.client.Call(d.active.bind(t.Context()), "acp", "chat.ping", params, &alive); err != nil || alive {
		t.Fatal("page closure left its ACP worker running", err)
	}
	await(func() bool { return len(items()) == 2 })
	if items()[1].ID != sent.Thread {
		t.Fatal("lost conversation after re-enabling", items())
	}
	d.activateSessionItem(d.active, items()[1])
	await(func() bool { return !d.events.activating() })
	restored := d.uiEntry(d.rightPanel).page.server.URL()
	if again := invoke(restored, "chat.read", params); string(result) != string(again) {
		t.Fatalf("transcript changed after re-enabling: %s", again)
	}
	change := func(id, value string) {
		t.Helper()
		item := items()[1]
		if item.menu == nil {
			t.Fatal("missing actions")
		}
		for i := range item.menu.actions {
			a := &item.menu.actions[i]
			if a.id != id {
				continue
			}
			d.runItemAction(d.active, item, a, value)
			if d.events.action == nil {
				t.Fatal("action did not start", id)
			}
			want := 2
			if id == "delete" {
				want = 1
			}
			await(func() bool { return d.events.action == nil && len(items()) == want })
			return
		}
		t.Fatal("missing action", id)
	}
	change("pin", "")
	if !items()[1].Pinned {
		t.Fatal(items())
	}
	change("rename", "新会话标题")
	if !strings.Contains(items()[1].Title, "新会话标题") || d.uiEntry(d.rightPanel).Title != "新会话标题" || d.uiEntry(d.rightPanel).page.server.URL() != restored {
		t.Fatal("rename replaced the conversation", items())
	}
	change("unpin", "")
	if items()[1].Pinned {
		t.Fatal(items())
	}
	key := d.rightPanel
	change("delete", "")
	if d.uiEntry(key) != nil || d.tool != editor {
		t.Fatal("deleted chat still open or editor displaced")
	}
}

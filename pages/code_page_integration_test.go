package pages

import (
	"bytes"
	"encoding/json"
	"image"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestCodeLineCommands(t *testing.T) {
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	var ops op.Ops
	g := C{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(640, 360))}
	const original = "一\n  二\n三"
	for _, tc := range []struct {
		key  key.Name
		mods key.Modifiers
		want string
	}{
		{"/", key.ModShortcut, "一\n  // 二\n三"},
		{key.NameUpArrow, key.ModAlt, "  二\n一\n三"},
		{key.NameDownArrow, key.ModAlt, "一\n三\n  二"},
		{key.NameDownArrow, key.ModAlt | key.ModShift, "一\n  二\n  二\n三"},
	} {
		ed := newCodeEditor(d, "a.go", original)
		ed.Layout(g, d.Theme.Shaper)
		ed.SetCaret(6, 2)
		doc := &codeDocument{ed: ed, language: "Go", saved: original}
		doc.editLines(key.Event{Name: tc.key, Modifiers: tc.mods})
		if !doc.dirty || ed.Text() != tc.want {
			t.Errorf("%s got %q, want %q", tc.key, ed.Text(), tc.want)
		}
		if tc.key == "/" {
			ed.Layout(g, d.Theme.Shaper)
			doc.editLines(key.Event{Name: "/"})
			if ed.Text() != original {
				t.Errorf("uncomment: %q", ed.Text())
			}
		}
	}
	for _, tc := range []struct{ lang, src, want string }{{"Go", "package test\nfunc main(){}", "package test\n\nfunc main() {}\n"}, {"JSON", `{"a":true}`, "{\n  \"a\": true\n}"}} {
		ed := newCodeEditor(d, "a", tc.src)
		ed.Layout(g, d.Theme.Shaper)
		p := &codePage{active: &codeDocument{ed: ed, saved: tc.src, language: tc.lang}}
		p.format()
		if !p.active.dirty || ed.Text() != tc.want {
			t.Errorf("format %s got %q", tc.lang, ed.Text())
		}
	}
}

func buildPluginArchive(t *testing.T, id string) string {
	t.Helper()
	root := filepath.Join("..", "plugins")
	// Only host-only checkouts may omit the entire plugin source tree.
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		t.Skipf("%s integration requires the plugins source tree", id)
	} else if err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	dir := filepath.Join(root, id)
	manifest, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var plugin struct {
		Entries map[string]string
		Icon    string
	}
	if err := json.Unmarshal(manifest, &plugin); err != nil {
		t.Fatal(err)
	}
	entry := plugin.Entries[runtime.GOOS+"-"+runtime.GOARCH]
	if entry == "" {
		t.Fatalf("%s plugin has no entry for %s-%s", id, runtime.GOOS, runtime.GOARCH)
	}
	build := exec.CommandContext(t.Context(), "go", "-C", dir, "build", "-buildvcs=false", "-o", filepath.Join(pkg, entry), ".")
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", id, err, out)
	}
	if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if plugin.Icon != "" {
		icon, err := os.ReadFile(filepath.Join(dir, plugin.Icon))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, plugin.Icon), icon, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return testplugin.Archive(t, pkg)
}

func TestFilesChangesRegistration(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	if testing.Short() {
		t.Skip("builds the files plugin")
	}
	archive := buildPluginArchive(t, "files")
	home, workspace := t.TempDir(), t.TempDir()
	setTestHome(t, home)
	dir := filepath.Join(home, "AplaResearch", "Plugins", "caller")
	testplugin.Write(t, filepath.Join(dir, "tabs.exe"))
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"id":"caller","name":"Caller","version":"1.0.0","entry":"tabs.exe"}`), 0600); err != nil {
		t.Fatal(err)
	}
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.setClient(desktopCore(t))
	installTestArchive(t, d, archive)
	for _, req := range []link.Request{
		{Op: "enable", ID: "files", Enabled: true},
		{Op: "enable", ID: "caller", Enabled: true},
		{Op: "workspace.open", Path: workspace},
	} {
		d.manage(req)
		completeOperation(t, d)
		if d.warning != "" {
			t.Fatal(d.warning)
		}
	}
	w := d.active
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for !done() {
			select {
			case result := <-d.done:
				d.complete(result)
			case <-tick.C:
				d.ProcessHostCalls()
			case <-deadline:
				t.Fatal("registration stalled", w.output, d.warning)
			}
		}
	}
	key := uiKey(w, "files", "changes")
	invoke := func(args string) string {
		t.Helper()
		w.selected = "caller"
		w.params.SetText(`{"plugin":"files","id":"files","params":` + args + "}")
		d.request("requestTab")
		wait(func() bool { return !d.rpcBusy() })
		return w.output
	}
	for _, bad := range []string{`{"kind":"changes","path":"../x"}`, `{"kind":"changes","command":"status"}`, `{"kind":"delete"}`} {
		if out := invoke(bad); !strings.Contains(out, "相对路径") || d.uiEntry(key) != nil {
			t.Fatal("invalid registration", out)
		}
	}
	out := invoke(`{"kind":"changes","path":"src/demo.go"}`)
	entry := d.uiEntry(key)
	var ack struct{ Result struct{ OK bool } }
	if json.Unmarshal([]byte(out), &ack) != nil || !ack.Result.OK || d.tool != key || entry == nil || entry.page == nil || len(entry.page.inbox) != 1 {
		t.Fatal("registration failed", out, d.tool)
	}
	if data := <-entry.page.inbox; string(data) != `{"path":"src/demo.go"}` {
		t.Fatalf("unexpected page data %s", data)
	}
	// A direct editor request must reuse the same view without replacing the editor.
	editor := d.uiEntry(uiKey(w, "files", "files"))
	d.openUI(editor)
	done := make(chan error, 1)
	ctx := w.bind(t.Context())
	go func() { done <- w.client.Call(ctx, "files", "files.openChanges", map[string]string{"path": ""}, nil) }()
	wait(func() bool { return len(done) > 0 })
	if err := <-done; err != nil || d.tool != key || d.uiEntry(key) != entry || len(entry.page.inbox) != 1 || !editor.pinnedEditor() {
		t.Fatal("editor failed to reuse the page", err, d.tool)
	}

	if err := os.Mkdir(filepath.Join(workspace, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "src", "demo.go"), []byte("package demo\nvar example = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	page := &pluginPage{owner: "caller", session: w, registration: &pageRegistration{ID: "links", Source: "export default {}", Methods: []string{"workspace.openEditor", "workspace.editorBridge"}}}
	page.start(d)
	if page.err != nil {
		t.Fatal(page.err)
	}
	defer page.close()
	endpoint := page.server.URL() + "call"
	bridgeReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(`{"method":"workspace.editorBridge"}`))
	if err != nil {
		t.Fatal(err)
	}
	bridgeReq.Header.Set("Origin", "http://"+bridgeReq.URL.Host)
	bridgeReq.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(bridgeReq)
	if err != nil {
		t.Fatal(err)
	}
	var bridge struct{ Result string }
	err = json.NewDecoder(res.Body).Decode(&bridge)
	res.Body.Close()
	if err != nil || bridge.Result == "" || bridge.Result != page.server.EditorURL() {
		t.Fatal("missing editor bridge", err)
	}
	jump := func(params string) *codePage {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(`{"method":"workspace.openEditor","params":`+params+"}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://"+req.URL.Host)
		req.Header.Set("Content-Type", "application/json")
		go func() {
			res, err := http.DefaultClient.Do(req)
			if err == nil {
				defer res.Body.Close()
				var reply struct {
					Result struct{ OK bool }
					Error  string
				}
				err = json.NewDecoder(res.Body).Decode(&reply)
				if err == nil && !reply.Result.OK {
					t.Errorf("editor request failed: %s", reply.Error)
				}
			}
			done <- err
		}()
		wait(func() bool { return len(done) > 0 })
		if err := <-done; err != nil || d.tool != editor.key || editor.page.editor == nil {
			t.Fatal("editor not focused", err, d.tool)
		}
		p := editor.page.editor
		wait(func() bool { d.pollCodePages(C{}); return !p.busy })
		if p.message != "" {
			t.Fatal(p.message)
		}
		return p
	}
	p := jump(`{"path":"src/demo.go","line":2,"column":5}`)
	doc := p.active
	if doc == nil || doc.name != "src/demo.go" || doc.line != 2 || doc.column != 5 {
		t.Fatal("file or position was lost")
	}
	p.hidden = true
	endpoint = bridge.Result
	jump(`{"path":"src/"}`)
	if p.hidden || p.tree.selected == nil || p.tree.selected.rel() != "src" || !p.tree.selected.expanded || p.active != doc {
		t.Fatal("directory did not reveal in the same editor")
	}
}

func TestFilesPluginEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the files plugin")
	}
	archive := buildPluginArchive(t, "files")

	setTestHome(t, t.TempDir())
	workspace := t.TempDir()
	const name = "demo.go"
	file := filepath.Join(workspace, name)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkDisk := func(want string) {
		t.Helper()
		if got, err := os.ReadFile(file); err != nil || string(got) != want {
			t.Fatalf("disk content %q, want %q, err %v", got, want, err)
		}
	}
	const original = "package demo\n"
	write(original)
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.setClient(desktopCore(t))
	installTestArchive(t, d, archive)
	for _, req := range []link.Request{
		{Op: "enable", ID: "files", Enabled: true},
		{Op: "workspace.open", Path: workspace},
	} {
		d.manage(req)
		completeOperation(t, d)
		if d.warning != "" {
			t.Fatalf("%s: %s", req.Op, d.warning)
		}
	}

	var router input.Router
	var ops op.Ops
	var p *codePage
	size := image.Pt(1440, 860)
	drawAt := func(now time.Time) {
		ops.Reset()
		d.Layout(C{Ops: &ops, Source: router.Source(), Now: now, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)})
		router.Frame(&ops)
	}
	draw := func() { drawAt(time.Now()) }
	await := func(step string, done func() bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for !done() {
			select {
			case <-wake:
				draw()
			case <-deadline:
				if p != nil {
					t.Fatalf("%s stalled: busy=%v, message=%q", step, p.busy, p.message)
				}
				t.Fatalf("%s stalled: tool=%q, sidebar=%q, warning=%q", step, d.tool, d.events.text, d.warning)
			}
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
	draw()
	w := d.active
	if len(d.tabs) != 1 || d.uiBars.tabs.count != 1 || d.tool != d.tabs[0] || !d.uiEntry(d.tool).pinnedEditor() {
		t.Fatalf("expected a single pinned editor, got %v, selected %q", d.tabs, d.tool)
	}
	var tab *uiEntry
	await("register editor and list workspace", func() bool {
		for _, e := range w.ui {
			if e.owner == "files" && e.region == UITab && e.key == d.tool && e.page != nil {
				tab, p = e, e.page.editor
				return !d.events.activating() && p != nil && p.tree.root != nil && !p.busy
			}
		}
		return false
	})
	if tab.page.server != nil || tab.page.registration.Kind != "editor" {
		t.Fatal("expected a native editor tab without a Vue server")
	}
	if rows := p.tree.rows(); len(rows) != 1 || rows[0].rel() != name {
		t.Fatalf("unexpected tree: %v, message=%q", rows, p.message)
	}
	if p.active != nil || len(p.docs) != 0 || p.tree.selected != p.tree.root || len(d.sidebarButtons()) != 0 {
		t.Fatal("workspace should open the tree without a document or extra Files button")
	}
	right := func(label string) { t.Helper(); rightClickTree(t, &router, draw, label) }
	rootLabel := strings.ReplaceAll(p.root, "\\", "/")
	tree := p.prefix + "tree:"
	click(tree + "menu")
	click(tree + "search")
	p.tree.query.SetText("demo")
	draw()
	click(tree + "find")
	await("search without a document", func() bool { return !p.busy })
	if hits := p.tree.hits.Matches; len(hits) != 1 || hits[0].Path != name || p.active != nil {
		t.Fatalf("workspace search: %v, message=%q", hits, p.message)
	}
	click(tree + "back")
	// Check positions against the 1280dp-wide reference, including splitter gaps.
	size = image.Pt(1280, 544)
	draw()
	var fileRow, treeHeader, hide, filesTab image.Rectangle
	for _, node := range router.AppendSemantics(nil) {
		switch node.Desc.Description {
		case name:
			fileRow = node.Desc.Bounds
		case rootLabel:
			treeHeader = node.Desc.Bounds
		case "隐藏中间内容区":
			hide = node.Desc.Bounds
		case tab.label():
			filesTab = node.Desc.Bounds
		case "工作区", "关闭 " + tab.label(), "文件树":
			t.Fatalf("unexpected tab control %q", node.Desc.Description)
		}
	}
	if filesTab.Empty() || filesTab.Max.Y > treeHeader.Min.Y || treeHeader.Min.X < 265 || treeHeader.Min.X > 275 || fileRow.Min.Y < treeHeader.Min.Y+26 || fileRow.Min.Y > treeHeader.Min.Y+40 || fileRow.Max.X < hide.Max.X-10 || fileRow.Max.X > hide.Max.X+10 || hide.Max.X < size.X-25 || hide.Max.X > size.X {
		t.Fatalf("misaligned workbench at %v: files=%v header=%v first row=%v hide=%v", size, filesTab, treeHeader, fileRow, hide)
	}
	dragFileRow(t, d, &router, draw, await, fileRow, name)
	if p.active != nil {
		t.Fatal("file drag also opened the source row")
	}
	click(tree + "node:" + name)
	await("read file", func() bool { return !p.busy })
	doc := p.active
	if doc == nil || doc.ed.Text() != original || doc.dirty || p.preventClose() {
		t.Fatalf("expected clean document after opening %s: %s", name, p.message)
	}

	var splitRow image.Rectangle
	for _, node := range router.AppendSemantics(nil) {
		if node.Desc.Description == name && node.Desc.Bounds.Min.Y == fileRow.Min.Y {
			splitRow = node.Desc.Bounds
		}
	}
	if splitRow.Max.X < treeHeader.Min.X+244 || splitRow.Max.X > treeHeader.Min.X+260 {
		t.Fatalf("tree did not make room for the editor: %v", splitRow)
	}

	// Narrow panes alternate between the tree and the document. Expanding
	// again must leave the same document open beside the tree.
	size = image.Pt(585, 530)
	d.prefs.LeftWidth = 320
	draw()
	click(tree + "menu")
	click(tree + "editor")
	if !p.hidden {
		t.Fatal("could not hide the file tree")
	}
	editMenu := func(page *codePage, id string) {
		t.Helper()
		click(page.prefix + "edit:menu")
		if !page.editMenu.visible {
			t.Fatal("could not open editor menu")
		}
		click(page.prefix + "edit:" + id)
	}
	editMenu(p, "tree")
	if p.hidden {
		t.Fatal("could not show the file tree")
	}
	click(p.prefix + "tree:node:" + name)
	if !p.hidden || p.active != doc {
		t.Fatal("narrow tree did not return to the document")
	}
	size = image.Pt(1440, 860)
	d.prefs.LeftWidth = 0
	editMenu(p, "tree")
	if p.hidden || p.active != doc {
		t.Fatal("lost document on resize")
	}

	// Deliver native text input through the router, leaving the document and
	// dirty flag entirely under the editor's control.
	appendText := func(s string) {
		t.Helper()
		ed := doc.ed
		want := ed.Text() + s
		pos := ed.Len()
		ed.SetCaret(pos, pos)
		router.Source().Execute(key.FocusCmd{Tag: ed})
		draw()
		router.Queue(key.EditEvent{Range: key.Range{Start: pos, End: pos}, Text: s})
		draw()
		draw()
		if !doc.dirty || ed.Text() != want {
			t.Fatalf("edit: text=%q, dirty=%v, want %q", ed.Text(), doc.dirty, want)
		}
	}
	save := func() {
		t.Helper()
		router.Queue(key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press},
			key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Release})
		draw()
		draw()
		await("save file", func() bool { return doc.saving == nil })
	}
	const edit = "// 已保存\n"
	appendText(edit)
	checkDisk(original)
	editMenu(p, "save")
	await("save from menu", func() bool { return doc.saving == nil })
	checkDisk(original + edit)
	if doc.dirty || p.preventClose() {
		t.Fatalf("still dirty after saving: %s", p.message)
	}

	// Use the scheduled frame, without sleeping for the debounce interval.
	appendText("// transient")
	first := doc.saveAt
	appendText(" draft\n")
	if !doc.saveAt.After(first) {
		t.Fatal("typing did not reset autosave")
	}
	drawAt(first)
	if doc.saving != nil {
		t.Fatal("saved before typing paused")
	}
	checkDisk(original + edit)
	drawAt(doc.saveAt)
	if doc.saving == nil || !doc.dirty || !p.preventClose() || p.canChange(name) {
		t.Fatal("outstanding save did not protect the document")
	}
	// Undo to the old clean state before the callback. The first write will
	// make that state dirty again, requiring a second, revision-bound write.
	doc.ed.SetText(original + edit)
	doc.changed()
	if !doc.dirty {
		t.Fatal("undo while writing appeared clean")
	}
	await("first autosave", func() bool { return doc.saving == nil })
	checkDisk(original + edit + "// transient draft\n")
	if !doc.dirty || doc.saveAt.IsZero() {
		t.Fatal("lost a change during save")
	}
	drawAt(doc.saveAt)
	await("autosave undo", func() bool { return doc.saving == nil })
	checkDisk(original + edit)
	if doc.dirty || doc.saveError != "" {
		t.Fatal("undo failed to save", doc.saveError)
	}

	const draft = "// 本地草稿\n"
	const external = "package external\n"
	appendText(draft)
	write(external)
	// A draft belongs to the originating workspace even when another one has focus.
	other := t.TempDir()
	d.manage(link.Request{Op: "workspace.open", Path: other})
	completeOperation(t, d)
	if d.active == w || w.ctx.Err() != nil {
		t.Fatal("second workspace did not open")
	}
	// A frame while the session changes must not consume the initial listing.
	if !d.beginChange(d.active, false) {
		t.Fatal("unexpected active work in new session")
	}
	draw()
	d.endChange()
	second := d.uiEntry(d.tool)
	if !second.pinnedEditor() || second.page.editor == nil || second.page.editor == p {
		t.Fatal("second workspace did not open an independent file tree")
	}
	q := second.page.editor
	if q.tree.root != nil || q.busy || q.message != "" {
		t.Fatal("attempted to list while changing workspaces")
	}
	draw()
	await("list second workspace", func() bool { return !q.busy })
	if q.root != d.active.path || q.tree.root == nil || q.tree.root.children == nil || len(q.tree.rows()) != 0 || q.active != nil || q.tree.query.Len() != 0 {
		t.Fatalf("second workspace tree: %q, %v, %q", q.root, q.tree.root, q.message)
	}
	right(strings.ReplaceAll(q.root, "\\", "/"))
	click(q.prefix + "tree:file")
	q.tree.name.SetText(name)
	click(q.prefix + "tree:confirm:file")
	await("create in empty workspace", func() bool { return !q.busy })
	if data, err := os.ReadFile(filepath.Join(other, name)); err != nil || len(data) != 0 || q.activePath() != name || q.active.ed.Text() != "" {
		t.Fatalf("create in second workspace: %v, %q", err, q.message)
	}
	editMenu(q, "tree")
	click(q.prefix + "tab-close:" + name)
	if q.hidden || q.active != nil || len(q.tree.rows()) != 1 {
		t.Fatal("closing the only document did not restore the workspace tree")
	}
	d.queueNativeDrag("drop", size.X/2, size.Y/2, []string{filepath.Join(other, name)})
	draw()
	await("open dropped file in editor", func() bool { return q.active != nil && !q.busy })
	if q.activePath() != name || q.active.ed.Text() != "" || len(q.docs) != 1 {
		t.Fatal("drop opened the wrong document")
	}
	click(q.prefix + "tab-close:" + name)
	drawAt(doc.saveAt)
	await("background conflict", func() bool { return doc.saving == nil })
	checkDisk(external)
	if !doc.dirty || !doc.saveAt.IsZero() || !strings.Contains(doc.saveError, "已被修改") {
		t.Fatal("autosave conflict must preserve the draft and stop retrying", doc.saveError)
	}
	d.closeSession(w)
	if d.busy {
		t.Fatal("closing workspace discarded a draft")
	}
	d.manage(link.Request{Op: "enable", ID: "files", Enabled: false})
	if d.busy {
		t.Fatal("disabling plugin discarded a draft in another workspace")
	}
	d.focusSession(w)
	if d.busy {
		completeOperation(t, d)
	}
	draw()
	if d.tool != tab.key || tab.page.editor != p || p.active != doc || doc.ed.Text() != original+edit+draft {
		t.Fatal("draft lost on switch")
	}
	if p.canChange(name) {
		t.Fatal("dirty file can be deleted")
	}
	click(p.prefix + "keep")
	save()
	checkDisk(external)
	if !strings.Contains(doc.saveError, "已被修改") || !doc.dirty || doc.ed.Text() != original+edit+draft {
		t.Fatalf("conflict: message=%q, dirty=%v, text=%q", doc.saveError, doc.dirty, doc.ed.Text())
	}
	click(p.prefix + "tab-close:" + name)
	if tab.closed || d.tool != tab.key || p.active != doc || !doc.dirty || p.discard != doc {
		t.Fatal("closing a dirty document did not prompt before discarding it")
	}
	checkDisk(external)
	editMenu(p, "tree")
	click(p.prefix + "discard")
	if p.active != nil || len(p.docs) != 0 || p.hidden {
		t.Fatal("explicit discard left a stale copy open")
	}
	p.openFile(name, 1, 4)
	await("reopen at match", func() bool { return !p.busy })
	draw()
	if p.active == nil || p.active.ed.Text() != external {
		t.Fatal("did not reread changed file")
	}
	if start, end := p.active.ed.Selection(); start != 3 || end != 3 {
		t.Fatalf("jumped to %d:%d", start, end)
	}
	right(rootLabel)
	click(tree + "search")
	p.tree.query.SetText("external")
	draw()
	click(tree + "find")
	await("search", func() bool { return !p.busy })
	click(tree + "match:0")
	if start, end := p.active.ed.Selection(); start != 8 || end != 8 {
		t.Fatalf("search selected %d:%d", start, end)
	}
	click(tree + "back")
	right(rootLabel)
	click(tree + "file")
	p.tree.name.SetText("new.go")
	click(tree + "confirm:file")
	await("create", func() bool { return !p.busy })
	if len(p.docs) != 2 || p.activePath() != "new.go" {
		t.Fatalf("create: %q %s", p.activePath(), p.message)
	}
	// Each tab owns its deadline and revision even when another tab has focus.
	firstDoc, secondDoc := p.docs[0], p.docs[1]
	secondDoc.ed.Insert("hello")
	secondDoc.changed()
	p.selectDoc(firstDoc, 0, 0)
	firstDoc.ed.SetText("in flight")
	firstDoc.changed()
	drawAt(firstDoc.saveAt)
	if firstDoc.saving == nil || secondDoc.saving == nil || p.busy {
		t.Fatal("independent document saves did not start")
	}
	await("save both tabs", func() bool { return firstDoc.saving == nil && secondDoc.saving == nil })
	checkDisk("in flight")
	if data, err := os.ReadFile(filepath.Join(workspace, "new.go")); err != nil || string(data) != "hello" || firstDoc.dirty || secondDoc.dirty || p.active != firstDoc {
		t.Fatalf("crossed document writes: %q %v", data, err)
	}
	firstDoc.ed.SetText(external)
	firstDoc.changed()
	click(p.prefix + "tab-close:" + name)
	await("save and close", func() bool { return firstDoc.saving == nil })
	checkDisk(external)
	if len(p.docs) != 1 || p.active != secondDoc || p.discard != nil {
		t.Fatal("failed to save and close pending edit")
	}
	p.openFile(name, 0, 0)
	await("reopen after autosave", func() bool { return !p.busy })
	p.selectDoc(secondDoc, 0, 0)
	draw()
	right("new.go")
	click(tree + "rename")
	p.tree.name.SetText("settings.json")
	click(tree + "confirm:rename")
	await("rename", func() bool { return !p.busy })
	if p.activePath() != "settings.json" || p.active.language != "JSON" {
		t.Fatalf("rename: %q %s", p.activePath(), p.message)
	}
	right(rootLabel)
	click(tree + "folder")
	p.tree.name.SetText("src")
	click(tree + "confirm:folder")
	await("create folder", func() bool { return !p.busy })
	right(name)
	click(tree + "copy")
	right("src")
	click(tree + "paste")
	await("copy to folder", func() bool { return !p.busy })
	if data, err := os.ReadFile(filepath.Join(workspace, "src", name)); err != nil || string(data) != external || p.tree.selected.rel() != "src/"+name {
		t.Fatalf("copy %q %v: %s", data, err, p.message)
	}
	right("src")
	click(tree + "paste")
	await("reject duplicate", func() bool { return !p.busy })
	if !strings.Contains(p.message, "已存在") {
		t.Fatalf("paste overwrote destination: %s", p.message)
	}
	right("src/" + name)
	click(tree + "copy")
	right("src")
	click(tree + "paste")
	await("duplicate in place", func() bool { return !p.busy })
	if data, err := os.ReadFile(filepath.Join(workspace, "src", "demo copy.go")); err != nil || string(data) != external {
		t.Fatalf("duplicate: %s %v", p.message, err)
	}
	right("settings.json")
	click(tree + "cut")
	right("src")
	click(tree + "paste")
	await("move open file", func() bool { return !p.busy })
	if p.activePath() != "src/settings.json" || p.tree.clipboard != nil {
		t.Fatalf("active document did not follow move: %s %s", p.activePath(), p.message)
	}
	if _, err := os.Stat(filepath.Join(workspace, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("move retained source", err)
	}
	for _, rel := range []string{"src/settings.json", "src/" + name, "src/demo copy.go", "src"} {
		right(rel)
		click(tree + "delete")
		if _, err := os.Stat(filepath.Join(workspace, rel)); err != nil {
			t.Fatal(err)
		}
		click(tree + "confirm:delete")
		await("delete "+rel, func() bool { return !p.busy })
		if _, err := os.Stat(filepath.Join(workspace, rel)); !os.IsNotExist(err) {
			t.Fatalf("failed to delete %q: %s", rel, p.message)
		}
	}
	if len(p.docs) != 1 || p.activePath() != name {
		t.Fatalf("delete: %q %s", p.activePath(), p.message)
	}
	checkDisk(external)
	if len(d.tabs) != 1 || d.uiBars.tabs.count != 1 {
		t.Fatal("duplicate file tab")
	}
	click("layout:center")
	if !d.prefs.HideCenter || len(d.tabs) != 1 || tab.closed {
		t.Fatal("hiding center removed the pinned editor")
	}
	click("layout:center")
	if d.prefs.HideCenter || d.tool != tab.key {
		t.Fatal("could not restore the editor")
	}
	d.resetUI()
	draw()
	if tab.page.editor != p || p.activePath() != name || len(d.tabs) != 1 {
		t.Fatal("resetting the layout lost the editor")
	}
	for _, enabled := range []bool{false, true} {
		d.manage(link.Request{Op: "enable", ID: "files", Enabled: enabled})
		completeOperation(t, d)
		draw()
		if enabled {
			await("restore Files after enabling", func() bool {
				e := d.uiEntry(d.tool)
				return e.pinnedEditor() && e.page.editor != nil && e.page.editor.tree.root != nil && !e.page.editor.busy
			})
			restored := d.uiEntry(d.tool).page.editor
			if rows := restored.tree.rows(); len(rows) != 1 || rows[0].rel() != name || restored.active != nil {
				t.Fatalf("re-enabled tree: %v, %q", rows, restored.message)
			}
		}
		if enabled && len(d.tabs) != 1 || !enabled && len(d.tabs) != 0 {
			t.Fatalf("wrong tabs with Files enabled=%v: %v", enabled, d.tabs)
		}
	}
	p = d.uiEntry(d.tool).page.editor
	if err := os.WriteFile(filepath.Join(workspace, "index.md"), []byte("[source](./demo.go)"), 0600); err != nil {
		t.Fatal(err)
	}
	p.openFile("index.md", 0, 0)
	await("open Markdown", func() bool { return !p.busy })
	draw()
	click("layout:" + p.prefix + "markdown")
	await("parse Markdown", func() bool { return p.markdown != nil && p.markdown.content != nil })
	p.markdown.clicked = p.markdown.content.blocks[0].runs[0].link
	draw()
	await("read file linked from preview", func() bool { return !p.busy })
	if p.activePath() != name || p.page.server != nil || p.active.ed.Text() != external || len(p.docs) != 2 {
		t.Fatalf("Markdown jump: %q %s", p.activePath(), p.message)
	}
	doc = p.active
	appendText("// before exit\n")
	p.save()
	// The last edit has not reached its deadline when the app shuts down.
	doc.ed.Insert("// last edit\n")
	doc.changed()
	d.flushCodePages()
	checkDisk(external + "// before exit\n// last edit\n")
	if doc.saving != nil || doc.dirty {
		t.Fatal("shutdown did not drain pending writes")
	}
	if !p.tree.upload {
		t.Fatal("missing upload capability")
	}
	data := bytes.Repeat([]byte{0, 254, 255}, 300000)
	src := filepath.Join(t.TempDir(), "upload.bin")
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openUploadSource(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := sendUpload(w.bind(w.ctx), w, p.page.owner, "", f); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(workspace, "upload.bin")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("binary upload got %d bytes: %v", len(got), err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := sendUpload(w.bind(w.ctx), w, p.page.owner, "", f); err == nil {
		t.Fatal("overwrote an existing file")
	}
}

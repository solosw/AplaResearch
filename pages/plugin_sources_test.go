package pages

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

type pluginSourceUI struct {
	t      *testing.T
	d      *Desktop
	m      pluginManager
	router input.Router
	ops    op.Ops
	wake   chan struct{}
}

func newPluginSourceUI(t *testing.T) *pluginSourceUI {
	setTestHome(t, t.TempDir())
	ui := &pluginSourceUI{t: t, wake: make(chan struct{}, 1)}
	d := newDesktop(t.Context(), func() {
		select {
		case ui.wake <- struct{}{}:
		default:
		}
	})
	t.Cleanup(d.Close)
	d.setClient(desktopCore(t))
	d.Refresh()
	completeOperation(t, d)
	d.show("apla.plugins")
	ui.d = d
	ui.m.search.SingleLine, ui.m.path.SingleLine = true, true
	for i, p := range d.pages {
		if p.ID == "apla.plugins" {
			d.pages[i].Draw = ui.m.draw
		}
	}
	return ui
}

func (u *pluginSourceUI) frame() {
	u.t.Helper()
	u.ops.Reset()
	// Give the test window one semantic root so Gio includes nested list controls.
	size := image.Pt(920, 530)
	window := clip.Rect{Max: size}.Push(&u.ops)
	semantic.DescriptionOp("window").Add(&u.ops)
	g := C{Ops: &u.ops, Source: u.router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
	if got := u.d.page("apla.settings").Draw(g, u.d).Size; got != size {
		u.t.Fatalf("unexpected page size %v", got)
	}
	window.Pop()
	u.d.finishDrag(g, 0)
	u.router.Frame(&u.ops)
}

func (u *pluginSourceUI) click(id string) {
	u.t.Helper()
	b := u.d.buttons[id]
	if b == nil {
		u.t.Fatalf("control missing: %s", id)
	}
	b.Click()
	u.frame()
	u.d.buttons = make(map[string]*widget.Clickable)
	u.frame()
}

func (u *pluginSourceUI) wait() {
	u.t.Helper()
	deadline := time.After(3 * time.Second)
	for u.m.catalog.done != nil || u.m.pending != nil {
		select {
		case <-u.wake:
			u.frame()
		case <-deadline:
			u.t.Fatal("no result from background task")
		}
	}
	u.frame()
}

func (u *pluginSourceUI) drop(paths ...string) {
	u.t.Helper()
	u.d.queueNativeDrag("drop", 460, 265, paths)
	u.frame()
	u.wait()
	if u.d.busy || u.d.pluginModal == nil || u.m.source != "drop" || u.m.form.Path != "" {
		u.t.Fatalf("drop did not wait for confirmation: source=%q form=%+v problem=%s", u.m.source, u.m.form, u.m.problem)
	}
}

func (u *pluginSourceUI) expect(words ...string) {
	u.t.Helper()
	var labels strings.Builder
	for _, n := range u.router.AppendSemantics(nil) {
		labels.WriteString(n.Desc.Label + " " + n.Desc.Description + "\n")
	}
	for _, word := range words {
		if !strings.Contains(labels.String(), word) {
			u.t.Fatalf("missing %q in %s", word, labels.String())
		}
	}
}

func TestPluginReleaseDialogBounds(t *testing.T) {
	u := newPluginSourceUI(t)
	for i := 0; i < 80; i++ {
		u.m.catalog.plugins = append(u.m.catalog.plugins, releases.Plugin{ID: fmt.Sprintf("plugin%d", i), Name: strings.Repeat("Name", 100), Version: "2.0.0", Description: strings.Repeat("描述", 300)})
	}
	u.frame()
	u.click("plugin.install")
	u.click("plugin.source:official")
	u.click("plugin.release:plugin0")
	u.m.problem = strings.Repeat("加载出错", 120)
	u.frame()
	if count := u.m.releaseList.Position.Count; count < 1 || count >= 80 {
		t.Fatalf("expected bounded scrolling, got %d items", count)
	}
	var item, confirm image.Rectangle
	for _, node := range u.router.AppendSemantics(nil) {
		switch node.Desc.Description {
		case "plugin1 2.0.0 可安装":
			item = node.Desc.Bounds
		case "安装":
			confirm = node.Desc.Bounds
		}
	}
	bounds := image.Rect(0, 0, 920, 530)
	if item.Empty() || confirm.Empty() || !item.In(bounds) || !confirm.In(bounds) || item.Max.Y > confirm.Min.Y {
		t.Fatalf("release row %v or footer %v clipped", item, confirm)
	}
	center := item.Min.Add(item.Max).Div(2)
	p := f32.Pt(float32(center.X), float32(center.Y))
	u.router.Queue(pointer.Event{Kind: pointer.Press, Position: p, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Position: p})
	u.frame()
	u.frame()
	if u.m.selectedRelease == nil || u.m.selectedRelease.ID != "plugin1" {
		t.Fatal("visible release could not be selected by pointer")
	}
	u.m.releaseList.ScrollTo(70)
	u.frame()
	u.expect("已选 plugin1 · 2.0.0")
}

func TestPluginOfficialSources(t *testing.T) {
	u := newPluginSourceUI(t)
	d, m := u.d, &u.m
	d.plugins = []link.Plugin{{ID: "one", Name: "One", Version: "1.0.0", Protocol: "jsonrpc", Enabled: true, Usage: "打开示例面板。"}, {ID: "two", Name: "Two", Version: "1.0.0"}}
	d.selected = "one"
	results := make(chan releaseResult, 1)
	m.catalog.list = func(ctx context.Context) ([]releases.Plugin, error) {
		select {
		case r := <-results:
			return r.plugins, r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	u.frame()
	for _, id := range []string{"one", "two"} {
		if d.buttons["plugin.update:"+id] != nil || d.buttons["plugin.remove:"+id] != nil {
			t.Fatalf("plugin list exposed management actions for %s", id)
		}
	}
	u.click("plugin.pick:one")
	u.expect("空闲时可直接更新，卸载前需停用。", "更新", "卸载")
	u.click("plugin.usage")
	u.expect("打开示例面板。")
	u.click("plugin.settings")
	u.click("plugin.update:one")
	u.expect("更新插件 · one", "远程 ZIP")
	u.click("plugin.cancel")
	u.click("plugin.remove:one")
	if d.pluginModal != nil || d.busy || m.catalog.done != nil {
		t.Fatal("enabled plugin allowed uninstall or implicit check")
	}
	u.click("plugin.back")
	u.click("plugin.pick:two")
	u.click("plugin.remove:two")
	u.expect("卸载插件 · two", "保留数据和日志")
	if d.busy {
		t.Fatal("uninstall did not wait for confirmation")
	}
	u.click("plugin.cancel")
	u.click("plugin.back")
	u.click("plugin.install")
	if m.catalog.done != nil {
		t.Fatal("opening install contacted GitHub")
	}
	u.click("plugin.source:official")
	u.expect("GitHub Releases", "正在加载", "取消加载", "取消", "安装")
	if d.busy {
		t.Fatal("loading releases blocked other operations")
	}
	results <- releaseResult{err: errors.New("offline")}
	u.wait()
	u.expect("加载失败", "重试", "offline")
	u.click("plugin.releases.refresh")
	results <- releaseResult{}
	u.wait()
	u.expect("列表为空", "重试")
	u.click("plugin.releases.refresh")
	plugins := []releases.Plugin{{ID: "new", Name: "New", Version: "1.0.0", Description: "新插件", Asset: "new.zip"}, {ID: "one", Name: "One", Version: "2.0.0"}, {ID: "two", Name: "Two", Version: "0.9.0"}}
	results <- releaseResult{plugins: plugins}
	u.wait()
	u.expect("新插件", "可安装", "可更新 · 已装", "无更新")
	u.click("plugin.release:one")
	u.click("plugin.release:two")
	if m.selectedRelease != &plugins[1] || d.busy {
		t.Fatal("enabled plugin update was blocked or older release was selectable")
	}
	u.click("plugin.release:new")
	u.expect("已选择")
	if m.selectedRelease != &plugins[0] {
		t.Fatal("wrong official asset selected")
	}
	u.click("plugin.cancel")
	u.expect("有 1 个插件可更新")
	u.click("plugin.pick:two")
	u.click("plugin.update:two")
	u.expect("已装版本 1.0.0")
	u.click("plugin.source:official")
	if d.buttons["plugin.release:one"] != nil || d.buttons["plugin.release:new"] != nil || m.selectedRelease != nil {
		t.Fatal("update offered a different ID or an older release")
	}
	u.click("plugin.cancel")
	u.click("plugin.back")
	u.click("plugin.check")
	u.expect("取消检查")
	results <- releaseResult{plugins: []releases.Plugin{{ID: "two", Version: "1.0.0"}}}
	u.wait()
	u.expect("暂无更新")
	u.click("plugin.check")
	results <- releaseResult{plugins: []releases.Plugin{{ID: "two", Version: "1.2.0", Name: "Two"}}}
	u.wait()
	u.expect("1.0.0 → 1.2.0")
	u.click("plugin.pick:two")
	u.click("plugin.update:two")
	u.expect("更新插件 · two", "已选择", "可更新")
	if m.source != "official" || m.form.ID != "two" || m.selectedRelease == nil || m.selectedRelease.ID != "two" || m.form.Path != "" {
		t.Fatal("update did not target the card's ID")
	}
}

func TestPluginReleaseCancellation(t *testing.T) {
	u := newPluginSourceUI(t)
	d, m := u.d, &u.m
	canceled := make(chan struct{})
	m.catalog.list = func(ctx context.Context) ([]releases.Plugin, error) {
		<-ctx.Done()
		close(canceled)
		return []releases.Plugin{{ID: "late", Version: "1"}}, nil
	}
	u.frame()
	u.click("plugin.check")
	stale := m.catalog.done
	u.click("plugin.check")
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("check was not canceled")
	}
	m.catalog.list = func(context.Context) ([]releases.Plugin, error) {
		return []releases.Plugin{{ID: "current", Version: "2"}}, nil
	}
	u.click("plugin.check")
	u.wait()
	if stale == nil || m.catalog.find("current") == nil || m.catalog.find("late") != nil {
		t.Fatal("stale response replaced fresh catalog")
	}
	first := d.active
	result := make(chan struct{})
	m.catalog.list = func(ctx context.Context) ([]releases.Plugin, error) {
		select {
		case <-result:
			return []releases.Plugin{{ID: "old-workspace", Version: "3"}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	u.click("plugin.check")
	oldRequest := m.catalog.done
	d.apply(&link.Snapshot{Workspace: "/next", OpenWorkspaces: []string{first.path, "/next"}})
	close(result)
	select {
	case <-oldRequest:
	case <-time.After(3 * time.Second):
		t.Fatal("original workspace request did not complete")
	}
	u.frame()
	if d.active == first || d.pluginModal != nil {
		t.Fatal("failed to switch workspaces")
	}
	for _, n := range u.router.AppendSemantics(nil) {
		if strings.Contains(n.Desc.Label, "已检查官方插件") {
			t.Fatal("previous workspace catalog leaked")
		}
	}
}

type pluginDownloadFixtures map[string][]byte

func (files pluginDownloadFixtures) RoundTrip(req *http.Request) (*http.Response, error) {
	data, ok := files[req.URL.String()]
	if !ok {
		return nil, errors.New("unexpected download")
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
}

func TestPluginDownloadLifecycle(t *testing.T) {
	u := newPluginSourceUI(t)
	archive := func(version int) []byte {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create("plugin.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(f, `{"id":"demo","name":"Demo","protocol":"theme","version":"%d","colors":{"accent":"#ABCDEF"}}`, version); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	const base = "https://github.com/solosw/AplaResearch/releases/latest/download/"
	const source = "https://plugins.invalid/demo.zip"
	const newer = "https://plugins.invalid/newer.zip"
	update := archive(2)
	original := http.DefaultTransport
	http.DefaultTransport = pluginDownloadFixtures{
		source:                archive(1),
		newer:                 archive(3),
		base + "plugins.json": fmt.Appendf(nil, `{"plugins":[{"id":"demo","name":"Demo","asset":"demo.zip","version":"2","sha256":"%x"}]}`, sha256.Sum256(update)),
		base + "demo.zip":     update,
	}
	t.Cleanup(func() { http.DefaultTransport = original })
	confirm := func(action, version string) {
		t.Helper()
		u.click("plugin.confirm:" + action)
		completeOperation(t, u.d)
		u.frame()
		p := installedPlugin(u.d.plugins, "demo")
		if u.d.pluginModal != nil || p.Version != version || p.Enabled != (action == "update:demo") || (p.ID == "") != (version == "") {
			t.Fatalf("%s: %+v %s", action, p, u.m.problem)
		}
	}
	u.frame()
	u.click("plugin.install")
	u.click("plugin.source:remote")
	u.m.path.SetText(source)
	busy := &uiEntry{owner: "demo", page: &pluginPage{editor: &codePage{busy: true}}}
	w := u.d.active
	previous := w.ui
	w.ui = append(w.ui, busy)
	u.click("plugin.confirm:install:")
	completeOperation(t, u.d)
	u.frame()
	if !strings.Contains(u.m.problem, "保存修改") || installedPlugin(u.d.plugins, "demo").ID != "" {
		t.Fatal("anonymous ZIP bypassed the editor check", u.m.problem)
	}
	busy.owner = "unrelated"
	confirm("install:", "1")
	w.ui = previous
	u.click("plugin.enable:demo")
	completeOperation(t, u.d)
	u.frame()
	u.click("plugin.check")
	u.wait()
	u.expect("1 → 2")
	u.click("plugin.pick:demo")
	u.click("plugin.update:demo")
	u.expect("已选择")
	confirm("update:demo", "2")
	u.click("plugin.update:demo")
	u.click("plugin.source:remote")
	u.m.path.SetText(newer)
	confirm("update:demo", "3")
	u.click("plugin.enable:demo")
	completeOperation(t, u.d)
	u.frame()
	u.click("plugin.remove:demo")
	confirm("uninstall:demo", "")
	u.click("plugin.install")
	u.click("plugin.source:official")
	u.wait()
	u.click("plugin.release:demo")
	confirm("install:", "2")
}

func TestPluginZIPSourceControls(t *testing.T) {
	u := newPluginSourceUI(t)
	d, m := u.d, &u.m
	d.endpoint = "SSH test"
	u.frame()
	u.click("plugin.install")
	u.expect("HTTPS", "远程 ZIP", "官方插件")
	if m.source != "remote" || d.buttons["plugin.source:remote"] == nil || d.buttons["plugin.source:official"] == nil {
		t.Fatal("expected ZIP URL by default and the official catalog as the other source")
	}
	for id := range d.buttons {
		if strings.HasPrefix(id, "plugin.source:") && id != "plugin.source:remote" && id != "plugin.source:official" {
			t.Fatalf("unexpected installation source %q", id)
		}
	}
	for _, raw := range []string{filepath.Join(t.TempDir(), "local.zip"), "/tmp/local.zip", "http://example.invalid/plugin.zip", "https://user:secret@example.invalid/plugin.zip"} {
		m.path.SetText(raw)
		u.click("plugin.confirm:install:")
		if d.busy || m.problem == "" || strings.Contains(m.problem, "secret") || m.path.Text() != "" || m.form.Path != "" {
			t.Fatal("insecure URL submitted or retained")
		}
	}
	src := filepath.Join(t.TempDir(), "本机 插件.zip")
	write := func(id string, v int, accent string) {
		t.Helper()
		f, err := os.Create(src)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		manifest, err := w.Create("plugin.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(manifest, `{"id":%q,"name":"Theme","protocol":"theme","version":"%d","colors":{"accent":%q}}`, id, v, accent); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("sample", 1, "#ABCDEF")
	u.drop(src)
	u.expect("Theme", "sample", "1", "当前内核")
	if m.problem != "" || m.form.Op != "install" || m.form.ID != "" || len(d.plugins) != 0 {
		t.Fatalf("unexpected install preview: %+v %s", m.form, m.problem)
	}
	// Keep the ID and version unchanged so only the ZIP digest can detect replacement.
	write("sample", 1, "#FEDCBA")
	u.click("plugin.confirm:install:")
	if d.busy {
		completeOperation(t, d)
		u.frame()
	}
	if m.problem == "" || d.pluginModal == nil || len(d.plugins) != 0 {
		t.Fatal("changed ZIP installed without a fresh preview")
	}
	u.drop(src)
	u.click("plugin.confirm:install:")
	completeOperation(t, d)
	u.frame()
	if d.current().Version != "1" || d.pluginModal != nil {
		t.Fatalf("local ZIP install failed: %s", m.problem)
	}
	u.click("plugin.pick:sample")
	u.click("plugin.update:sample")
	for _, test := range []struct {
		id      string
		version int
	}{{"other", 2}, {"sample", 1}, {"sample", 0}} {
		write(test.id, test.version, "#ABCDEF")
		u.drop(src)
		u.click("plugin.confirm:update:sample")
		if d.busy || m.problem == "" || d.current().Version != "1" || m.form.ID != "sample" || m.form.Op != "update" {
			t.Fatalf("bad update accepted or changed target: %+v %s", m.form, m.problem)
		}
	}
	u.click("plugin.cancel")
	u.click("plugin.back")
	write("sample", 2, "#ABCDEF")
	u.drop(src)
	if m.problem != "" || m.form.Op != "update" || m.form.ID != "sample" {
		t.Fatalf("list drop did not recognize upgrade: %+v %s", m.form, m.problem)
	}
	u.click("plugin.confirm:update:sample")
	completeOperation(t, d)
	u.frame()
	if d.current().Version != "2" || d.pluginModal != nil {
		t.Fatalf("local ZIP update failed: %s", m.problem)
	}
}

package pages

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/nativevue"
	"aplaresearch/internal/store"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// Load the shipped modules, including assets prepended by the plugin entry points.
// Only the RPC endpoints are simulated. These tests need no SSH, browser or PTY.
func TestNativeVuePlugins(t *testing.T) {
	if _, err := os.Stat("../plugins"); os.IsNotExist(err) {
		t.Skip("plugin sources not present")
	} else if err != nil {
		t.Fatal(err)
	}
	t.Run("ports", func(t *testing.T) {
		const state = `{"items":[{"id":"mapping","status":"running","target":"dev@example.test","sshPort":22,"remotePort":8080,"localPort":9090}]}`
		start := make(chan json.RawMessage, 1)
		p := mountNativePlugin(t, "ports", map[string]string{
			"open": `{"session":"panel","host":"local"}`, "take": "null", "saved": `{"items":[]}`,
			"sshInfo": `{"remote":false,"connections":[{"connected":true,"id":"ssh","user":"dev","host":"example.test","port":22}]}`,
			"list":    state,
		}, "start", func(_ context.Context, b json.RawMessage) string { start <- b; return state })
		p.click(p.node("button", "aria-label", "转发端口"))
		p.click(p.node("button", "title", "在远程访问本机服务"))
		p.node("input", "aria-label", "本机服务端口")
		p.click(p.node("button", "title", "在本机访问远程服务"))
		p.node("input", "aria-label", "远程服务端口")
		p.input(p.node("input", "name", "remotePort"), "8080")
		p.input(p.node("input", "name", "localPort"), "9090")
		p.click(p.node("button", "class", "primary"))
		var req struct {
			Session, ConnectionID, Target string
			RemotePort, LocalPort         int
			SSH                           struct {
				Local, Remote struct {
					Operation, Host string
					Port            int
				}
			}
		}
		p.receive(start, &req)
		if req.Session != "panel" || req.ConnectionID != "ssh" || req.Target != "dev@example.test" || req.RemotePort != 8080 || req.LocalPort != 9090 {
			t.Fatalf("ports.start = %+v", req)
		}
		local, remote := req.SSH.Local, req.SSH.Remote
		if local.Operation != "listen" || local.Port != 9090 || local.Host != "127.0.0.1" ||
			remote.Operation != "dial" || remote.Port != 8080 || remote.Host != "127.0.0.1" {
			t.Fatalf("ports.start = %+v", req)
		}
		p.text("http://localhost:9090")
	})
	t.Run("files", func(t *testing.T) {
		p := mountNativePlugin(t, "files", map[string]string{"take": "null"}, "changes", func(_ context.Context, b json.RawMessage) string {
			var q struct{ Path string }
			if err := json.Unmarshal(b, &q); err != nil {
				return "null"
			}
			switch q.Path {
			case "":
				return `{"files":[{"path":"a.go","tone":"modified","status":" M"},{"path":"src/b.go","tone":"added","status":"A "}]}`
			case "a.go":
				return `{"diff":"@@ -1 +1 @@\n-old\n+first\n"}`
			case "src/b.go":
				return `{"diff":"@@ -0,0 +1 @@\n+second\n"}`
			default:
				return "null"
			}
		})
		p.text("+first")
		p.click(p.node("button", "data-file", "b.go"))
		p.text("+second")
		p.click(p.node("button", "aria-label", "关闭 src/b.go"))
		p.text("+first")
	})
	t.Run("browser", func(t *testing.T) {
		var screenshot bytes.Buffer
		if err := jpeg.Encode(&screenshot, image.NewGray(image.Rect(0, 0, 800, 496)), nil); err != nil {
			t.Fatal(err)
		}
		actions := make(chan json.RawMessage, 2)
		p := mountNativePlugin(t, "browser", map[string]string{
			"start": `{"session":"tab"}`, "poll": `{"frame":"` + base64.StdEncoding.EncodeToString(screenshot.Bytes()) + `","title":"Example","mode":"off","url":"about:blank"}`,
		}, "action", func(_ context.Context, b json.RawMessage) string { actions <- b; return `{"ok":true}` })
		p.input(p.node("input", "aria-label", "网址"), "example.test/app")
		p.click(p.node("button", "aria-label", "前往"))
		var req struct{ Session, Action, URL string }
		p.receive(actions, &req)
		if req.Session != "tab" || req.Action != "navigate" || req.URL != "https://example.test/app" {
			t.Fatalf("navigate = %+v", req)
		}
		frame := p.node("img", "alt", "Example")
		// The default 800×600 viewport leaves 496 pixels below the browser controls.
		p.Send(nativevue.Event{ID: frame.ID, Type: "click", X: 0.25, Y: 0.5})
		var click struct {
			Action string
			X, Y   float64
		}
		p.receive(actions, &click)
		if click.Action != "click" || click.X != 200 || click.Y != 248 {
			t.Fatalf("click = %+v", click)
		}
		p.draw()
		p.press(image.Pt(400, 300))
		p.receive(actions, &click)
		if click.Action != "click" || click.X < 350 || click.X > 450 || click.Y < 215 || click.Y > 285 {
			t.Fatalf("center of viewport = %+v", click)
		}
		p.input(p.node("input", "placeholder", "在网页焦点处输入文字"), "浏览器测试")
		p.click(p.text("输入"))
		var insert struct{ Action, Text string }
		p.receive(actions, &insert)
		if insert.Action != "insert" || insert.Text != "浏览器测试" {
			t.Fatalf("insert = %+v", insert)
		}
	})
}

// Drive the real sidebar registration and Git RPCs against disposable repositories.
func TestNativeGitWorkspace(t *testing.T) {
	if testing.Short() {
		t.Skip("builds Git plugin")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	pkg := buildPluginArchive(t, "gitforge")
	setTestHome(t, t.TempDir())
	t.Setenv("APLA_NATIVE_VUE", "")
	work := t.TempDir()
	git := func(repo string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = filepath.Join(work, repo)
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(data))
		}
		return strings.TrimSpace(string(data))
	}
	for _, name := range []string{"alpha", "beta"} {
		if err := os.Mkdir(filepath.Join(work, name), 0700); err != nil {
			t.Fatal(err)
		}
		git(name, "init", "-q", "-b", "main")
		git(name, "config", "user.name", "Test User")
		git(name, "config", "user.email", "test@example.invalid")
		path := filepath.Join(work, name, "notes.txt")
		if err := os.WriteFile(path, []byte("first line\n"), 0600); err != nil {
			t.Fatal(err)
		}
		git(name, "add", "notes.txt")
		git(name, "commit", "-qm", "first commit in "+name)
		if err := os.WriteFile(path, []byte("first line\n新增一行\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.setClient(desktopCore(t))
	installTestArchive(t, d, pkg)
	for _, req := range []link.Request{{Op: "enable", ID: "gitforge", Enabled: true}, {Op: "workspace.open", Path: work}} {
		d.manage(req)
		completeOperation(t, d)
		if d.warning != "" {
			t.Fatal(d.warning)
		}
	}
	engineFrame(d)
	tab := findUI(d.events.tabs, uiKey(d.active, "gitforge", "gitforge"))
	if tab == nil {
		t.Fatal("missing Git tab")
	}
	d.activateUI(tab)
	deadline := time.Now().Add(10 * time.Second)
	for d.events.activating() && time.Now().Before(deadline) {
		engineFrame(d)
		time.Sleep(time.Millisecond)
	}
	engineFrame(d)
	entry := d.uiEntry(d.tool)
	if entry == nil || entry.page == nil || entry.page.native == nil || entry.page.server.URL() != "" {
		t.Fatal("missing native Git page", d.tool, d.warning, d.events.text)
	}
	p := &nativePluginTest{Engine: entry.page.native.Engine, t: t, wake: wake, theme: material.NewTheme()}
	p.Resize(image.Pt(800, 600))
	p.text("first commit in alpha")
	p.click(p.text("notes.txt"))
	p.text("新增一行")
	p.click(p.text("返回"))
	p.text("first commit in alpha")
	p.click(p.text("暂存"))
	p.text("取消暂存")
	if got := git("alpha", "diff", "--cached", "--name-only"); got != "notes.txt" {
		t.Fatal("index:", got)
	}
	p.input(p.node("input", "placeholder", "提交摘要"), "update notes")
	p.click(p.node("button", "aria-label", "切换仓库"))
	p.click(p.text("beta"))
	p.text("first commit in beta")
	p.node("input", "value", "")
	p.click(p.node("button", "aria-label", "切换仓库"))
	p.click(p.text("alpha"))
	p.text("first commit in alpha")
	p.node("input", "value", "update notes")
	p.click(p.text("提交"))
	p.click(p.text("确认提交"))
	p.text("工作区干净")
	if git("alpha", "log", "-1", "--format=%s") != "update notes" || git("beta", "log", "-1", "--format=%s") != "first commit in beta" {
		t.Fatal("wrong commit target")
	}
	p.click(p.node("button", "aria-label", "筛选历史"))
	p.input(p.node("input", "placeholder", "提交信息关键词"), "first")
	p.click(p.text("应用"))
	p.text("已筛选")
	p.text("first commit in alpha")
	p.click(p.node("button", "aria-label", "高级界面"))
	deadline = time.Now().Add(5 * time.Second)
	for d.tool == entry.key && time.Now().Before(deadline) {
		engineFrame(d)
		time.Sleep(time.Millisecond)
	}
	engineFrame(d)
	adv := d.uiEntry(d.tool)
	if adv == nil || adv.page == nil || adv.page.registration.Kind != "html" || adv.page.native != nil || adv.page.server == nil || !localPage(adv.page.server.URL()) {
		t.Fatal("missing external browser action", d.tool, d.warning)
	}
}

func TestNativeVuePackagedTerminal(t *testing.T) {
	dir := os.Getenv("APLA_TERMINAL_DIR")
	if dir == "" || runtime.GOOS == "windows" {
		t.Skip("requires APLA_TERMINAL_DIR and a POSIX shell")
	}
	setTestHome(t, t.TempDir())
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("APLA_NATIVE_VUE", "1")
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Install(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("terminal", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Workspace("workspace.open", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	client := desktopCore(t)
	snap, err := client.Update(t.Context(), link.Request{Op: "list"})
	if err != nil {
		t.Fatal(err)
	}
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.attach("本机", client, snap)
	group := d.active.groups["terminal"]
	if group == nil {
		t.Fatal("missing terminal group")
	}
	d.activateUI(group.tab)
	deadline := time.Now().Add(15 * time.Second)
	for group.opening != nil && time.Now().Before(deadline) {
		d.ProcessHostCalls()
		d.processSidebar()
		time.Sleep(time.Millisecond)
	}
	entry := d.uiEntry(d.tool)
	if entry == nil || entry.page == nil || d.groupFor(entry) != group {
		t.Fatal("terminal did not open", d.events.text)
	}
	p := entry.page
	p.start(d)
	if p.err != nil || p.native == nil || p.server.URL() != "" || p.registration.GoPage == nil || p.registration.Source != "" || p.registration.Entry != "" {
		t.Fatal("expected native terminal without a web server", p.err)
	}
	ui := nativePluginTest{Engine: p.native.Engine, t: t, theme: material.NewTheme()}
	stage := 0
	for time.Now().Before(deadline) {
		d.ProcessHostCalls()
		time.Sleep(5 * time.Millisecond)
		f := p.native.Frame()
		if f == nil {
			continue
		}
		if f.Err != nil {
			t.Fatal(f.Err)
		}
		grid := acpVueFind(f.Tree, "aria-label", "终端")
		text := acpVueText(f.Tree)
		if grid == nil || grid.Grid == nil || grid.Tag != "grid" || strings.Contains(text, "发送") {
			t.Fatalf("expected grid without command controls: %s", text)
		}
		var screen strings.Builder
		for _, row := range grid.Grid.Lines {
			for _, run := range row {
				screen.WriteString(run.Text)
			}
			screen.WriteByte('\n')
		}
		text += screen.String()
		switch stage {
		case 0, 4:
			if !p.server.KeepingAlive() || strings.Contains(text, "新建终端") {
				continue
			}
			ui.sent = nil
			ui.draw()
			ui.draw()
			ui.router.Queue(key.EditEvent{Text: "echo $((12345 + 98765))"})
			ui.draw()
			ui.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
			ui.draw()
			if len(ui.sent) != 3 || ui.sent[0].Type != "resize" || ui.sent[1].Type != "text" || ui.sent[2].Key != "⏎" {
				t.Fatalf("expected resize, text and return at stage %d, got %+v", stage, ui.sent)
			}
		case 1, 5:
			if !strings.Contains(text, "111110") {
				continue
			}
			if stage == 5 {
				return
			}
			ui.click(ui.text("清屏"))
		case 2:
			if strings.Contains(text, "111110") {
				continue
			}
			ui.click(ui.text("结束"))
		case 3:
			if !strings.Contains(text, "新建终端") || p.server.KeepingAlive() {
				continue
			}
			ui.click(ui.text("新建终端"))
		}
		stage++
	}
	t.Fatalf("no PTY result at stage %d, lease active=%v, sent=%+v", stage, p.server.KeepingAlive(), ui.sent)
}

type nativePluginTest struct {
	*nativevue.Engine
	t      *testing.T
	wake   chan struct{}
	view   nativevue.View
	router input.Router
	ops    op.Ops
	theme  *material.Theme
	sent   []nativevue.Event
}

func mountNativePlugin(t *testing.T, id string, replies map[string]string, action string, handle func(context.Context, json.RawMessage) string) *nativePluginTest {
	t.Helper()
	read := func(file string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "plugins", id, file))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	css := func(file string) string { b, _ := json.Marshal(read(file)); return string(b) }
	var source string
	switch id {
	case "files":
		source = "const setiCSS = " + css("seti.css") + ";\n" + read("changes.js")
	default:
		source = read("page.js")
	}
	methods := []string{id + "." + action}
	if id != "files" {
		replies["ping"] = "{}"
		replies["close"] = "{}"
	}
	for k := range replies {
		methods = append(methods, id+"."+k)
	}
	page, err := vuepage.OpenNative(source, methods, func(ctx context.Context, method string, b json.RawMessage) (json.RawMessage, error) {
		name := strings.TrimPrefix(method, id+".")
		if name == action {
			return json.RawMessage(handle(ctx, b)), nil
		}
		return json.RawMessage(replies[name]), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(page.Close)
	p := &nativePluginTest{t: t, wake: make(chan struct{}, 1), theme: material.NewTheme()}
	p.Engine = nativevue.Start(t.Context(), page, source, func() {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	})
	p.Resize(image.Pt(800, 600))
	t.Cleanup(p.Close)
	return p
}

// Keep the same Gio view and input router across Vue patches, as the desktop does.
func (p *nativePluginTest) draw() {
	p.t.Helper()
	f := p.Frame()
	if f.Err != nil {
		p.t.Fatal(f.Err)
	}
	p.ops.Reset()
	g := layout.Context{Ops: &p.ops, Source: p.router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(800, 600))}
	p.view.LayoutFrame(g, p.theme, f, func(e nativevue.Event) { p.sent = append(p.sent, e); p.SendFrame(f, e) })
	p.router.Frame(&p.ops)
}

func (p *nativePluginTest) press(pos image.Point) {
	at := f32.Pt(float32(pos.X), float32(pos.Y))
	p.sent = nil
	p.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: at, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	p.draw()
	p.draw()
}

func (p *nativePluginTest) click(n *nativevue.Node) {
	p.t.Helper()
	p.draw()
	label := cmp.Or(n.Attr["aria-label"], n.Attr["title"], n.Attr["placeholder"], strings.TrimSpace(n.Text))
	labels := map[string]image.Rectangle{}
	for _, s := range p.router.AppendSemantics(nil) {
		if (s.Desc.Class == semantic.Button || s.Desc.Class == semantic.Editor) && s.Desc.Label != "" {
			labels[s.Desc.Label] = s.Desc.Bounds
		}
	}
	viewport := image.Rect(0, 0, 800, 600)
	rect := labels[label]
	if rect.Empty() || !rect.In(viewport) || rect == viewport {
		p.t.Fatalf("%q invalid control bounds at 800×600, controls: %v", label, labels)
	}
	p.t.Logf("%q %v", label, rect)
	p.press(rect.Min.Add(rect.Max).Div(2))
	if n.Tag == "input" {
		return
	}
	for _, e := range p.sent {
		if e.ID == n.ID && e.Type == "click" {
			return
		}
	}
	p.t.Fatalf("click %q at %v did not reach %d, got %+v", label, rect, n.ID, p.sent)
}

func (p *nativePluginTest) input(n *nativevue.Node, value string) {
	p.t.Helper()
	p.click(n)
	p.router.Queue(key.EditEvent{Text: value})
	p.draw()
	for _, e := range p.sent {
		if e.ID == n.ID && e.Type == "input" && e.Value == value {
			p.node("input", "value", value)
			p.draw()
			return
		}
	}
	p.t.Fatalf("edit %q did not reach %d, got %+v", value, n.ID, p.sent)
}
func (p *nativePluginTest) text(s string) *nativevue.Node { p.t.Helper(); return p.node("", "", s) }
func (p *nativePluginTest) node(tag, key, value string) *nativevue.Node {
	p.t.Helper()
	var texts []string
	var find func(*nativevue.Node) *nativevue.Node
	find = func(n *nativevue.Node) *nativevue.Node {
		if _, hidden := n.Attr["hidden"]; hidden {
			return nil
		}
		if n.Attr["role"] == "alert" && n.Text != "" {
			p.t.Fatalf("page alert: %s", n.Text)
		}
		if s := strings.TrimSpace(n.Text); s != "" {
			texts = append(texts, s)
		}
		attr, ok := n.Attr[key]
		if _, disabled := n.Attr["disabled"]; !disabled && ((tag == "" && strings.TrimSpace(n.Text) == value) || (tag == n.Tag && ok && attr == value)) {
			return n
		}
		for _, c := range n.Children {
			if hit := find(c); hit != nil {
				return hit
			}
		}
		return nil
	}
	timeout := time.After(10 * time.Second)
	for {
		if frame := p.Frame(); frame != nil {
			if frame.Err != nil {
				p.t.Fatal(frame.Err)
			}
			texts = texts[:0]
			if hit := find(frame.Tree); hit != nil {
				return hit
			}
		}
		select {
		case <-p.wake:
		case <-timeout:
			p.t.Fatalf("waiting for %s %s=%q, visible text %q", tag, key, value, texts)
		}
	}
}
func (p *nativePluginTest) receive(c <-chan json.RawMessage, out any) {
	p.t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case b := <-c:
			if err := json.Unmarshal(b, out); err != nil {
				p.t.Fatal(err)
			}
			return
		case <-p.wake:
			if err := p.Frame().Err; err != nil {
				p.t.Fatal(err)
			}
		case <-timeout:
			p.t.Fatalf("waiting for RPC %T", out)
		}
	}
}

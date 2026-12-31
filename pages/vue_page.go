package pages

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"aplaresearch/internal/nativevue"
	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"github.com/solosw/AplaResearch/sdk/gopage"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// A page supplies its own source or names a packaged HTML entry. Only the
// bound core reads package files, including in an SSH workspace.
type pageRegistration struct {
	GoPage     *gopage.Config  `json:"goPage,omitempty"`
	Background bool            `json:"background,omitempty"`
	SSHMethod  string          `json:"sshMethod,omitempty"`
	Region     UIRegion        `json:"region,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	TitleEn    string          `json:"titleEn,omitempty"`
	Entry      string          `json:"entry"`
	Source     string          `json:"source"`
	Methods    []string        `json:"methods"`
	Open       bool            `json:"open"`
	Data       json.RawMessage `json:"data,omitempty"`
}

// A renderer publishes immutable frames from its page worker. Only the window
// goroutine owns the Gio controls, geometry and visibility transitions.
type nativeMount struct {
	*nativevue.Engine
	view   nativevue.View
	size   image.Point
	hidden atomic.Bool
}

type pluginPage struct {
	native         *nativeMount
	drawn, visible bool
	editor         *codePage
	badge          *tabBadge
	registration   *pageRegistration
	inbox          chan json.RawMessage
	cancelMount    context.CancelFunc
	session        *workspaceSession
	owner          string
	server         *vuepage.Page
	binding        *atomic.Pointer[pageBinding]
	closing        bool
	err            error
}

func (p *pluginPage) matches(next *pageRegistration) bool {
	old := p.registration
	return next != nil && (old.GoPage == next.GoPage || old.GoPage != nil && next.GoPage != nil && *old.GoPage == *next.GoPage) && old.Kind == next.Kind && old.Source == next.Source && old.Entry == next.Entry &&
		old.Background == next.Background && old.SSHMethod == next.SSHMethod && slices.Equal(old.Methods, next.Methods)
}

func (p *pluginPage) close() {
	if p == nil {
		return
	}
	if p.cancelMount != nil {
		p.cancelMount()
		p.cancelMount = nil
	}
	if p.native != nil {
		p.native.Close()
		p.native = nil
	}
	if p.editor != nil {
		p.editor.closePreview()
	}
	p.drawn, p.visible, p.closing = false, false, false
	if p.server != nil {
		p.server.Close()
		p.server = nil
	}
	p.err = nil
}

// Stop the affected pages together, while their original core can still
// accept cleanup calls. The returned wait can run off the UI thread.
func (d *Desktop) closeWorkers(match func(*pluginPage) bool) func() {
	var closing []*vuepage.Page
	for _, w := range d.sessions {
		for _, entry := range w.ui {
			p := entry.page
			if p != nil && p.server != nil && match(p) && p.server.KeepingAlive() {
				p.closing = true
				closing = append(closing, p.server)
				if p.native != nil {
					p.native.Close()
				}
				p.server.Close()
			}
		}
	}
	return func() {
		for _, server := range closing {
			server.WaitForWorkers()
		}
	}
}

// Each page request snapshots one connection. A new mount gets its own
// pointer so delayed cleanup from a closed bridge cannot follow a reconnect.
type pageBinding struct {
	bound context.Context
	ready chan struct{}
}

func (p *pluginPage) bindServer(w *workspaceSession, resume bool) {
	p.session = w
	b := &pageBinding{bound: w.bind(w.ctx)}
	if resume {
		b.ready = make(chan struct{})
	}
	p.binding.Store(b)
	owner := p.owner
	version := (*w.uiSources.Load())[owner].Version
	var once sync.Once
	p.server.SetPin(func(ctx context.Context) (io.Closer, error) {
		if !w.currentUISource(b.bound, owner) || w.ctx.Err() != nil {
			return nil, context.Canceled
		}
		hold, err := w.client.PinPlugin(w.bind(ctx), owner, version)
		if err == nil && b.ready != nil {
			once.Do(func() { close(b.ready) })
		}
		return hold, err
	})
}

func nativePagesEnabled() bool { return os.Getenv("APLA_NATIVE_VUE") != "0" }

func (p *pluginPage) start(d *Desktop) {
	// Never resolve the owner or workspace from the page request body.
	w, owner := p.session, p.owner
	// A retained page can bind to a new workspace after SSH reconnect.
	// Each peer also observes the workspace that authorized it.
	mount, cancelMount := context.WithCancel(d.ctx)
	p.cancelMount = cancelMount
	sshMethod := p.registration.SSHMethod
	inbox := p.inbox
	var badge *tabBadge
	if p.registration.Region == UITab && w.groups[owner] != nil {
		badge = new(tabBadge)
		p.badge = badge
	}
	var version string
	if sources := w.uiSources.Load(); sources != nil && (*sources)[owner] != nil {
		version = (*sources)[owner].Version
	}
	var editorURL string // Published before the first binding store.
	binding := new(atomic.Pointer[pageBinding])
	p.binding = binding
	stale := errors.New(d.tr("页面所属的工作区或插件已失效", "Workspace or plugin no longer available"))
	call := func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		b := binding.Load()
		if b == nil {
			return nil, stale
		}
		w := sessionFromContext(b.bound)
		if vuepage.IsCleanup(ctx) {
			if w.ctx.Err() != nil || !w.currentUISource(b.bound, owner) {
				return nil, stale
			}
			return nil, w.client.CallVersion(w.bind(ctx), owner, version, method, params, nil)
		}
		if b.ready != nil {
			select {
			case <-b.ready:
			case <-w.ctx.Done():
				return nil, stale
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		client, ctx, release := d.pageCall(ctx, w)
		defer release()
		if client != w.client || sessionFromContext(ctx) != w || !w.currentUISource(b.bound, owner) || ctx.Err() != nil {
			return nil, stale
		}
		if method == owner+".badge" && badge != nil {
			if err := badge.update(params); err != nil {
				return nil, err
			}
			d.invalidate()
			return json.RawMessage("true"), nil
		}
		if method == owner+".take" && inbox != nil {
			select {
			case data := <-inbox:
				return data, nil
			default:
				return json.RawMessage("null"), nil
			}
		}
		if sshMethod != "" && method == sshMethod {
			grant := &sshGrant{page: p, binding: b, mount: mount, method: method}
			var err error
			ctx, err = d.authorizeSSH(ctx, w, grant, params)
			if err != nil {
				return nil, err
			}
		}
		if method == "workspace.editorBridge" {
			if w.endpoint != "本机" || editorURL == "" || !documentSource(ctx, w, owner) || binding.Load() != b || mount.Err() != nil {
				return nil, stale
			}
			return json.Marshal(editorURL)
		}
		if method == "workspace.openEditor" {
			return d.openEditor(ctx, w, owner, params, func() bool { return binding.Load() == b && mount.Err() == nil && w.currentUISource(b.bound, owner) })
		}
		if method == "workspace.openURL" {
			return openPageURL(ctx, w, owner, params, func() bool { return binding.Load() == b && mount.Err() == nil && w.currentUISource(b.bound, owner) })
		}
		if method == "workspace.openDocument" {
			return openDocument(ctx, w, owner, params)
		}
		var result json.RawMessage
		err := client.CallVersion(ctx, owner, version, method, params, &result)
		if binding.Load() != b {
			return nil, stale
		}
		return result, err
	}
	reg := p.registration
	native := reg.GoPage != nil || reg.Kind != "html" && reg.Source != "" && nativePagesEnabled()
	if reg.GoPage != nil {
		p.server, p.err = vuepage.OpenControls(reg.Methods, call)
	} else if native {
		p.server, p.err = vuepage.OpenNative(reg.Source, reg.Methods, call)
	} else if reg.Kind == "html" {
		var load func(context.Context, string) ([]byte, error)
		if reg.Source == "" {
			entry := reg.Entry
			load = func(ctx context.Context, name string) ([]byte, error) {
				b := binding.Load()
				if b == nil {
					return nil, stale
				}
				w := sessionFromContext(b.bound)
				client, ctx, release := d.pageCall(ctx, w)
				defer release()
				if client != w.client || ctx.Err() != nil || !w.currentUISource(b.bound, owner) {
					return nil, stale
				}
				file := entry
				if name != "" {
					file = path.Dir(entry) + "/" + name
				}
				data, err := client.PageAsset(ctx, owner, version, file)
				if binding.Load() != b || ctx.Err() != nil || !w.currentUISource(b.bound, owner) {
					return nil, stale
				}
				return data, err
			}
		}
		p.server, p.err = vuepage.OpenHTML(reg.Source, reg.Methods, call, load)
	} else {
		p.server, p.err = vuepage.Open(reg.Source, reg.Methods, call)
	}
	if p.server != nil {
		editorURL = p.server.EditorURL()
		p.server.SetDragRegion(dragRegion(p.registration.Region))
		bound := w.bind(w.ctx)
		if e := d.connectionFor(w.client); e != nil && e.snapshot != nil && e.snapshot.PageLeases && w.currentUISource(bound, owner) {
			p.bindServer(w, false)
		} else {
			binding.Store(&pageBinding{bound: bound})
		}
		p.server.SetTheme(d.vue.theme)
		if native {
			n := new(nativeMount)
			wake := func() {
				if !n.hidden.Load() {
					d.invalidate()
				}
			}
			if reg.GoPage != nil {
				badgeMethod := ""
				if badge != nil && slices.Contains(reg.Methods, owner+".badge") {
					badgeMethod = owner + ".badge"
				}
				n.Engine = nativevue.StartControls(mount, p.server, *reg.GoPage, badgeMethod, wake)
			} else {
				n.Engine = nativevue.Start(mount, p.server, reg.Source, wake)
			}
			p.native, p.visible = n, true
		}
	}
}

func (p *pluginPage) draw(g C, d *Desktop, e *uiEntry) D {
	if !d.pageVisible(e) {
		return D{Size: g.Constraints.Max}
	}
	if p.registration.Kind == "editor" {
		if p.editor == nil {
			p.editor = newCodePage(d, p, e.key)
		}
		if e.pinnedEditor() {
			e.OnDrag = p.editor.onDrag
		}
		return p.editor.draw(g)
	}
	if p.closing {
		if d.busy {
			return D{Size: g.Constraints.Max}
		}
		// Management failed. Remount the page instead of reusing a closed bridge.
		p.close()
	}
	if p.server == nil && p.err == nil {
		p.start(d)
	}
	return p.drawVue(g, d, e)
}

func (p *pluginPage) drawVue(g C, d *Desktop, e *uiEntry) D {
	var frame *nativevue.Frame
	if n := p.native; n != nil {
		if !p.visible {
			p.visible = true
			n.hidden.Store(false)
			n.Visible(true)
		}
		size := image.Pt(int(g.Metric.PxToDp(g.Constraints.Max.X)), int(g.Metric.PxToDp(g.Constraints.Max.Y)))
		if size != n.size {
			n.size = size
			n.Resize(size)
		}
		frame = n.Frame()
		if frame != nil && frame.Err != nil {
			p.close()
			// Keep long script errors and stack traces from pushing Retry off screen.
			message, _, _ := strings.Cut(frame.Err.Error(), "\n")
			for i := range message {
				if i >= 160 {
					message = message[:i] + "…"
					break
				}
			}
			p.err = errors.New(strings.Clone(message))
		}
	}
	if p.err != nil {
		return col(10, fixed(d.sub(d.tr("页面启动失败，", "Page failed to start. ")+p.err.Error())), fixed(d.action("vue-retry:"+e.key, d.tr("重试", "Retry"), false, true, p.close)))(g)
	}
	p.drawn = true
	semantic.LabelOp(vueLabel + string(e.region)).Add(g.Ops)
	semantic.DescriptionOp(e.label()).Add(g.Ops)
	if n := p.native; n != nil {
		if frame == nil {
			return layout.Center.Layout(g, d.sub(d.tr("正在加载…", "Loading…")))
		}
		if text := n.TakeClipboard(); text != nil && g.Enabled() {
			g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(*text))})
		}
		n.view.Fallback = desktopFonts().fallback
		return n.view.LayoutFrame(g, d.Theme, frame, func(ev nativevue.Event) { n.SendFrame(frame, ev) })
	}
	open := d.action("vue-open:"+e.key, d.tr("在浏览器中打开", "Open in browser"), true, true, func() {
		if err := openBrowser(p.server.URL()); err != nil {
			d.notify(d.tr("无法启动系统浏览器，请检查默认浏览器设置。", "Could not open the browser. Check your default browser settings."), true)
		}
	})
	if e.region != UITab {
		return layout.Center.Layout(g, open)
	}
	return layout.Center.Layout(g, col(12, fixed(d.title(e.Title)), fixed(d.sub(d.tr("此页面使用系统浏览器，使用期间请保留这个标签。", "Keep this tab open while using this page in your browser."))), fixed(open)))
}

// vuepage.Open creates one HTTP server and one random URL per plugin page.
func localPage(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Path != "/" && u.Path != ""
}

func openBrowser(address string) error {
	if !localPage(address) {
		return errors.New("invalid local page URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", address)
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

const vueLabel = "Vue 插件页面"

type vueDisplay struct {
	theme vuepage.Theme
	font  vuepage.Font
}

func (d *Desktop) syncVueTheme(kind string, colors map[string]string) {
	font := d.vue.font
	if font.Family != "" && !slices.Contains(desktopFonts().families, font.Family) {
		font.Family = ""
	}
	d.vue.theme = vuepage.NewTheme(kind, colors).WithFont(font)
	for _, w := range d.allSessions() {
		for _, e := range w.ui {
			if e.page != nil && e.page.server != nil {
				e.page.server.SetTheme(d.vue.theme)
			}
		}
	}
}

func (d *Desktop) ViewEvent(host *app.Window, event app.ViewEvent) {
	d.drag.native.event(host, event, d.queueNativeDrag)
}

func (d *Desktop) pageVisible(e *uiEntry) bool {
	if e.closed || d.active != e.page.session || d.tree.closing != nil {
		return false
	}
	if e.region == UISettings {
		return d.active != nil && d.settings && strings.TrimSpace(d.search.Text()) == "" &&
			d.pluginModal == nil && d.uiEntry(e.key) == e &&
			(d.section == e.key || d.section == "apla.plugins" && d.pluginSettingsPage == e)
	}
	if d.settings {
		return false
	}
	switch e.region {
	case UILeft:
		return !d.prefs.HideLeft && d.leftPanel == e.key
	case UITab:
		return !d.prefs.HideCenter && d.tool == e.key
	case UIRight:
		return !d.prefs.HideRight && d.rightPanel == e.key
	case UIBottom:
		return d.bottomPanel == e.key
	}
	return false
}

func (p *pluginPage) hideVue() {
	p.drawn = false
	if !p.visible {
		return
	}
	p.visible = false
	if n := p.native; n != nil {
		n.hidden.Store(true)
		n.TakeClipboard()
		n.Visible(false)
	}
}

func (d *Desktop) finishVue() {
	if d.active == nil {
		return
	}
	for _, e := range d.active.ui {
		p := e.page
		if p == nil || p.native == nil {
			continue
		}
		if p.visible && (!p.drawn || !d.pageVisible(e)) {
			p.hideVue()
		}
		p.drawn = false
	}
}

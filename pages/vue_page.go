package pages

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"net/url"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"aplaresearch/internal/vuepage"
	"gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"
)

// Entry identifies a single module in the plugin package. Only the service
// reads files, so a remote core and a local core use exactly the same protocol.
type pageRegistration struct {
	Region  UIRegion `json:"region,omitempty"`
	Kind    string   `json:"kind,omitempty"`
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Entry   string   `json:"entry"`
	Source  string   `json:"source"`
	Methods []string `json:"methods"`
	Open    bool     `json:"open"`
}

type pluginPage struct {
	view           vueView
	drawn, visible bool
	editor         *codePage
	registration   *pageRegistration
	session        *workspaceSession
	owner          string
	server         *vuepage.Page
	err            error
}

func (p *pluginPage) matches(next *pageRegistration) bool {
	old := p.registration
	return next != nil && old.Kind == next.Kind && old.Source == next.Source && old.Entry == next.Entry && slices.Equal(old.Methods, next.Methods)
}

func (p *pluginPage) close() {
	if p == nil {
		return
	}
	p.view.close()
	p.drawn, p.visible = false, false
	if p.server != nil {
		p.server.Close()
		p.server = nil
	}
	p.err = nil
}

func (p *pluginPage) start(d *Desktop) {
	// Never resolve the owner or workspace from the browser's request body.
	w, owner := p.session, p.owner
	bound := w.bind(w.ctx)
	stale := errors.New(d.tr("页面所属的工作区或插件已失效", "Workspace or plugin no longer available"))
	p.server, p.err = vuepage.Open(p.registration.Source, p.registration.Methods, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		client, ctx, release := d.pageCall(ctx)
		defer release()
		if client != w.client || sessionFromContext(ctx) != w || !w.currentUISource(bound, owner) || ctx.Err() != nil {
			return nil, stale
		}
		var result json.RawMessage
		err := client.Call(ctx, owner, method, params, &result)
		return result, err
	})
	if p.server != nil {
		p.server.SetTheme(d.vue.theme)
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
		return p.editor.draw(g)
	}
	if p.server == nil && p.err == nil {
		p.start(d)
	}
	if p.err != nil {
		return col(10, fixed(d.sub(d.tr("页面启动失败，", "Page failed to start. ")+p.err.Error())), fixed(d.action("vue-retry:"+e.key, d.tr("重试", "Retry"), false, true, p.close)))(g)
	}
	p.drawn = true
	semantic.LabelOp(vueLabel + string(e.region)).Add(g.Ops)
	semantic.DescriptionOp(e.label()).Add(g.Ops)
	if d.vue.window != nil {
		p.view.event(d.vue.host, d.vue.window)
	}
	if p.view.available() {
		return D{Size: g.Constraints.Max}
	}
	open := d.action("vue-open:"+e.key, d.tr("在浏览器中打开", "Open in browser"), true, true, func() {
		if err := openBrowser(p.server.URL()); err != nil {
			d.notify(d.tr("无法启动系统浏览器，请检查默认浏览器设置。", "Could not open the browser. Check your default browser settings."), true)
		}
	})
	if message := p.view.failure(); message != "" {
		return layout.Center.Layout(g, col(6, fixed(open), fixed(d.sub(message))))
	}
	if e.region != UITab {
		return layout.Center.Layout(g, open)
	}
	return layout.Center.Layout(g, col(12, fixed(d.title(e.Title)), fixed(d.sub(d.tr("当前平台使用浏览器显示此页面。", "This page opens in your browser on this platform."))), fixed(open)))
}

// vuepage.Open creates one HTTP server and one random URL per plugin page.
func localPage(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Path != "/" && u.Path != ""
}

func openBrowser(address string) error {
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
	host   *app.Window
	window app.ViewEvent
	theme  vuepage.Theme
}

func (d *Desktop) syncVueTheme(kind string, colors map[string]string) {
	d.vue.theme = vuepage.NewTheme(kind, colors)
	for _, w := range d.allSessions() {
		for _, e := range w.ui {
			if e.page != nil && e.page.server != nil {
				e.page.server.SetTheme(d.vue.theme)
			}
		}
	}
}

// A native view belongs to one page. Hiding it preserves the JavaScript state
// when another page is selected in the same part of the workbench.
func (d *Desktop) ViewEvent(host *app.Window, event app.ViewEvent) {
	d.vue.host, d.vue.window = host, event
	// Hidden workspace views still belong to this native window.
	for _, w := range d.allSessions() {
		for _, e := range w.ui {
			if e.page != nil {
				e.page.view.event(host, event)
			}
		}
	}
}

func (d *Desktop) pageVisible(e *uiEntry) bool {
	if e.closed || d.active != e.page.session || d.tree.closing != nil {
		return false
	}
	if e.region == UISettings {
		return d.active != nil && d.settings && strings.TrimSpace(d.search.Text()) == "" &&
			d.pluginModal == nil && !d.pickingPackage() && d.uiEntry(e.key) == e &&
			(d.section == e.key || d.section == "apla.plugins" && d.pluginSettingsPage == e)
	}
	if d.settings {
		return false
	}
	switch e.region {
	case UITab:
		return !d.prefs.HideCenter && d.tool == e.key
	case UIRight:
		return !d.prefs.HideRight && d.rightPanel == e.key
	case UIBottom:
		return d.bottomPanel == e.key
	}
	return false
}

// Read final clipped rectangles in one pass, after Gio has applied splitter offsets.
func vueBounds(g C) map[UIRegion]image.Rectangle {
	var router input.Router
	router.Frame(g.Ops)
	bounds := make(map[UIRegion]image.Rectangle, 3)
	for _, node := range router.AppendSemantics(nil) {
		if region, ok := strings.CutPrefix(node.Desc.Label, vueLabel); ok && node.Desc.Description != "" {
			bounds[UIRegion(region)] = node.Desc.Bounds
		}
	}
	return bounds
}

func (d *Desktop) finishVue(g C, toastHeight int) {
	if d.active == nil {
		return
	}
	var bounds map[UIRegion]image.Rectangle
	for _, e := range d.active.ui {
		p := e.page
		if p == nil {
			continue
		}
		drawn := p.drawn
		p.drawn = false
		if !p.view.available() {
			continue
		}
		if !drawn || p.server == nil || !d.pageVisible(e) {
			if p.visible {
				p.view.show("", image.Rectangle{})
				p.visible = false
			}
			continue
		}
		if bounds == nil {
			bounds = vueBounds(g)
		}
		rect := bounds[e.region]
		rect.Max.Y = min(rect.Max.Y, g.Constraints.Max.Y-toastHeight)
		p.view.place(g, p.server.URL(), rect)
		p.visible = !rect.Empty()
	}
}

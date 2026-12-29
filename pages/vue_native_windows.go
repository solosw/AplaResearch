package pages

import (
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
	"unsafe"

	"gioui.org/app"
	wv "github.com/wailsapp/go-webview2/pkg/webview2"
	"github.com/wailsapp/go-webview2/webviewloader"
)

// Only the Gio event consumer touches vueView. Gio's window thread already
// pumps Win32 messages. Window.Run dispatches to it even during a FrameEvent.
type vueView struct {
	window *app.Window
	parent uintptr
	panel  *edgePanel
	bounds image.Rectangle
	failed bool
}

func (v *vueView) event(w *app.Window, e app.ViewEvent) {
	win, _ := e.(app.Win32ViewEvent)
	if win.HWND != v.parent {
		v.close()
		v.window, v.parent = w, win.HWND
	}
	if v.panel != nil && v.panel.state.Load() == edgeFailed {
		v.close()
		v.failed = true
	}
}

func (v *vueView) failure() string {
	if v.failed {
		return "内嵌页面无法加载或已停止响应。请检查 Microsoft Edge WebView2 运行时，或在浏览器中打开。"
	}
	return ""
}
func (v *vueView) available() bool { return v.window != nil && v.parent != 0 && !v.failed }

func (v *vueView) close() {
	if p := v.panel; p != nil {
		if p.sta == nil {
			// No native state was acquired if the window could not attach.
			p.destroy()
		} else if p.state.Load() != edgeClosed {
			v.window.Run(p.destroy)
		}
		v.panel = nil
	}
	v.bounds = image.Rectangle{}
	v.failed = false
}

func (v *vueView) place(_ C, address string, bounds image.Rectangle) {
	v.show(address, bounds)
}

func (v *vueView) show(address string, bounds image.Rectangle) {
	if !v.available() {
		return
	}
	if address == "" || bounds.Empty() {
		bounds = image.Rectangle{}
	} else if v.panel == nil || v.panel.address != address {
		v.close()
		if !localPage(address) {
			v.failed = true
			v.window.Invalidate()
			return
		}
		p := &edgePanel{parent: v.parent, address: address, bounds: bounds, invalidate: v.window.Invalidate}
		v.panel = p
		p.timer = time.AfterFunc(20*time.Second, func() {
			if p.state.CompareAndSwap(edgeStarting, edgeFailed) {
				p.invalidate()
			}
		})
		v.bounds = bounds
		v.window.Run(p.start)
		return
	}
	if p := v.panel; p != nil && v.bounds != bounds {
		v.bounds = bounds
		v.window.Run(func() { p.bounds = bounds; p.applyBounds() })
	}
}

const (
	edgeStarting uint32 = iota
	edgeReady
	edgeFailed
	edgeClosed
)

// All COM references and mutable geometry live on the HWND's STA. Only
// the status crosses threads, and an expired callback cannot revive a page.
type edgePanel struct {
	parent       uintptr
	address      string
	invalidate   func()
	state        atomic.Uint32
	timer        *time.Timer
	sta          *edgeWindow
	navigationID uint64
	lastHang     time.Time
	focused      bool
	controller   *wv.ICoreWebView2Controller
	bounds       image.Rectangle
}

func (p *edgePanel) fail() {
	for {
		old := p.state.Load()
		if old >= edgeFailed {
			return
		}
		if p.state.CompareAndSwap(old, edgeFailed) {
			p.invalidate()
			return
		}
	}
}

func (p *edgePanel) start() {
	initEdge()
	if !p.watchWindow() {
		p.fail()
		return
	}
	cache, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		p.fail()
		return
	}
	p.sta.pending++
	if err = webviewloader.CreateCoreWebView2EnvironmentWithOptions(p, webviewloader.WithUserDataFolder(filepath.Join(cache, "AplaResearch", "WebView2"))); err != nil {
		p.sta.pending--
		p.fail()
	}
}

func (p *edgePanel) EnvironmentCompleted(hr webviewloader.HRESULT, env *webviewloader.ICoreWebView2Environment) webviewloader.HRESULT {
	defer func() { p.sta.pending-- }()
	if p.state.Load() != edgeStarting {
		return 0
	}
	if hr < 0 || env == nil {
		p.fail()
		return 0
	}
	handler := controllerHandler(p.created)
	defer handler.Close()
	api := (*wv.ICoreWebView2Environment)(unsafe.Pointer(env))
	// HWND is passed by value, not by address as in the generated wrapper.
	p.sta.pending++
	result, _, _ := api.Vtbl.CreateCoreWebView2Controller.Call(uintptr(unsafe.Pointer(api)), p.parent, handler.Ref())
	if int32(result) < 0 {
		p.sta.pending--
		p.fail()
	}
	return 0
}

func (p *edgePanel) created(hr uintptr, c *wv.ICoreWebView2Controller) {
	defer func() { p.sta.pending-- }()
	if int32(hr) < 0 || c == nil {
		p.fail()
		return
	}
	if p.state.Load() != edgeStarting {
		c.Close()
		return
	}
	c.AddRef()
	p.controller = c
	web, err := c.GetCoreWebView2()
	if err != nil || web == nil {
		p.fail()
		return
	}
	defer web.Vtbl.CallRelease(unsafe.Pointer(web))
	if !p.secure(web) {
		p.fail()
		return
	}
	p.applyBounds()
	if p.state.Load() == edgeStarting && web.Navigate(p.address) != nil {
		p.fail()
	}
}

func (p *edgePanel) destroy() {
	if p.state.Swap(edgeClosed) == edgeClosed {
		return
	}
	p.timer.Stop()
	if p.sta != nil {
		delete(p.sta.panels, p)
	}
	if c := p.controller; c != nil {
		p.restoreFocus()
		p.controller = nil
		c.Close()
		c.Vtbl.CallRelease(unsafe.Pointer(c))
	}
}

func (p *edgePanel) applyBounds() {
	c, r := p.controller, p.bounds
	if c == nil || (!r.Empty() && p.state.Load() >= edgeFailed) {
		return
	}
	var visible uintptr
	if r.Empty() {
		p.restoreFocus()
	} else {
		visible = 1
		if !setEdgeBounds(c, r) || c.NotifyParentWindowPositionChanged() != nil {
			p.fail()
			return
		}
	}
	hr, _, _ := c.Vtbl.PutIsVisible.Call(uintptr(unsafe.Pointer(c)), visible)
	if int32(hr) < 0 {
		p.fail()
	}
}

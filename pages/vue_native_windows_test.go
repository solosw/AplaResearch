package pages

import (
	"image"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"gioui.org/app"
	wv "github.com/wailsapp/go-webview2/pkg/webview2"
)

func TestEdgeLateCreation(t *testing.T) {
	var invalidations, closed int
	p := &edgePanel{sta: &edgeWindow{pending: 2}, invalidate: func() { invalidations++ }, timer: time.NewTimer(time.Minute)}
	p.EnvironmentCompleted(-1, nil)
	p.fail()
	if invalidations != 1 || p.state.Load() != edgeFailed {
		t.Fatal("failed startup not reported exactly once")
	}
	// A window without a driver executes Run on this goroutine.
	w := new(app.Window)
	v := vueView{window: w, parent: 1, panel: p}
	v.event(w, app.Win32ViewEvent{HWND: 1})
	if v.available() || v.failure() == "" || p.state.Load() != edgeClosed {
		t.Fatal("missing browser fallback")
	}
	c := &wv.ICoreWebView2Controller{Vtbl: &wv.ICoreWebView2ControllerVtbl{Close: wv.NewComProc(func(_ uintptr) uintptr { closed++; return 0 })}}
	p.created(0, c)
	if closed != 1 || p.controller != nil || invalidations != 1 {
		t.Fatal("late controller revived closed page")
	}
}

func TestEdgeWindowShutdown(t *testing.T) {
	sta := &edgeWindow{pending: 2, panels: map[*edgePanel]struct{}{}}
	makePanel := func() *edgePanel {
		p := &edgePanel{sta: sta, timer: time.NewTimer(time.Minute)}
		sta.panels[p] = struct{}{}
		return p
	}
	a, b := makePanel(), makePanel()
	a.destroy()
	b.destroy()
	if sta.closing || sta.pending != 2 || len(sta.panels) != 0 {
		t.Fatal("closing the last page released pending work")
	}
	a.EnvironmentCompleted(-1, nil)
	if sta.pending != 1 || sta.closing {
		t.Fatal("late environment corrupted the active apartment")
	}
	c := makePanel()
	sta.closePanels()
	if !sta.closing || len(sta.panels) != 0 || c.state.Load() != edgeClosed || sta.pending != 1 {
		t.Fatal("shutdown did not detach panels")
	}
	b.created(0, nil)
	if sta.pending != 0 || b.controller != nil {
		t.Fatal("late controller revived after shutdown")
	}
	// A destroyed HWND must never be passed back to Window.Run.
	v := vueView{parent: 1, panel: c}
	v.event(nil, app.Win32ViewEvent{})
}

func TestEdgeUnresponsive(t *testing.T) {
	count := 0
	p := &edgePanel{invalidate: func() { count++ }}
	p.state.Store(edgeReady)
	now := time.Now()
	const hang = wv.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE
	p.processFailed(hang, now)
	p.processFailed(hang, now.Add(20*time.Second))
	if count != 0 {
		t.Fatal("transient unresponsiveness triggered fallback")
	}
	p.processFailed(hang, now.Add(25*time.Second))
	if count != 1 || p.state.Load() != edgeFailed {
		t.Fatal("sustained hang did not trigger fallback")
	}
}

func TestEdgeReloadFailure(t *testing.T) {
	var status wv.COREWEBVIEW2_WEB_ERROR_STATUS
	var id uint64 = 1
	var success int32 = 1
	args := &wv.ICoreWebView2NavigationCompletedEventArgs{Vtbl: &wv.ICoreWebView2NavigationCompletedEventArgsVtbl{
		GetIsSuccess:      wv.NewComProc(func(_ uintptr, out *int32) uintptr { *out = success; return 0 }),
		GetNavigationId:   wv.NewComProc(func(_ uintptr, out *uint64) uintptr { *out = id; return 0 }),
		GetWebErrorStatus: wv.NewComProc(func(_ uintptr, out *wv.COREWEBVIEW2_WEB_ERROR_STATUS) uintptr { *out = status; return 0 }),
	}}
	count := 0
	p := &edgePanel{navigationID: id, invalidate: func() { count++ }, timer: time.NewTimer(time.Minute)}
	p.navigationCompleted(0, args)
	if p.state.Load() != edgeReady {
		t.Fatal("initial load failed")
	}
	success = 0
	p.navigationID = 2
	p.navigationCompleted(0, args) // superseded
	id = 2
	status = wv.COREWEBVIEW2_WEB_ERROR_STATUS_OPERATION_CANCELED
	p.navigationCompleted(0, args)
	if count != 0 || p.state.Load() != edgeReady {
		t.Fatal("cancellation or stale event triggered fallback")
	}
	id = 3
	p.navigationID = id
	status = wv.COREWEBVIEW2_WEB_ERROR_STATUS_CANNOT_CONNECT
	p.navigationCompleted(0, args)
	if count != 1 || p.state.Load() != edgeFailed {
		t.Fatal("reload left a blank pane")
	}
}

func TestEdgeBoundsABI(t *testing.T) {
	var got wv.RECT
	table := &wv.ICoreWebView2ControllerVtbl{}
	if runtime.GOARCH == "arm64" {
		table.PutBounds = wv.NewComProc(func(_ uintptr, lo, hi uintptr) uintptr {
			pair := [2]uintptr{lo, hi}
			got = *(*wv.RECT)(unsafe.Pointer(&pair))
			return 0
		})
	} else {
		table.PutBounds = wv.NewComProc(func(_ uintptr, r *wv.RECT) uintptr { got = *r; return 0 })
	}
	c := &wv.ICoreWebView2Controller{Vtbl: table}
	if !setEdgeBounds(c, image.Rect(25, 67, 1200, 540)) || got != (wv.RECT{Left: 25, Top: 67, Right: 1200, Bottom: 540}) {
		t.Fatalf("bounds changed in native call: %v", got)
	}
}

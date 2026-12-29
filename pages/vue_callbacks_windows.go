package pages

import (
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	wv "github.com/wailsapp/go-webview2/pkg/webview2"
	"golang.org/x/sys/windows"
)

// combridge holds callbacks until WebView2 releases its last COM reference,
// including callbacks delivered after the corresponding tab has closed.
type edgeHandler[T any] func(uintptr, *T)

func registerHandler[T any](iid string) {
	combridge.RegisterVTable[combridge.IUnknown, edgeHandler[T]](iid, func(this, sender uintptr, arg *T) uintptr {
		combridge.Resolve[edgeHandler[T]](this)(sender, arg)
		return 0
	})
}

func registerEdgeHandlers() {
	registerHandler[wv.ICoreWebView2Controller]("{6C4819F3-C9B7-4260-8127-C9F5BDE7F68C}")
	registerHandler[wv.ICoreWebView2NavigationStartingEventArgs]("{9ADBE429-F36D-432B-9DDC-F8881FBD76E3}")
	registerHandler[wv.ICoreWebView2NavigationCompletedEventArgs]("{D33A35BF-1C49-4F98-93AB-006E0533FE1C}")
	registerHandler[wv.ICoreWebView2NewWindowRequestedEventArgs]("{D4C185FE-C81C-4989-97AF-2D3FA7AB5651}")
	registerHandler[wv.ICoreWebView2PermissionRequestedEventArgs]("{15E1C6A3-C72A-4DF3-91D7-D097FBEC6BFD}")
	registerHandler[wv.ICoreWebView2DownloadStartingEventArgs]("{EFEDC989-C396-41CA-83F7-07F845A55724}")
	registerHandler[wv.ICoreWebView2ProcessFailedEventArgs]("{79E0AEA4-990B-42D9-AA1D-0FCC2E5BC7F1}")
	registerHandler[wv.ICoreWebView2MoveFocusRequestedEventArgs]("{69035451-6DC7-4CB8-9BCE-B2BD70AD289F}")
	registerHandler[wv.IUnknown]("{05EA24BD-6452-4926-9014-4B82B498135D}")
}

func controllerHandler(fn edgeHandler[wv.ICoreWebView2Controller]) *combridge.ComObject[edgeHandler[wv.ICoreWebView2Controller]] {
	return combridge.New(fn)
}

func listen[T any](source unsafe.Pointer, add wv.ComProc, invoke edgeHandler[T]) bool {
	h := combridge.New(invoke)
	defer h.Close()
	var token wv.EventRegistrationToken
	hr, _, _ := add.Call(uintptr(source), h.Ref(), uintptr(unsafe.Pointer(&token)))
	return int32(hr) >= 0
}

// The generated setters in v1.0.23 pass pointers for BOOL and enum
// arguments. Win32 requires them to be passed by value.
func setEdgeValue(obj unsafe.Pointer, set wv.ComProc, value uintptr) bool {
	hr, _, _ := set.Call(uintptr(obj), value)
	return int32(hr) >= 0
}

func (p *edgePanel) navigationStarting(_ uintptr, args *wv.ICoreWebView2NavigationStartingEventArgs) {
	// GetUri takes an LPWSTR*, not an LPWSTR.
	var ptr *uint16
	hr, _, _ := args.Vtbl.GetUri.Call(uintptr(unsafe.Pointer(args)), uintptr(unsafe.Pointer(&ptr)))
	defer windows.CoTaskMemFree(unsafe.Pointer(ptr))
	if int32(hr) < 0 || ptr == nil || windows.UTF16PtrToString(ptr) != p.address {
		setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutCancel, 1)
		return
	}
	id, err := args.GetNavigationId()
	if err != nil {
		setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutCancel, 1)
		p.fail()
		return
	}
	p.navigationID = id
}

// The generated extension vtables omit inherited slots. These slots include
// inherited members per WebView2.idl. Require a runtime with download controls.
func (p *edgePanel) blockDownloads(web *wv.ICoreWebView2) bool {
	ext := web.GetICoreWebView2_4()
	if ext == nil {
		return false
	}
	defer ext.Vtbl.CallRelease(unsafe.Pointer(ext))
	type webView4Vtbl struct {
		wv.ICoreWebView2Vtbl
		v2                                 [7]wv.ComProc
		v3                                 [5]wv.ComProc
		addFrame, removeFrame, addDownload wv.ComProc
	}
	table := (*webView4Vtbl)(unsafe.Pointer(ext.Vtbl))
	return listen(unsafe.Pointer(ext), table.addDownload, func(_ uintptr, args *wv.ICoreWebView2DownloadStartingEventArgs) {
		setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutCancel, 1)
		setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutHandled, 1)
	})
}

func (p *edgePanel) secure(web *wv.ICoreWebView2) bool {
	settings, err := web.GetSettings()
	if err != nil || settings == nil {
		return false
	}
	defer settings.Vtbl.CallRelease(unsafe.Pointer(settings))
	s := settings.Vtbl
	for _, disable := range []wv.ComProc{s.PutIsWebMessageEnabled, s.PutAreHostObjectsAllowed, s.PutAreDefaultScriptDialogsEnabled, s.PutAreDevToolsEnabled, s.PutAreDefaultContextMenusEnabled, s.PutIsStatusBarEnabled, s.PutIsBuiltInErrorPageEnabled} {
		if !setEdgeValue(unsafe.Pointer(settings), disable, 0) {
			return false
		}
	}
	c, v := unsafe.Pointer(p.controller), unsafe.Pointer(web)
	a, b := p.controller.Vtbl, web.Vtbl
	return p.blockDownloads(web) &&
		listen(c, a.AddGotFocus, func(_ uintptr, _ *wv.IUnknown) { p.focused = true }) &&
		listen(c, a.AddLostFocus, func(_ uintptr, _ *wv.IUnknown) { p.focused = false }) &&
		listen(c, a.AddMoveFocusRequested, func(_ uintptr, args *wv.ICoreWebView2MoveFocusRequestedEventArgs) {
			if p.state.Load() < edgeFailed {
				setEdgeFocus.Call(p.parent)
				setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutHandled, 1)
			}
		}) &&
		listen(v, b.AddNavigationStarting, p.navigationStarting) &&
		listen(v, b.AddFrameNavigationStarting, func(_ uintptr, args *wv.ICoreWebView2NavigationStartingEventArgs) {
			setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutCancel, 1)
		}) &&
		listen(v, b.AddNewWindowRequested, func(_ uintptr, args *wv.ICoreWebView2NewWindowRequestedEventArgs) {
			setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutHandled, 1)
		}) &&
		listen(v, b.AddPermissionRequested, func(_ uintptr, args *wv.ICoreWebView2PermissionRequestedEventArgs) {
			setEdgeValue(unsafe.Pointer(args), args.Vtbl.PutState, wv.COREWEBVIEW2_PERMISSION_STATE_DENY)
		}) &&
		listen(v, b.AddNavigationCompleted, p.navigationCompleted) &&
		listen(v, b.AddProcessFailed, func(_ uintptr, args *wv.ICoreWebView2ProcessFailedEventArgs) {
			kind, err := args.GetProcessFailedKind()
			if err != nil {
				p.fail()
				return
			}
			p.processFailed(kind, time.Now())
		})
}

func (p *edgePanel) navigationCompleted(_ uintptr, args *wv.ICoreWebView2NavigationCompletedEventArgs) {
	if p.state.Load() >= edgeFailed {
		return
	}
	id, err := args.GetNavigationId()
	if err != nil {
		p.fail()
		return
	}
	// Ignore blocked navigations and stale completions from a superseded load.
	if id != p.navigationID {
		return
	}
	success, err := args.GetIsSuccess()
	if err != nil {
		p.fail()
		return
	}
	if !success {
		status, err := args.GetWebErrorStatus()
		if err != nil || status != wv.COREWEBVIEW2_WEB_ERROR_STATUS_OPERATION_CANCELED {
			p.fail()
		}
		return
	}
	p.lastHang = time.Time{}
	if p.state.CompareAndSwap(edgeStarting, edgeReady) {
		p.timer.Stop()
	}
}

func (p *edgePanel) processFailed(kind wv.COREWEBVIEW2_PROCESS_FAILED_KIND, now time.Time) {
	switch kind {
	case wv.COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED, wv.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED:
		p.fail()
	case wv.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_UNRESPONSIVE:
		// WebView2 repeats this event about every 5s while a renderer is hung.
		if !p.lastHang.IsZero() && now.Sub(p.lastHang) <= 12*time.Second {
			p.fail()
		}
		p.lastHang = now
	}
}

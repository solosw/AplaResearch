package pages

import (
	"image"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	wv "github.com/wailsapp/go-webview2/pkg/webview2"
	"golang.org/x/sys/windows"
)

// Gio and the controller both use physical client pixels. The ARM64 ABI
// passes a 16-byte RECT by value in two registers. Windows x64 passes a pointer.
func setEdgeBounds(c *wv.ICoreWebView2Controller, r image.Rectangle) bool {
	rect := wv.RECT{Left: int32(r.Min.X), Top: int32(r.Min.Y), Right: int32(r.Max.X), Bottom: int32(r.Max.Y)}
	return putEdgeRect(c, rect)
}

var (
	edgeUser32     = windows.NewLazySystemDLL("user32.dll")
	setEdgeFocus   = edgeUser32.NewProc("SetFocus")
	edgeComctl     = windows.NewLazySystemDLL("comctl32.dll")
	setSubclass    = edgeComctl.NewProc("SetWindowSubclass")
	removeSubclass = edgeComctl.NewProc("RemoveWindowSubclass")
	nextSubclass   = edgeComctl.NewProc("DefSubclassProc")
	panelWindows   sync.Map // HWND -> *edgeWindow, each entry used only on its HWND's STA
	panelProc      uintptr
)

var initEdge = sync.OnceFunc(func() {
	panelProc = windows.NewCallback(edgeWindowProc)
	registerEdgeHandlers()
})

// The apartment outlives every page, including a closed page whose creation
// callback is still pending. Its lifetime ends only at WM_NCDESTROY.
type edgeWindow struct {
	panels  map[*edgePanel]struct{}
	pending int
	closing bool
}

func (p *edgePanel) watchWindow() bool {
	value, ok := panelWindows.Load(p.parent)
	if !ok {
		if setSubclass.Find() != nil || removeSubclass.Find() != nil || nextSubclass.Find() != nil {
			return false
		}
		// Both S_OK and S_FALSE add a reference to this thread's apartment.
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
			return false
		}
		if installed, _, _ := setSubclass.Call(p.parent, panelProc, 1, 0); installed == 0 {
			windows.CoUninitialize()
			return false
		}
		value = &edgeWindow{panels: make(map[*edgePanel]struct{})}
		panelWindows.Store(p.parent, value)
	}
	s := value.(*edgeWindow)
	if s.closing {
		return false
	}
	p.sta = s
	s.panels[p] = struct{}{}
	return true
}

func (s *edgeWindow) closePanels() {
	s.closing = true
	// Already on the native thread. Run would wait for this same thread.
	for p := range s.panels {
		p.destroy()
	}
}

func edgeWindowProc(hwnd, msg, w, l, id, data uintptr) uintptr {
	const wmMove = 3
	const wmDPIChanged = 0x02e0
	const wmDestroy = 2
	const wmNCDestroy = 0x82
	if value, ok := panelWindows.Load(hwnd); ok {
		s := value.(*edgeWindow)
		switch msg {
		case wmDestroy:
			s.closePanels()
		case wmNCDestroy:
			s.closePanels()
			removeSubclass.Call(hwnd, panelProc, id)
			panelWindows.Delete(hwnd)
			// Don't pump or wait for COM here. On shutdown with an outstanding
			// creation Gio retires its locked OS thread, which must never be reused
			// for another STA. The loader still owns COM refs around our callback.
			if s.pending == 0 {
				windows.CoUninitialize()
			}
		case wmMove, wmDPIChanged:
			for p := range s.panels {
				if c := p.controller; c != nil {
					c.NotifyParentWindowPositionChanged()
				}
			}
		}
	}
	result, _, _ := nextSubclass.Call(hwnd, msg, w, l)
	return result
}

func (p *edgePanel) restoreFocus() {
	if p.focused {
		p.focused = false
		setEdgeFocus.Call(p.parent)
	}
}

// Keep this separate from the generated PutBounds, which assumes amd64.
func putEdgeRect(c *wv.ICoreWebView2Controller, r wv.RECT) bool {
	var hr uintptr
	if runtime.GOARCH == "arm64" {
		pair := *(*[2]uintptr)(unsafe.Pointer(&r))
		hr, _, _ = c.Vtbl.PutBounds.Call(uintptr(unsafe.Pointer(c)), pair[0], pair[1])
	} else {
		hr, _, _ = c.Vtbl.PutBounds.Call(uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(&r)))
	}
	return int32(hr) >= 0
}

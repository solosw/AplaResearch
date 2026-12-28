package pages

import (
	"path/filepath"
	"syscall"
	"unsafe"

	"gioui.org/app"
	"github.com/wailsapp/go-webview2/pkg/combridge"
	"golang.org/x/sys/windows"
)

var (
	dropOLE          = windows.NewLazySystemDLL("ole32.dll")
	oleInitialize    = dropOLE.NewProc("OleInitialize")
	oleUninitialize  = dropOLE.NewProc("OleUninitialize")
	registerDragDrop = dropOLE.NewProc("RegisterDragDrop")
	revokeDragDrop   = dropOLE.NewProc("RevokeDragDrop")
	releaseMedium    = dropOLE.NewProc("ReleaseStgMedium")
	dropClientPoint  = edgeUser32.NewProc("ScreenToClient")
	dragQueryFile    = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
)

// Gio sends a zero HWND before DestroyEvent. Pair OLE calls on its STA,
// registering only the parent HWND so WebView2 keeps its own drop targets.
type nativeDrop struct {
	host   *app.Window
	target *shellDrop
}

func (n *nativeDrop) event(host *app.Window, e app.ViewEvent, emit func(phase string, x, y int, paths []string)) {
	win, _ := e.(app.Win32ViewEvent)
	if n.target != nil && n.target.hwnd == win.HWND {
		return
	}
	n.close()
	if win.HWND == 0 || unsafe.Sizeof(uintptr(0)) != 8 {
		return
	}
	host.Run(func() {
		hr, _, _ := oleInitialize.Call(0)
		if int32(hr) < 0 {
			return
		}
		target := &shellDrop{hwnd: win.HWND, emit: emit}
		obj := combridge.New(shellDropRef{target})
		defer obj.Close() // RegisterDragDrop owns a reference until RevokeDragDrop.
		hr, _, _ = registerDragDrop.Call(win.HWND, obj.Ref())
		if int32(hr) < 0 {
			oleUninitialize.Call()
			return
		}
		n.host, n.target = host, target
	})
}

func (n *nativeDrop) close() {
	if t := n.target; t != nil {
		n.host.Run(func() {
			t.end("cancel")
			t.emit = nil
			revokeDragDrop.Call(t.hwnd)
			oleUninitialize.Call()
		})
		n.host, n.target = nil, nil
	}
}

type shellDrop struct {
	hwnd   uintptr
	emit   func(string, int, int, []string)
	active bool
}

type shellDropRef struct{ *shellDrop }

// IDropTarget receives POINTL by value in one 64-bit register on both
// Windows targets. Only accept a copy effect, never tell Explorer to move.
func init() {
	combridge.RegisterVTable[combridge.IUnknown, shellDropRef]("{00000122-0000-0000-C000-000000000046}",
		func(this uintptr, data *shellDataObject, keys, point uintptr, effect *uint32) uintptr {
			t := combridge.Resolve[shellDropRef](this)
			t.end("cancel")
			if data != nil && *effect&1 != 0 && data.hasFiles() {
				t.send("enter", point, effect, nil)
			} else {
				*effect = 0
			}
			return 0
		},
		func(this, keys, point uintptr, effect *uint32) uintptr {
			t := combridge.Resolve[shellDropRef](this)
			t.send("over", point, effect, nil)
			return 0
		},
		func(this uintptr) uintptr {
			combridge.Resolve[shellDropRef](this).end("leave")
			return 0
		},
		func(this uintptr, data *shellDataObject, keys, point uintptr, effect *uint32) uintptr {
			t := combridge.Resolve[shellDropRef](this)
			var paths []string
			if t.active && data != nil && *effect&1 != 0 {
				paths = data.files()
			}
			if len(paths) == 0 {
				*effect = 0
				t.end("cancel")
			} else {
				t.send("drop", point, effect, paths)
			}
			return 0
		},
	)
}

func (t *shellDrop) end(phase string) {
	if t.active {
		t.active = false
		t.emit(phase, 0, 0, nil)
	}
}

func (t *shellDrop) send(phase string, point uintptr, effect *uint32, paths []string) {
	*effect &= 1
	if t.emit == nil || phase != "enter" && !t.active {
		*effect = 0
		return
	}
	p := [2]int32{int32(point), int32(point >> 32)}
	if ok, _, _ := dropClientPoint.Call(t.hwnd, uintptr(unsafe.Pointer(&p))); ok == 0 {
		*effect = 0
		t.end("cancel")
		return
	}
	t.active = phase != "drop"
	t.emit(phase, int(p[0]), int(p[1]), paths)
}

// IDataObject, FORMATETC and STGMEDIUM as defined by objidl.h.
type shellDataObject struct {
	vtbl *struct {
		combridge.IUnknownVtbl
		getData, getDataHere, queryGetData uintptr
	}
}

type shellFormat struct {
	format uint16
	device uintptr
	aspect uint32
	index  int32
	medium uint32
}

func fileDropFormat() shellFormat {
	return shellFormat{format: 15, aspect: 1, index: -1, medium: 1} // CF_HDROP, DVASPECT_CONTENT, TYMED_HGLOBAL
}

func (d *shellDataObject) hasFiles() bool {
	format := fileDropFormat()
	hr, _, _ := syscall.SyscallN(d.vtbl.queryGetData, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&format)))
	return hr == 0
}

func (d *shellDataObject) files() []string {
	format := fileDropFormat()
	var medium struct {
		typeID uint32
		handle uintptr
		owner  uintptr
	}
	hr, _, _ := syscall.SyscallN(d.vtbl.getData, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&format)), uintptr(unsafe.Pointer(&medium)))
	if hr != 0 {
		return nil
	}
	defer func() { releaseMedium.Call(uintptr(unsafe.Pointer(&medium))) }()
	if medium.typeID != format.medium || medium.handle == 0 {
		return nil
	}
	return shellDropPaths(medium.handle)
}

func shellDropPaths(handle uintptr) []string {
	count, _, _ := dragQueryFile.Call(handle, 0xffffffff, 0, 0)
	if count == 0 || count > 64 {
		return nil
	}
	paths := make([]string, count)
	for i := range paths {
		size, _, _ := dragQueryFile.Call(handle, uintptr(i), 0, 0)
		if size == 0 || size >= 32768 {
			return nil
		}
		buf := make([]uint16, size+1)
		n, _, _ := dragQueryFile.Call(handle, uintptr(i), uintptr(unsafe.Pointer(&buf[0])), size+1)
		if n != size {
			return nil
		}
		paths[i] = windows.UTF16ToString(buf)
		if !filepath.IsAbs(paths[i]) {
			return nil
		}
	}
	return paths
}

package pages

import (
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"gioui.org/app"
	"golang.org/x/sys/windows"
)

var (
	dropOLE          = windows.NewLazySystemDLL("ole32.dll")
	oleInitialize    = dropOLE.NewProc("OleInitialize")
	oleUninitialize  = dropOLE.NewProc("OleUninitialize")
	registerDragDrop = dropOLE.NewProc("RegisterDragDrop")
	revokeDragDrop   = dropOLE.NewProc("RevokeDragDrop")
	releaseMedium    = dropOLE.NewProc("ReleaseStgMedium")
	dropClientPoint  = windows.NewLazySystemDLL("user32.dll").NewProc("ScreenToClient")
	dragQueryFile    = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
)

// Gio sends a zero HWND before DestroyEvent. Register and revoke on its STA.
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
		ref := target.newRef()
		hr, _, _ = registerDragDrop.Call(win.HWND, uintptr(unsafe.Pointer(ref)))
		ref.release() // Successful registration holds its own reference until RevokeDragDrop.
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
			t.detach()
			revokeDragDrop.Call(t.hwnd)
			oleUninitialize.Call()
		})
		n.host, n.target = nil, nil
	}
}

type shellDrop struct {
	pin    runtime.Pinner
	hwnd   uintptr
	emit   func(string, int, int, []string)
	active bool
}

// OLE may retain IDropTarget after the window closes. Pin only the COM header
// and keep the Go callback in the registry until the last Release.
type shellDropRef struct {
	vtbl *[7]uintptr
	refs atomic.Uint32
}

var shellDrops sync.Map // *shellDropRef -> *shellDrop

// IDropTarget receives POINTL by value in one register on amd64 and arm64.
var shellDropVtbl = [7]uintptr{
	windows.NewCallback((*shellDropRef).queryInterface),
	windows.NewCallback((*shellDropRef).addRef),
	windows.NewCallback((*shellDropRef).release),
	windows.NewCallback((*shellDropRef).dragEnter),
	windows.NewCallback((*shellDropRef).dragOver),
	windows.NewCallback((*shellDropRef).dragLeave),
	windows.NewCallback((*shellDropRef).drop),
}

func (t *shellDrop) newRef() *shellDropRef {
	r := &shellDropRef{vtbl: &shellDropVtbl}
	r.refs.Store(1)
	t.pin.Pin(r)
	shellDrops.Store(r, t)
	return r
}

func (r *shellDropRef) target() *shellDrop {
	t, _ := shellDrops.Load(r)
	return t.(*shellDrop)
}

func (r *shellDropRef) queryInterface(iid *windows.GUID, out **shellDropRef) uintptr {
	if out == nil {
		return uintptr(windows.E_POINTER)
	}
	*out = nil
	if iid == nil {
		return uintptr(windows.E_POINTER)
	}
	// IID_IUnknown and IID_IDropTarget share the same interface pointer.
	switch *iid {
	case windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}},
		windows.GUID{Data1: 0x122, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}:
		r.addRef()
		*out = r
		return 0
	}
	return uintptr(windows.E_NOINTERFACE)
}

func (r *shellDropRef) addRef() uintptr {
	return uintptr(r.refs.Add(1))
}

func (r *shellDropRef) release() uintptr {
	remaining := r.refs.Add(^uint32(0))
	if remaining == 0 {
		t, _ := shellDrops.LoadAndDelete(r)
		t.(*shellDrop).pin.Unpin()
	}
	return uintptr(remaining)
}

// Never advertise a move to Explorer.
const dropEffectCopy = 1

func (r *shellDropRef) dragEnter(data *shellDataObject, keys, point uintptr, effect *uint32) uintptr {
	t := r.target()
	t.end("cancel")
	if effect == nil {
		return uintptr(windows.E_POINTER)
	}
	if t.emit != nil && data != nil && *effect&dropEffectCopy != 0 && data.hasFiles() {
		t.send("enter", point, effect, nil)
	} else {
		*effect = 0
	}
	return 0
}

func (r *shellDropRef) dragOver(keys, point uintptr, effect *uint32) uintptr {
	if effect == nil {
		return uintptr(windows.E_POINTER)
	}
	r.target().send("over", point, effect, nil)
	return 0
}

func (r *shellDropRef) dragLeave() uintptr {
	r.target().end("leave")
	return 0
}

func (r *shellDropRef) drop(data *shellDataObject, keys, point uintptr, effect *uint32) uintptr {
	t := r.target()
	if effect == nil {
		t.end("cancel")
		return uintptr(windows.E_POINTER)
	}
	var paths []string
	if t.active && data != nil && *effect&dropEffectCopy != 0 {
		paths = data.files()
	}
	if len(paths) == 0 {
		*effect = 0
		t.end("cancel")
	} else {
		t.send("drop", point, effect, paths)
	}
	return 0
}

func (t *shellDrop) detach() {
	t.end("cancel")
	t.emit = nil
}

func (t *shellDrop) end(phase string) {
	if t.active {
		t.active = false
		t.emit(phase, 0, 0, nil)
	}
}

func (t *shellDrop) send(phase string, point uintptr, effect *uint32, paths []string) {
	*effect &= dropEffectCopy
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
	vtbl *shellDataVtbl
}

type shellDataVtbl struct {
	unknown                            [3]uintptr // IUnknown
	getData, getDataHere, queryGetData uintptr
}

type shellMedium struct {
	typeID uint32
	handle uintptr
	owner  uintptr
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
	var medium shellMedium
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

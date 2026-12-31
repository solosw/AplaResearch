//go:build windows && (amd64 || arm64)

package pages

import (
	"runtime"
	"slices"
	"syscall"
	"testing"
	"unicode/utf16"
	"unsafe"

	"gioui.org/app"
	"golang.org/x/sys/windows"
)

func TestNativeDropWindowLifecycle(t *testing.T) {
	// With no driver yet, Window.Run executes on this thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("DestroyWindow").Call(hwnd)
	var host app.Window
	var n nativeDrop
	defer n.close()
	emit := func(string, int, int, []string) {}
	view := app.Win32ViewEvent{HWND: hwnd}
	n.event(&host, view, emit)
	first := n.target
	if first == nil {
		t.Fatal("failed to register drop target")
	}
	n.event(&host, view, emit)
	if n.target != first {
		t.Fatal("duplicate view event replaced drop target")
	}
	n.event(&host, app.Win32ViewEvent{}, emit)
	if n.target != nil || first.emit != nil {
		t.Fatal("expired view retained drop callback")
	}
	n.event(&host, view, emit)
	if n.target == nil || n.target == first {
		t.Fatal("could not register a fresh target on the same HWND")
	}
}

func TestShellDropCOMReferences(t *testing.T) {
	ref := new(shellDrop).newRef()
	for _, id := range []string{"{00000000-0000-0000-C000-000000000046}", "{00000122-0000-0000-C000-000000000046}"} {
		iid, err := windows.GUIDFromString(id)
		if err != nil {
			t.Fatal(err)
		}
		var out *shellDropRef
		hr, _, _ := syscall.SyscallN(ref.vtbl[0], uintptr(unsafe.Pointer(ref)), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&out)))
		if hr != 0 || out != ref || out.release() != 1 {
			t.Fatalf("QueryInterface(%s) = %#x, %p", id, hr, out)
		}
	}
	out := ref
	if hr := ref.queryInterface(&windows.GUID{}, &out); hr != uintptr(windows.E_NOINTERFACE) || out != nil {
		t.Fatalf("unknown IID returned %#x, %p", hr, out)
	}
	n, _, _ := syscall.SyscallN(ref.vtbl[1], uintptr(unsafe.Pointer(ref)))
	if n != 2 || ref.release() != 1 {
		t.Fatal("unbalanced registration reference")
	}
	runtime.GC()
	n, _, _ = syscall.SyscallN(ref.vtbl[2], uintptr(unsafe.Pointer(ref)))
	if _, ok := shellDrops.Load(ref); n != 0 || ok {
		t.Fatal("final Release retained the target")
	}
}

func TestShellDropCOMDelivery(t *testing.T) {
	const path = "C:\\插件\\工具.zip"
	data := &shellDataObject{vtbl: &shellDataVtbl{
		queryGetData: windows.NewCallback(func(_ uintptr, f *shellFormat) uintptr {
			if *f != fileDropFormat() {
				return uintptr(windows.E_FAIL)
			}
			return 0
		}),
		getData: windows.NewCallback(func(_ uintptr, f *shellFormat, m *shellMedium) uintptr {
			// DROPFILES with fWide set. ReleaseStgMedium takes ownership of the allocation.
			buf := append([]uint16{20, 0, 0, 0, 0, 0, 0, 0, 1, 0}, utf16.Encode([]rune(path+"\x00\x00"))...)
			size := uintptr(2 * len(buf))
			h, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalAlloc").Call(0, size)
			if h == 0 {
				return uintptr(windows.E_OUTOFMEMORY)
			}
			windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory").Call(h, uintptr(unsafe.Pointer(&buf[0])), size)
			*m = shellMedium{typeID: f.medium, handle: h}
			return 0
		}),
	}}
	var phases, paths []string
	target := &shellDrop{hwnd: uintptr(windows.GetDesktopWindow()), emit: func(phase string, x, y int, files []string) {
		phases = append(phases, phase)
		paths = append(paths, files...)
	}}
	ref := target.newRef()
	defer ref.release()
	invoke := func(slot int, allowed, want uint32) {
		t.Helper()
		effect := allowed
		hr, _, _ := syscall.SyscallN(ref.vtbl[slot], uintptr(unsafe.Pointer(ref)), uintptr(unsafe.Pointer(data)), 0, 0, uintptr(unsafe.Pointer(&effect)))
		if hr != 0 || effect != want {
			t.Fatalf("slot %d returned %#x, effect %d, want %d", slot, hr, effect, want)
		}
	}
	invoke(3, 2, 0) // move only
	invoke(3, 3, 1)
	effect := uint32(3)
	syscall.SyscallN(ref.vtbl[4], uintptr(unsafe.Pointer(ref)), 0, 0, uintptr(unsafe.Pointer(&effect)))
	if effect != 1 {
		t.Fatalf("DragOver effect = %d", effect)
	}
	invoke(6, 3, 1)
	invoke(3, 1, 1)
	syscall.SyscallN(ref.vtbl[5], uintptr(unsafe.Pointer(ref)))
	invoke(6, 1, 0)
	invoke(3, 1, 1)
	target.detach()
	invoke(3, 1, 0)
	invoke(6, 1, 0)
	if !slices.Equal(phases, []string{"enter", "over", "drop", "enter", "leave", "enter", "cancel"}) || !slices.Equal(paths, []string{path}) {
		t.Fatalf("phases %v, paths %q", phases, paths)
	}
}

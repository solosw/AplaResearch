//go:build darwin && !ios && cgo

package pages

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdint.h>
#include <stdlib.h>
uintptr_t aplaVueNew(const char *url);
void aplaVueShow(uintptr_t page, uintptr_t parent, int x, int y, int width, int height);
void aplaVueClose(uintptr_t page);
*/
import "C"

import (
	"image"
	"unsafe"

	"gioui.org/app"
	"gioui.org/layout"
)

type vuePlacement struct {
	bounds   image.Rectangle
	viewport image.Point
	scale    float32
}

// Owned by the Gio event loop. The native object lives on the AppKit queue.
type vueView struct {
	placement vuePlacement
	parent    uintptr
	page      C.uintptr_t
	url       string
}

func (*vueView) failure() string { return "" }

func (v *vueView) event(_ *app.Window, e app.ViewEvent) {
	view, _ := e.(app.AppKitViewEvent)
	if v.parent != view.View {
		v.close()
		v.parent = view.View
	}
}

func (v *vueView) available() bool { return v.parent != 0 }

// AppKit converts backing pixels to points and flips Y against the parent.
// Resizing or switching displays can therefore move an unchanged rectangle.
func (v *vueView) place(g layout.Context, address string, bounds image.Rectangle) {
	if bounds.Empty() {
		v.show("", image.Rectangle{})
		return
	}
	next := vuePlacement{bounds: bounds, viewport: g.Constraints.Max, scale: g.Metric.PxPerDp}
	if v.url == address && v.placement == next {
		return
	}
	v.show(address, bounds)
	if v.page != 0 {
		v.placement = next
	}
}

func (v *vueView) show(address string, bounds image.Rectangle) {
	if !v.available() {
		return
	}
	if address == "" || bounds.Empty() {
		if v.page != 0 && !v.placement.bounds.Empty() {
			v.placement = vuePlacement{}
			C.aplaVueShow(v.page, 0, 0, 0, 0, 0)
		}
		return
	}
	if v.url != address {
		v.close()
		if !localPage(address) {
			return
		}
		text := C.CString(address)
		v.page = C.aplaVueNew(text)
		C.free(unsafe.Pointer(text))
		v.url = address
	}
	C.aplaVueShow(v.page, C.uintptr_t(v.parent), C.int(bounds.Min.X), C.int(bounds.Min.Y), C.int(bounds.Dx()), C.int(bounds.Dy()))
}

func (v *vueView) close() {
	if v.page != 0 {
		C.aplaVueClose(v.page)
		v.page = 0
		v.url = ""
		v.placement = vuePlacement{}
	}
}

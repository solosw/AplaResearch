//go:build darwin && !ios && cgo

package pages

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit
#include <stdint.h>
void aplaDropAttach(uintptr_t parent, uint64_t token);
void aplaDropDetach(uintptr_t parent);
*/
import "C"

import (
	"sync"
	"sync/atomic"
	"unsafe"

	"gioui.org/app"
)

// Tokens prevent queued callbacks from reaching a replacement window even
// when AppKit reuses a view address.
type nativeDrop struct {
	parent uintptr
	token  uint64
}

var dropSerial atomic.Uint64
var dropCallbacks sync.Map

func (n *nativeDrop) event(_ *app.Window, e app.ViewEvent, emit func(string, int, int, []string)) {
	view, _ := e.(app.AppKitViewEvent)
	if view.View == n.parent {
		return
	}
	n.close()
	if view.View != 0 {
		n.parent, n.token = view.View, dropSerial.Add(1)
		dropCallbacks.Store(n.token, emit)
		C.aplaDropAttach(C.uintptr_t(n.parent), C.uint64_t(n.token))
	}
}

func (n *nativeDrop) close() {
	if n.parent != 0 {
		dropCallbacks.Delete(n.token)
		C.aplaDropDetach(C.uintptr_t(n.parent))
		*n = nativeDrop{}
	}
}

//export aplaDropEmit
func aplaDropEmit(token C.uint64_t, phase *C.char, x, y C.int, names **C.char, count C.int) {
	cb, ok := dropCallbacks.Load(uint64(token))
	if !ok {
		return
	}
	var paths []string
	for _, name := range unsafe.Slice(names, int(count)) {
		paths = append(paths, C.GoString(name))
	}
	cb.(func(string, int, int, []string))(C.GoString(phase), int(x), int(y), paths)
}

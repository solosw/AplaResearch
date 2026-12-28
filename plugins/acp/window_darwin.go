//go:build darwin && !ios && cgo

package main

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdlib.h>
void acpRunWindow(const char *address);
void acpCloseWindow(void);
*/
import "C"

import (
	"errors"
	"net/url"
	"unsafe"
)

const nativeWindow = true

func closeWindow() { C.acpCloseWindow() }

// The window process calls this on its locked main thread.
func showWindow(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || len(u.Path) < 2 {
		return errors.New("无效的本地对话页面地址")
	}
	text := C.CString(address)
	defer C.free(unsafe.Pointer(text))
	C.acpRunWindow(text)
	return nil
}

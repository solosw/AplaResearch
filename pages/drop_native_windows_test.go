package pages

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestShellDropPaths(t *testing.T) {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	copyBytes := windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")
	one := []string{`C:\项目\新 文件.go`, `D:\folder`}
	for _, tc := range []struct {
		paths []string
		valid bool
	}{
		{one, true},
		{slices.Repeat(one, 32), true},
		{append(slices.Repeat(one, 32), one[0]), false},
		{[]string{one[0], "relative.txt"}, false},
	} {
		// DROPFILES header with fWide set, then a double-NUL terminated list.
		data := []uint16{20, 0, 0, 0, 0, 0, 0, 0, 1, 0}
		data = append(data, utf16.Encode([]rune(strings.Join(tc.paths, "\x00")+"\x00\x00"))...)
		size := uintptr(2 * len(data))
		handle, _, err := kernel.NewProc("GlobalAlloc").Call(0, size)
		if handle == 0 {
			t.Fatal(err)
		}
		copyBytes.Call(handle, uintptr(unsafe.Pointer(&data[0])), size)
		got := shellDropPaths(handle)
		kernel.NewProc("GlobalFree").Call(handle)
		if tc.valid && !slices.Equal(got, tc.paths) || !tc.valid && got != nil {
			t.Fatalf("drop of %d paths returned %q", len(tc.paths), got)
		}
	}
}

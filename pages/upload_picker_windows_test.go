package pages

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"
)

func TestUploadPickerWindows(t *testing.T) {
	if size := unsafe.Sizeof(uploadOpenFileName{}); unsafe.Sizeof(uintptr(0)) == 8 && size != 152 {
		t.Fatalf("OPENFILENAMEW size=%d", size)
	}
	for _, tc := range []struct {
		data string
		want []string
	}{
		{"C:\\项目\\单个 文件.zip\x00\x00", []string{"C:\\项目\\单个 文件.zip"}},
		{"C:\\项目\x00a.txt\x00b c.png\x00\x00", []string{"C:\\项目\\a.txt", "C:\\项目\\b c.png"}},
		{"C:\\项目\x00..\\a.txt\x00\x00", nil},
		{"C:\\项目\x00" + strings.Repeat("a.txt\x00", 65) + "\x00", nil},
	} {
		paths, err := uploadSelection(utf16.Encode([]rune(tc.data)))
		if (err != nil) != (tc.want == nil) || !slices.Equal(paths, tc.want) {
			t.Errorf("input %q: got %q, %v", tc.data, paths, err)
		}
	}
}

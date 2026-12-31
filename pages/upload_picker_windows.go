package pages

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OPENFILENAMEW, including the fields added in Windows 2000.
type uploadOpenFileName struct {
	size                                     uint32
	owner, instance                          uintptr
	filter, customFilter                     *uint16
	maxCustomFilter, filterIndex             uint32
	file                                     *uint16
	maxFile                                  uint32
	fileTitle                                *uint16
	maxFileTitle                             uint32
	initialDir, title                        *uint16
	flags                                    uint32
	fileOffset, fileExtension                uint16
	defaultExt                               *uint16
	customData, hook, templateName, reserved uintptr
	reservedWord, flagsEx                    uint32
}

func nativeUploadFiles(ctx context.Context) ([]string, error) {
	const (
		hideReadOnly       = 0x4
		noChangeDir        = 0x8
		allowMultiSelect   = 0x200
		pathMustExist      = 0x800
		fileMustExist      = 0x1000
		explorer           = 0x80000
		noDereferenceLinks = 0x100000
	)
	dialog := windows.NewLazySystemDLL("comdlg32.dll")
	// CommDlgExtendedError is thread-local. Explorer style uses an STA.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := oleInitialize.Call(0)
	if int32(hr) >= 0 {
		defer oleUninitialize.Call()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	buf := make([]uint16, 65536)
	title, _ := windows.UTF16PtrFromString("选择要上传的文件")
	ofn := uploadOpenFileName{
		file: &buf[0], maxFile: uint32(len(buf)), title: title,
		flags: hideReadOnly | noChangeDir | allowMultiSelect | pathMustExist | fileMustExist | explorer | noDereferenceLinks,
	}
	ofn.size = uint32(unsafe.Sizeof(ofn))
	ok, _, _ := dialog.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&ofn)))
	if ok == 0 {
		code, _, _ := dialog.NewProc("CommDlgExtendedError").Call()
		if code == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("选择文件失败 (0x%x)", code)
	}
	return uploadSelection(buf)
}

// Explorer returns either one full path or a directory followed by base names.
func uploadSelection(buf []uint16) ([]string, error) {
	n := slices.Index(buf, 0)
	if n < 1 {
		return nil, windows.ERROR_INVALID_NAME
	}
	first := windows.UTF16ToString(buf[:n])
	if !filepath.IsAbs(first) {
		return nil, windows.ERROR_INVALID_NAME
	}
	buf = buf[n+1:]
	if len(buf) == 0 || buf[0] == 0 {
		return []string{first}, nil
	}
	var paths []string
	for len(buf) > 0 && buf[0] != 0 {
		n := slices.Index(buf, 0)
		if n < 0 {
			return nil, windows.ERROR_INVALID_NAME
		}
		name := windows.UTF16ToString(buf[:n])
		if filepath.Base(name) != name || !filepath.IsLocal(name) || name == "." {
			return nil, windows.ERROR_INVALID_NAME
		}
		if len(paths) == uploadPickerLimit {
			return nil, errUploadSelectionLimit
		}
		paths = append(paths, filepath.Join(first, name))
		buf = buf[n+1:]
	}
	return paths, nil
}

package main

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const readFlags = os.O_RDONLY

func safeEntry(info os.FileInfo) bool {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (info.IsDir() || info.Mode().IsRegular())
}

func safeOpened(f *os.File, info os.FileInfo) bool {
	var file windows.ByHandleFileInformation
	return safeEntry(info) && windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &file) == nil && file.NumberOfLinks == 1
}

func lockFile(f *os.File) error {
	// Lock beyond the text range so ordinary readers remain unaffected.
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{Offset: maxText + 4})
}

// FileRenameInformation with ReplaceIfExists=false keeps the no-clobber
// guarantee even if the destination appears after the initial Lstat.
func renameExclusive(src *os.File, name string, dst *os.File, to string) error {
	from, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return err
	}
	attr := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(src.Fd()), ObjectName: from, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attr.Length = uint32(unsafe.Sizeof(attr))
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.DELETE|windows.FILE_READ_ATTRIBUTES, &attr, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_OPEN, windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 && info.NumberOfLinks != 1 {
		return os.ErrInvalid
	}
	var target struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [256]uint16
	}
	encoded, err := windows.UTF16FromString(to)
	if err != nil || len(encoded) > len(target.FileName) {
		return os.ErrInvalid
	}
	target.RootDirectory = windows.Handle(dst.Fd())
	target.FileNameLength = uint32((len(encoded) - 1) * 2)
	copy(target.FileName[:], encoded)
	err = windows.NtSetInformationFile(h, &status, (*byte)(unsafe.Pointer(&target)), uint32(unsafe.Sizeof(target)), windows.FileRenameInformation)
	if err == windows.STATUS_OBJECT_NAME_COLLISION {
		return os.ErrExist
	}
	return err
}

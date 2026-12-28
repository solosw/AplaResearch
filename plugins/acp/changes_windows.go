package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const changeReadFlags = os.O_RDONLY

func changeEntry(info os.FileInfo) bool {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (info.IsDir() || info.Mode().IsRegular())
}

func changeOpened(f *os.File, info os.FileInfo) bool {
	var file windows.ByHandleFileInformation
	return changeEntry(info) && windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &file) == nil && file.NumberOfLinks == 1
}

// No cross-platform fallback to an overwrite-capable rename.
func changeIdentity(os.FileInfo) string                         { return "" }
func changeFileStamp(*os.File, os.FileInfo, string) changeStamp { return changeStamp{} }
func applyChangeUndo(string, changeFile, string, string, string, bool) error {
	return errChangeConflict
}

package workdocument

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

const readFlags = os.O_RDONLY

func regular(info os.FileInfo) bool {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (info.IsDir() || info.Mode().IsRegular())
}

func safeHandle(f *os.File, info os.FileInfo) bool {
	var file windows.ByHandleFileInformation
	return info.IsDir() || windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &file) == nil && file.NumberOfLinks == 1
}

func markRemote(name string) error {
	return os.WriteFile(name+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0600)
}

func launchURL(address string) error { return launch(address) }

func launch(name string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

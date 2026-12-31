package pages

import (
	"os"
	"syscall"
)

const uploadReadFlags = os.O_RDONLY

func fileLink(info os.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

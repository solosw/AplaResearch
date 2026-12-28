package main

import (
	"errors"
	"os"
	"syscall"
)

// Windows reads verify the opened handle, link count, identity, size and mtime.
func clientSameChangeTime(a, b os.FileInfo) bool {
	return a.Sys().(*syscall.Win32FileAttributeData).CreationTime == b.Sys().(*syscall.Win32FileAttributeData).CreationTime
}

func commitClientText(*os.Root, string, *os.File, os.FileInfo, string, string) error {
	return errors.New("当前平台不支持 ACP 写入文件")
}

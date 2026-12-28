package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func clientSameChangeTime(a, b os.FileInfo) bool {
	return a.Sys().(*syscall.Stat_t).Ctimespec == b.Sys().(*syscall.Stat_t).Ctimespec
}

func clientRename(fd int, from, to string, exchange bool) error {
	flags := uint32(unix.RENAME_EXCL)
	if exchange {
		flags = unix.RENAME_SWAP
	}
	return unix.RenameatxNp(fd, from, fd, to, flags)
}

//go:build darwin || linux

package workdocument

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const readFlags = os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func regular(info os.FileInfo) bool {
	return info.IsDir() || info.Mode().IsRegular() && info.Mode().Perm()&0111 == 0 && info.Sys().(*syscall.Stat_t).Nlink == 1
}

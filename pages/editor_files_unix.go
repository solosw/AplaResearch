//go:build darwin || linux

package pages

import (
	"os"

	"golang.org/x/sys/unix"
)

const uploadReadFlags = os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func fileLink(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }

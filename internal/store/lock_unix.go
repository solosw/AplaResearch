//go:build !windows

package store

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockFile(f *os.File, exclusive, try bool) error {
	flags := unix.LOCK_SH
	if exclusive {
		flags = unix.LOCK_EX
	}
	if try {
		flags |= unix.LOCK_NB
	}
	for {
		err := unix.Flock(int(f.Fd()), flags)
		if err == unix.EINTR {
			continue
		}
		if try && err == unix.EWOULDBLOCK {
			return ErrRunning
		}
		return err
	}
}

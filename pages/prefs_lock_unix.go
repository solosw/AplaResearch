//go:build !windows

package pages

import (
	"os"

	"golang.org/x/sys/unix"
)

func tryPrefsLock(dir *os.Root) (*os.File, error) {
	// Serialize the read, merge and save across desktop windows.
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if err == unix.EWOULDBLOCK {
			return nil, errPrefsBusy
		}
		return nil, err
	}
	return f, nil
}

package workerlock

import (
	"os"

	"golang.org/x/sys/windows"
)

func LockFile(f *os.File, exclusive, try bool) error {
	var flags uint32
	if exclusive {
		flags = windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	if try {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
	if try && err == windows.ERROR_LOCK_VIOLATION {
		return ErrRunning
	}
	return err
}

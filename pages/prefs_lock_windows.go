package pages

import (
	"os"

	"golang.org/x/sys/windows"
)

func tryPrefsLock(dir *os.Root) (*os.File, error) {
	// Keep the preferences merge lock separate from SQLite byte-range locks.
	f, err := dir.OpenFile(".desktop.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	if err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped)); err != nil {
		f.Close()
		if err == windows.ERROR_LOCK_VIOLATION {
			return nil, errPrefsBusy
		}
		return nil, err
	}
	return f, nil
}

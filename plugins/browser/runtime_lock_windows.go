package main

import (
	"os"
	"syscall"
	"unsafe"
)

var runtimeLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

func tryRuntimeLock(f *os.File) (bool, error) {
	const exclusive, failImmediately = 2, 1
	var offset syscall.Overlapped
	ok, _, err := runtimeLockFileEx.Call(f.Fd(), exclusive|failImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	if ok != 0 {
		return true, nil
	}
	if err == syscall.Errno(33) { // ERROR_LOCK_VIOLATION
		return false, nil
	}
	return false, err
}

//go:build darwin || linux

package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const readFlags = os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func safeEntry(info os.FileInfo) bool {
	return info.IsDir() || info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink == 1
}

func safeOpened(_ *os.File, info os.FileInfo) bool { return safeEntry(info) }

func lockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

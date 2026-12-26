//go:build !windows

package state

import (
	"os"
	"syscall"
)

func singleLink(_ string, info os.FileInfo) (bool, error) {
	return info.Sys().(*syscall.Stat_t).Nlink == 1, nil
}

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func renameExclusive(src *os.File, name string, dst *os.File, to string) error {
	return unix.Renameat2(int(src.Fd()), name, int(dst.Fd()), to, unix.RENAME_NOREPLACE)
}

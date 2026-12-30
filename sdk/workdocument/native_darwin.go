package workdocument

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func safeHandle(f *os.File, _ os.FileInfo) bool {
	// Finder aliases can be regular files with arbitrary extensions.
	var buf [32]byte
	n, err := unix.Fgetxattr(int(f.Fd()), "com.apple.FinderInfo", buf[:])
	return err == unix.ENOATTR || err == unix.ENOTSUP || err == nil && (n == 0 || n >= 10 && buf[8]&0x80 == 0)
}

func markRemote(name string) error {
	value := fmt.Sprintf("0083;%x;AplaResearch;", time.Now().Unix())
	return unix.Setxattr(name, "com.apple.quarantine", []byte(value), 0)
}

func launchURL(address string) error {
	return exec.Command("/usr/bin/open", "--", address).Run()
}

func launch(name string) error {
	args := []string{"--", name}
	if info, err := os.Stat(name); err != nil {
		return err
	} else if info.IsDir() {
		args = []string{"-a", "/System/Library/CoreServices/Finder.app", "--", name}
	} else if textSource(strings.ToLower(filepath.Ext(name))) {
		// Never dispatch source code to a script interpreter.
		args = []string{"-t", "--", name}
	}
	if err := exec.Command("/usr/bin/open", args...).Run(); err != nil {
		return errors.New("无法用系统默认应用打开，请检查文件关联")
	}
	return nil
}

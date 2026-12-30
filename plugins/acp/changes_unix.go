//go:build darwin || linux

package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const changeReadFlags = os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func changeEntry(info os.FileInfo) bool {
	return info.IsDir() || info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink == 1
}

func changeOpened(_ *os.File, info os.FileInfo) bool { return changeEntry(info) }

func changeIdentity(_ *os.File, info os.FileInfo) string {
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
}

func changeFileStamp(f *os.File, info os.FileInfo, parent string) changeStamp {
	if !info.Mode().IsRegular() || !changeEntry(info) || info.Mode() != 0600 && info.Mode() != 0644 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return changeStamp{}
	}
	// macOS stamps new files with its own provenance. Never replace files
	// carrying other attributes such as quarantine or user metadata.
	var attrs [32]byte
	if n, err := unix.Flistxattr(int(f.Fd()), attrs[:]); err != nil || n != 0 && string(attrs[:n]) != "com.apple.provenance\x00" {
		return changeStamp{}
	}
	return changeStamp{Parent: parent, ID: changeIdentity(f, info), Mode: info.Mode(), Modified: info.ModTime().UnixNano()}
}

func openChangeParent(workspace, rel string, g changeGuard) (*os.File, string, error) {
	if !reviewablePath(rel) {
		return nil, "", errChangeConflict
	}
	fd, err := unix.Open(workspace, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", errChangeConflict
	}
	dir := os.NewFile(uintptr(fd), workspace)
	info, err := dir.Stat()
	if err != nil || changeIdentity(dir, info) != g.Root {
		dir.Close()
		return nil, "", errChangeConflict
	}
	for {
		name, rest, more := strings.Cut(rel, "/")
		if !more {
			parent, err := dir.Stat()
			if err != nil || changeIdentity(dir, parent) != g.File.Parent || parent.Mode().Perm()&0322 != 0300 || int(parent.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
				dir.Close()
				return nil, "", errChangeConflict
			}
			return dir, name, nil
		}
		next, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		dir.Close()
		if err != nil {
			return nil, "", errChangeConflict
		}
		dir = os.NewFile(uintptr(next), name)
		rel = rest
	}
}

func sameChangeEntry(fd int, name string, stamp changeStamp) bool {
	var entry unix.Stat_t
	return unix.Fstatat(fd, name, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && entry.Mode&unix.S_IFMT == unix.S_IFREG && entry.Nlink == 1 && fmt.Sprintf("%d:%d", entry.Dev, entry.Ino) == stamp.ID
}

func sameChangeFile(fd int, name string, f *os.File, stamp changeStamp, text string) bool {
	info, err := f.Stat()
	if err != nil || info.Size() != int64(len(text)) || changeFileStamp(f, info, stamp.Parent) != stamp {
		return false
	}
	data, err := io.ReadAll(io.NewSectionReader(f, 0, int64(len(text)+1)))
	if err != nil || string(data) != text {
		return false
	}
	return sameChangeEntry(fd, name, stamp)
}

// Only no-replace moves are used. Quarantine the original under a random
// sibling name, verify its identity and bytes again, then install the staged
// file. If another writer wins the destination we never overwrite it.
func applyChangeUndo(workspace string, file changeFile, guard, old, now string, commit bool) error {
	var g changeGuard
	if json.Unmarshal([]byte(guard), &g) != nil || g.File.ID == "" || g.File.Mode != 0600 && g.File.Mode != 0644 {
		return errChangeConflict
	}
	dir, name, err := openChangeParent(workspace, file.Path, g)
	if err != nil {
		return err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	var original *os.File
	switch file.Status {
	case "deleted":
		var entry unix.Stat_t
		if unix.Fstatat(fd, name, &entry, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
			return errChangeConflict
		}
	case "added", "modified":
		if !sameChangeEntry(fd, name, g.File) {
			return errChangeConflict
		}
		n, err := unix.Openat(fd, name, changeReadFlags|unix.O_CLOEXEC, 0)
		if err != nil {
			return errChangeConflict
		}
		original = os.NewFile(uintptr(n), name)
		defer original.Close()
		if lockFile(original) != nil || !sameChangeFile(fd, name, original, g.File, now) {
			return errChangeConflict
		}
	default:
		return errChangeConflict
	}
	if !commit {
		return nil
	}
	var staged *os.File
	var target changeStamp
	stage := ".apla-" + rand.Text() + ".tmp"
	if file.Status != "added" {
		n, err := unix.Openat(fd, stage, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
		if err != nil {
			return err
		}
		staged = os.NewFile(uintptr(n), stage)
		defer staged.Close()
		info, err := staged.Stat()
		if err != nil {
			return err
		}
		defer func() {
			if stage != "" {
				var entry unix.Stat_t
				if unix.Fstatat(fd, stage, &entry, unix.AT_SYMLINK_NOFOLLOW) == nil && entry.Ino == info.Sys().(*syscall.Stat_t).Ino {
					unix.Unlinkat(fd, stage, 0)
				}
			}
		}()
		if _, err = staged.WriteString(old); err != nil {
			return err
		}
		if err = staged.Chmod(g.File.Mode); err != nil {
			return err
		}
		if err = staged.Sync(); err != nil {
			return err
		}
		ready, err := staged.Stat()
		if err != nil {
			return err
		}
		target = changeFileStamp(staged, ready, g.File.Parent)
		if target.ID == "" || target.Mode != g.File.Mode || !sameChangeFile(fd, stage, staged, target, old) {
			return errChangeConflict
		}
	}
	check, _, err := openChangeParent(workspace, file.Path, g)
	if err != nil {
		return err
	}
	check.Close()
	backup := ".apla-" + rand.Text() + ".bak"
	restore := func() error {
		if original != nil && changeMove(fd, backup, name) != nil {
			return fmt.Errorf("检测到并发修改，未覆盖目标文件，请检查原目录备份 %s", backup)
		}
		return errChangeConflict
	}
	if original != nil {
		if !sameChangeFile(fd, name, original, g.File, now) || changeMove(fd, name, backup) != nil {
			return errChangeConflict
		}
		if !sameChangeFile(fd, backup, original, g.File, now) {
			return restore()
		}
	}
	if file.Status != "added" {
		if !sameChangeFile(fd, stage, staged, target, old) || changeMove(fd, stage, name) != nil {
			return restore()
		}
		stage = ""
	}
	if original != nil && (!sameChangeFile(fd, backup, original, g.File, now) || unix.Unlinkat(fd, backup, 0) != nil) {
		return fmt.Errorf("撤销时原文件又有变动，保留原目录备份 %s，请检查", backup)
	}
	return nil
}

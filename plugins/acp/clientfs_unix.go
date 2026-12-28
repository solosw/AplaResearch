//go:build darwin || linux

package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Creation is exclusive. For replacement, exchange atomically and validate the
// displaced inode as well: a racing rename must not silently destroy an edit.
func commitClientText(dir *os.Root, name string, original *os.File, before os.FileInfo, old, text string) error {
	if before != nil {
		// Replacing these with a new ordinary file would silently discard metadata.
		st := before.Sys().(*syscall.Stat_t)
		var attrs [32]byte
		n, err := unix.Flistxattr(int(original.Fd()), attrs[:])
		if int(st.Uid) != os.Geteuid() || before.Mode() != before.Mode().Perm() || err != nil || n != 0 && string(attrs[:n]) != "com.apple.provenance\x00" {
			return errors.New("无法安全保留文件所有者、特殊权限或扩展属性，未写入")
		}
	}
	folder, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer folder.Close()
	tmp := ".apla-acp-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	staged, err := f.Stat()
	if err != nil {
		return err
	}
	remove := staged
	defer func() {
		if remove != nil && clientSameEntry(dir, tmp, remove) {
			dir.Remove(tmp)
		}
	}()
	if _, err := f.WriteString(text); err != nil {
		return err
	}
	if before != nil {
		if staged.Sys().(*syscall.Stat_t).Gid != before.Sys().(*syscall.Stat_t).Gid {
			return errors.New("无法安全保留文件所属组，未写入")
		}
		if err := f.Chmod(before.Mode().Perm()); err != nil {
			return err
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	ready, err := f.Stat()
	if err != nil || !clientUnchanged(dir, tmp, f, ready) || !clientContents(f, text) {
		return errClientFileChanged
	}
	if before != nil && !clientUnchanged(dir, name, original, before) {
		return errClientFileChanged
	}
	if err := clientRename(int(folder.Fd()), tmp, name, before != nil); err != nil {
		return fmt.Errorf("无法安全提交文件，目标可能已变化或文件系统不支持原子操作 (%w)", err)
	}
	remove = nil
	if before == nil {
		return nil
	}
	displaced, err := dir.Lstat(tmp)
	if err == nil && os.SameFile(displaced, before) && changeEntry(displaced) && displaced.Mode() == before.Mode() && displaced.Size() == before.Size() && displaced.ModTime().Equal(before.ModTime()) {
		if clientContents(original, old) {
			remove = before
			return nil
		}
	}
	if entry, err := dir.Lstat(name); err == nil && os.SameFile(staged, entry) && entry.Size() == int64(len(text)) {
		if clientContents(f, text) && clientRename(int(folder.Fd()), tmp, name, true) == nil {
			remove = staged
			return errClientFileChanged
		}
	}
	return fmt.Errorf("写入期间发生并发修改，请检查 %s 和保留的 %s", name, tmp)
}

func clientContents(f *os.File, want string) bool {
	data, err := io.ReadAll(io.NewSectionReader(f, 0, int64(len(want)+1)))
	return err == nil && string(data) == want
}

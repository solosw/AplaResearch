package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
)

const (
	maxCopyBytes   = 128 << 20
	maxCopyEntries = 4096
	maxCopyDepth   = 32
)

var errCopyConflict = errors.New("复制过程中源文件或目录已变化，或包含链接，请刷新后重试")

// Pick a same-directory copy name from the current directory, independent of
// the editor's cached tree. The final rename still rejects concurrent conflicts.
func copyName(dir *os.Root, name string, directory bool) (string, error) {
	ext := path.Ext(name)
	if directory || ext == name {
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		candidate := base + " copy" + ext
		if i > 1 {
			candidate = fmt.Sprintf("%s copy %d%s", base, i, ext)
		}
		if _, err := dir.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
}

type copyBudget struct {
	bytes    int64
	entries  int
	deadline time.Time
}

// Build the whole copy privately on the destination filesystem. Even if a
// competing paste wins during the copy, renameExclusive cannot replace it.
func copyEntry(src *os.Root, name string, info os.FileInfo, dst *os.Root, to string) (err error) {
	tmp := ".apla-copy-" + rand.Text()
	if err := dst.Mkdir(tmp, 0700); err != nil {
		return err
	}
	defer dst.Remove(tmp)
	stage, err := childDir(dst, tmp)
	if err != nil {
		return err
	}
	defer stage.Close()
	const item = "item"
	budget := copyBudget{bytes: maxCopyBytes, entries: maxCopyEntries, deadline: time.Now().Add(6 * time.Second)}
	defer func() {
		if err != nil {
			stage.RemoveAll(item)
		}
	}()
	if err := budget.copy(src, name, info, stage, item, 0); err != nil {
		return err
	}
	if time.Now().After(budget.deadline) {
		return errors.New("复制超时，请分批复制")
	}
	from, err := stage.Open(".")
	if err != nil {
		return err
	}
	defer from.Close()
	parent, err := dst.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	return renameExclusive(from, item, parent, to)
}

func (b *copyBudget) copy(src *os.Root, name string, info os.FileInfo, dst *os.Root, to string, depth int) error {
	if depth > maxCopyDepth || b.entries == 0 {
		return errors.New("一次复制最多 4096 项，子项深度不能超过 32 层")
	}
	if time.Now().After(b.deadline) {
		return errors.New("复制超时，请分批复制")
	}
	b.entries--
	if !safeEntry(info) {
		return errors.New("不能复制链接或特殊文件")
	}
	if !info.IsDir() {
		if info.Size() < 0 || info.Size() > b.bytes {
			return errors.New("一次复制的总大小不能超过 128 MiB")
		}
		b.bytes -= info.Size()
		return copyFile(src, name, info, dst, to)
	}
	in, err := childDir(src, name)
	if err != nil {
		return err
	}
	defer in.Close()
	if opened, err := in.Stat("."); err != nil || !os.SameFile(info, opened) {
		return errCopyConflict
	}
	if err := dst.Mkdir(to, info.Mode().Perm()|0700); err != nil {
		return err
	}
	out, err := childDir(dst, to)
	if err != nil {
		return err
	}
	defer out.Close()
	entries, err := in.Open(".")
	if err != nil {
		return err
	}
	defer entries.Close()
	for {
		names, err := entries.Readdirnames(128)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		for _, child := range names {
			if !validName(child) {
				return errors.New("目录包含不支持的文件名")
			}
			entry, err := in.Lstat(child)
			if err != nil {
				return err
			}
			if err := b.copy(in, child, entry, out, child, depth+1); err != nil {
				return err
			}
		}
	}
	if current, err := src.Lstat(name); err != nil || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) {
		return errCopyConflict
	}
	return nil
}

func copyFile(src *os.Root, name string, info os.FileInfo, dst *os.Root, to string) error {
	in, err := src.OpenFile(name, readFlags, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if opened, err := in.Stat(); err != nil || !os.SameFile(info, opened) || !safeOpened(in, opened) {
		return errCopyConflict
	}
	out, err := dst.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, info.Size()+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	current, err := src.Lstat(name)
	if err != nil || n != info.Size() || !os.SameFile(info, current) || !safeOpened(in, current) || !info.ModTime().Equal(current.ModTime()) {
		return errCopyConflict
	}
	return nil
}

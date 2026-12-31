package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type browserProfile struct {
	dir  string
	slot int
	lock *os.File
}

// Use the core's cleaned absolute path as the workspace identity. Resolving
// symlinks here could merge two separately authorized workspaces.
func acquireProfile(ctx context.Context, workspace string) (*browserProfile, error) {
	if !filepath.IsAbs(workspace) {
		return nil, errors.New("浏览器工作区无效")
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	base := filepath.Join("profiles", fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(workspace)))))
	for _, name := range []string{"profiles", base} {
		if err := ensureProfileDir(root, name); err != nil {
			return nil, err
		}
	}
	for slot := 1; ; slot++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := filepath.Join(base, strconv.Itoa(slot))
		if err := ensureProfileDir(root, name); err != nil {
			return nil, err
		}
		dir, err := filepath.Abs(name)
		if err != nil {
			return nil, err
		}
		// Never unlink a lock file. Other workers may have it open already.
		lockName := name + ".lock"
		lock, err := root.OpenFile(lockName, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist) {
			if info, err := root.Lstat(lockName); err != nil || !info.Mode().IsRegular() {
				return nil, errors.New("浏览器资料锁无效")
			}
			lock, err = root.OpenFile(lockName, os.O_RDWR, 0)
		}
		if err != nil {
			return nil, err
		}
		locked, err := tryRuntimeLock(lock)
		if err != nil || !locked {
			lock.Close()
			if err != nil {
				return nil, err
			}
			continue
		}
		// A crashed Chrome can leave a port that now belongs to another tab.
		port := filepath.Join(name, "DevToolsActivePort")
		info, err := root.Lstat(port)
		if err == nil {
			if !info.Mode().IsRegular() {
				lock.Close()
				return nil, errors.New("浏览器调试端口文件无效")
			}
			err = root.Remove(port)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			lock.Close()
			return nil, err
		}
		return &browserProfile{dir: dir, slot: slot, lock: lock}, nil
	}
}

func ensureProfileDir(root *os.Root, name string) error {
	if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := root.Lstat(name); err != nil || !info.IsDir() {
		return errors.New("浏览器资料目录无效或包含链接")
	}
	return nil
}

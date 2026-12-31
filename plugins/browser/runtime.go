package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The plugin's working directory is Data/browser. Never consult PATH, even
// when installation fails. The cache is local to the current core account.
func ensureRuntime(ctx context.Context, progress func(string)) (string, error) {
	return installRuntime(ctx, progress, runtime.GOOS+"/"+runtime.GOARCH, nil)
}

func runtimeTarget(platform string) (string, string, error) {
	switch platform {
	case "darwin/amd64", "darwin/arm64":
		arch := "mac-x64"
		if platform == "darwin/arm64" {
			arch = "mac-arm64"
		}
		return arch, "Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing", nil
	case "windows/amd64", "windows/arm64": // Windows on ARM requires x64 emulation.
		return "win64", "chrome.exe", nil
	case "linux/amd64":
		return "linux64", "chrome", nil
	default:
		return "", "", fmt.Errorf("Chrome for Testing 暂无 %s 官方安装包", platform)
	}
}

func installRuntime(ctx context.Context, progress func(string), platform string, transport http.RoundTripper) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	target, exe, err := runtimeTarget(platform)
	if err != nil {
		return "", err
	}
	if progress == nil {
		progress = func(string) {}
	}
	base, err := filepath.Abs("runtime")
	if err != nil {
		return "", err
	}
	if err := os.Mkdir(base, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(base)
	if err != nil || !info.IsDir() {
		return "", errors.New("浏览器内核目录无效或包含链接")
	}
	dir, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if current, err := dir.Stat("."); err != nil || !os.SameFile(info, current) {
		return "", errors.New("浏览器内核目录已更改")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	// Concurrent first starts can race during Root.OpenFile's create path.
	// Only one creator wins. All other callers open the published lock.
	lock, err := dir.OpenFile("install.lock", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist) {
		lock, err = dir.OpenFile("install.lock", os.O_RDWR, 0600)
	}
	if err != nil {
		return "", err
	}
	defer lock.Close() // Release the OS lock, including on process exit.
	if file, err := dir.Lstat("install.lock"); err != nil || !file.Mode().IsRegular() {
		return "", errors.New("浏览器内核安装锁无效")
	}
	for waiting := false; ; waiting = true {
		locked, err := tryRuntimeLock(lock)
		if err != nil {
			return "", fmt.Errorf("锁定浏览器内核目录失败：%w", err)
		}
		if locked {
			break
		}
		if !waiting {
			progress("正在等待其他窗口安装浏览器内核…")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name := "chrome-" + target
	if _, err := dir.Lstat(name); errors.Is(err, os.ErrNotExist) {
		client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		if err := fetchRuntime(ctx, client, dir, target, exe, progress); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if current, err := os.Lstat(base); err != nil || !os.SameFile(info, current) {
		return "", errors.New("浏览器内核目录已更改")
	}
	if err := checkRuntimeExe(dir, name+"/"+exe); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return filepath.Join(base, name, exe), nil
}

func fetchRuntime(ctx context.Context, client *http.Client, dir *os.Root, target, exe string, progress func(string)) error {
	progress("正在查询 Chrome for Testing 稳定版…")
	url, err := runtimeURL(ctx, client, target)
	if err != nil {
		return err
	}
	id := rand.Text()
	archive := ".download-" + id
	file, err := dir.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(archive)
	defer file.Close()
	size, err := downloadRuntime(ctx, client, url, file, progress)
	if err != nil {
		return fmt.Errorf("下载浏览器内核失败：%w", err)
	}
	progress("校验通过，正在解压浏览器内核…")
	stage := ".unpack-" + id
	if err := dir.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer dir.RemoveAll(stage)
	if err := unpackRuntime(ctx, dir, stage, target, file, size); err != nil {
		return fmt.Errorf("解压浏览器内核失败：%w", err)
	}
	if err := checkRuntimeExe(dir, stage+"/"+exe); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return dir.Rename(stage, "chrome-"+target)
}

func checkRuntimeExe(dir *os.Root, path string) error {
	var prefix string
	for part := range strings.SplitSeq(path, "/") {
		prefix = filepath.Join(prefix, part)
		info, err := dir.Lstat(prefix)
		if err != nil {
			return err
		}
		if prefix != filepath.FromSlash(path) {
			if !info.IsDir() {
				return errors.New("浏览器内核路径包含链接或无效目录")
			}
		} else if !info.Mode().IsRegular() || info.Size() == 0 || runtime.GOOS != "windows" && info.Mode()&0100 == 0 {
			return errors.New("浏览器内核可执行文件无效")
		}
	}
	return nil
}

package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	openCodeVersion      = "v2.7.0"
	openCodeBaseURL      = "https://github.com/anomalyco/opencode/releases/download/" + openCodeVersion + "/"
	openCodeArchiveLimit = 256 << 20
	openCodeBinaryLimit  = 768 << 20
)

type openCodeRelease struct {
	archive, digest string
}

// Pinned from the release's SHA256SUMS. Never fetch a replacement digest
// from the same request that supplies the executable.
var openCodeReleases = map[string]openCodeRelease{
	"darwin-arm64":  {"opencode-darwin-arm64.zip", "241b846a3008c6b5ca091f50d9cedcfcebd21b298d51e9b83c451bb2821a055c"},
	"darwin-amd64":  {"opencode-darwin-x64.zip", "d6de7ff9c2d230d1db7b0ef7be6b94c586c6bf88c719b9b2c35be849b8781061"},
	"linux-arm64":   {"opencode-linux-arm64.tar.gz", "15ed34ebf68256a86b808ccbd99d32e9ab654186487c06d8199acb662edb498a"},
	"linux-amd64":   {"opencode-linux-x64.tar.gz", "da3079ad0a80fa2c4c751ac5a14e1d6f7877f2529cbc417a039fe563e7171c60"},
	"windows-arm64": {"opencode-windows-arm64.zip", "72c504b5b96a5bb300c0603dd97d223ebd289a9f48e38c0cd08755eca74b1b71"},
	"windows-amd64": {"opencode-windows-x64.zip", "f4c6984bf4c2a1992ddaba521ffb6d2010928257b625a73c503f7f793c0dd7fa"},
}

const openCodePlatform = runtime.GOOS + "-" + runtime.GOARCH
const openCodeDir = openCodeVersion + "-" + openCodePlatform

func openCodePath() (string, error) {
	name := "opencode"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Abs(filepath.Join("opencode", openCodeDir, name))
}

func ensureOpenCode(ctx context.Context, notify func(string)) error {
	release, ok := openCodeReleases[openCodePlatform]
	if !ok {
		return errors.New("OpenCode 暂不支持当前内核平台")
	}
	return release.install(ctx, notify, nil)
}

func (release openCodeRelease) install(ctx context.Context, notify func(string), transport http.RoundTripper) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if notify == nil {
		notify = func(string) {}
	}
	path, err := openCodePath()
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	dir := root
	for _, component := range []string{"opencode", openCodeDir} {
		if err := dir.Mkdir(component, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		dir = skillDirectory(dir, component)
		if dir == nil {
			return errors.New("OpenCode 安装目录无效或包含链接")
		}
		defer dir.Close()
	}
	// Worker processes share this directory. Leave the lock file in place so
	// all waiters, including those arriving during unlock, use the same inode.
	lock, err := openCodeFile(dir, "install.lock", os.O_CREATE|os.O_RDWR)
	if err != nil {
		return err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	for waiting := false; ; waiting = true {
		err := lockFile(lock)
		if err == nil {
			break
		}
		const lockViolation = syscall.Errno(33) // Windows ERROR_LOCK_VIOLATION
		if !errors.Is(err, syscall.EWOULDBLOCK) && !(runtime.GOOS == "windows" && errors.Is(err, lockViolation)) {
			return fmt.Errorf("无法锁定 OpenCode 安装目录：%w", err)
		}
		if !waiting {
			notify("正在等待其他窗口安装 OpenCode…")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := dir.Lstat(name); errors.Is(err, os.ErrNotExist) {
		if err := release.fetch(ctx, notify, transport, dir, name); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	// The caller executes an absolute path. Reopen it from the data root
	// after any wait or download and check it still names our pinned directory.
	current, err := clientDirectory(".", []string{"opencode", openCodeDir})
	if err != nil {
		return err
	}
	defer current.Close()
	original, err := dir.Stat(".")
	if err != nil || !clientSameEntry(current, ".", original) {
		return errors.New("OpenCode 安装目录已更改，请重试")
	}
	f, err := openCodeFile(current, name, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 || info.Size() > openCodeBinaryLimit || runtime.GOOS != "windows" && info.Mode()&0100 == 0 {
		return errors.New("已安装的 OpenCode 文件无效，请移除后重试")
	}
	return ctx.Err()
}

func (release openCodeRelease) fetch(ctx context.Context, notify func(string), transport http.RoundTripper, dir *os.Root, name string) error {
	temp := ".download-" + rand.Text()
	archive, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(temp)
	defer archive.Close()
	size, err := release.download(ctx, notify, transport, archive)
	if err != nil {
		return err
	}
	return release.unpack(ctx, notify, dir, name, io.NewSectionReader(archive, 0, size))
}

func (release openCodeRelease) download(ctx context.Context, notify func(string), transport http.RoundTripper, archive io.Writer) (int64, error) {
	notify("正在下载 OpenCode " + openCodeVersion + "…")
	client := http.Client{Transport: transport, CheckRedirect: openCodeRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, openCodeBaseURL+release.archive, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		// A failed redirect may include GitHub's signed asset URL.
		return 0, errors.New("OpenCode 下载失败，请检查内核主机到 GitHub 的网络连接后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("OpenCode 下载失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength > openCodeArchiveLimit {
		return 0, errors.New("OpenCode 下载包过大")
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(archive, hash), io.LimitReader(resp.Body, openCodeArchiveLimit+1))
	if err != nil {
		return 0, fmt.Errorf("OpenCode 下载中断：%w", err)
	}
	if size > openCodeArchiveLimit {
		return 0, errors.New("OpenCode 下载包过大")
	}
	notify("正在校验 OpenCode 安装包…")
	if hex.EncodeToString(hash.Sum(nil)) != release.digest {
		return 0, errors.New("OpenCode 安装包 SHA-256 校验失败，请重试")
	}
	return size, ctx.Err()
}

func (release openCodeRelease) unpack(ctx context.Context, notify func(string), dir *os.Root, name string, archive *io.SectionReader) error {
	notify("正在安装 OpenCode…")
	stage := ".install-" + rand.Text()
	out, err := dir.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(stage)
	err = extractOpenCode(ctx, archive, release.archive, name, out)
	if err == nil {
		err = out.Chmod(0700)
	}
	info, statErr := out.Stat()
	closeErr := out.Close()
	if err != nil {
		return fmt.Errorf("OpenCode 安装失败：%w", err)
	}
	if closeErr != nil {
		return closeErr
	}
	if statErr != nil || !info.Mode().IsRegular() || !clientSameEntry(dir, stage, info) {
		return errors.New("OpenCode 临时文件已更改")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := dir.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return errors.New("OpenCode 安装目标已更改，请重试")
	}
	return dir.Rename(stage, name)
}

func openCodeRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) > 5 || u.Scheme != "https" || u.User != nil || (u.Host != "github.com" && u.Host != "release-assets.githubusercontent.com" && u.Host != "objects.githubusercontent.com") {
		return errors.New("拒绝不可信的 OpenCode 下载重定向")
	}
	return nil
}

func openCodeFile(dir *os.Root, name string, flags int) (*os.File, error) {
	before, err := dir.Lstat(name)
	if err != nil && !(os.IsNotExist(err) && flags&os.O_CREATE != 0) {
		return nil, err
	}
	invalid := errors.New("OpenCode 安装文件必须是无链接的普通文件")
	if before != nil && (!before.Mode().IsRegular() || !changeEntry(before)) {
		return nil, invalid
	}
	f, err := dir.OpenFile(name, changeReadFlags|flags, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !changeOpened(f, info) || !clientSameEntry(dir, name, info) {
		f.Close()
		return nil, invalid
	}
	return f, nil
}

// Upstream packages/cli/script/pack.ts archives one root-level executable.
// Never use an archive entry as a destination path or trust its mode bits.
func extractOpenCode(ctx context.Context, src *io.SectionReader, archive, name string, dst io.Writer) error {
	invalid := errors.New("OpenCode 安装包内容无效")
	copyBinary := func(r io.Reader) error {
		n, err := io.Copy(dst, io.LimitReader(openCodeReader{ctx, r}, openCodeBinaryLimit+1))
		if err != nil {
			return err
		}
		if n == 0 || n > openCodeBinaryLimit {
			return invalid
		}
		return nil
	}
	if strings.HasSuffix(archive, ".zip") {
		z, err := zip.NewReader(src, src.Size())
		if err != nil || len(z.File) != 1 || z.File[0].Name != name || !z.File[0].Mode().IsRegular() || z.File[0].UncompressedSize64 > openCodeBinaryLimit {
			return invalid
		}
		f, err := z.File[0].Open()
		if err != nil {
			return err
		}
		defer f.Close()
		return copyBinary(f)
	}
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gz.Close()
	t := tar.NewReader(gz)
	h, err := t.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Name != name || h.Size > openCodeBinaryLimit {
		return invalid
	}
	if err := copyBinary(t); err != nil {
		return err
	}
	if _, err := t.Next(); err != io.EOF {
		return invalid
	}
	return nil
}

type openCodeReader struct {
	ctx context.Context
	io.Reader
}

func (r openCodeReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

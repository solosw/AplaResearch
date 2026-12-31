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
	solCodeVersion      = "master-20261226"
	solCodeBaseURL      = "https://github.com/solosw/solcode/releases/download/master/"
	solCodeArchiveLimit = 256 << 20
	solCodeBinaryLimit  = 768 << 20
)

type solCodeRelease struct {
	archive, digest string
}

// Pinned from the rolling master release's checksums.txt on 2026-12-26.
// Update the cache version and all six digests together when repinning.
var solCodeReleases = map[string]solCodeRelease{
	"darwin-arm64":  {"solcode_master_darwin_arm64_computeruse.tar.gz", "14bae79500b11a1e5432645c1cef55748363ede37e0ad8388dd21906c208bb66"},
	"darwin-amd64":  {"solcode_master_darwin_amd64_computeruse.tar.gz", "3e3e41514f800d2929de2ee91db22d856459461fbaa907301f493a10ee441350"},
	"linux-arm64":   {"solcode_master_linux_arm64_computeruse.tar.gz", "aac9ddfbd67a74bc18423b1cbb7101c291137e0cc9a6efeb8ad34e00f5b72ed4"},
	"linux-amd64":   {"solcode_master_linux_amd64_computeruse.tar.gz", "d3bc38ee674ccace3dde2b2bb24a2f99d02fb09a36569e2f9b36f631f12fb3df"},
	"windows-arm64": {"solcode_master_windows_arm64_computeruse.zip", "6b93d660e71de492902f249a713a18ecd38e772eb10364aaec71c54acb6f3d3c"},
	"windows-amd64": {"solcode_master_windows_amd64_computeruse.zip", "cd162879f91d89cb95770324c744d6c3fb6b9c739ebd31401a7df1aa2cefd12e"},
}

const solCodePlatform = runtime.GOOS + "-" + runtime.GOARCH
const solCodeDir = solCodeVersion + "-" + solCodePlatform

func solCodePath() (string, error) {
	name := "solcode"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Abs(filepath.Join("solcode", solCodeDir, name))
}

func ensureSolCode(ctx context.Context, executable string, notify func(string)) error {
	path, err := solCodePath()
	if err != nil || executable != path {
		return err
	}
	release, ok := solCodeReleases[solCodePlatform]
	if !ok {
		err = errors.New("SolCode 暂不支持当前内核平台自动安装")
	} else {
		err = release.install(ctx, notify, nil)
	}
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("%w。可从 https://github.com/solosw/solcode 在内核主机安装 SolCode，再到 Agent 设置填写程序绝对路径，参数为 --acp", err)
	}
	return err
}

func (release solCodeRelease) install(ctx context.Context, notify func(string), transport http.RoundTripper) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if notify == nil {
		notify = func(string) {}
	}
	path, err := solCodePath()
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
	for _, component := range []string{"solcode", solCodeDir} {
		if err := dir.Mkdir(component, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		dir = skillDirectory(dir, component)
		if dir == nil {
			return errors.New("SolCode 安装目录无效或包含链接")
		}
		defer dir.Close()
	}
	// Worker processes share this directory. Leave the lock file in place so
	// all waiters, including those arriving during unlock, use the same inode.
	lock, err := solCodeFile(dir, "install.lock", os.O_CREATE|os.O_RDWR)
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
			return fmt.Errorf("无法锁定 SolCode 安装目录：%w", err)
		}
		if !waiting {
			notify("正在等待其他窗口安装 SolCode…")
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
	current, err := clientDirectory(".", []string{"solcode", solCodeDir})
	if err != nil {
		return err
	}
	defer current.Close()
	original, err := dir.Stat(".")
	if err != nil || !clientSameEntry(current, ".", original) {
		return errors.New("SolCode 安装目录已更改，请重试")
	}
	f, err := solCodeFile(current, name, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 || info.Size() > solCodeBinaryLimit || runtime.GOOS != "windows" && info.Mode()&0100 == 0 {
		return errors.New("已安装的 SolCode 文件无效，请移除后重试")
	}
	return ctx.Err()
}

func (release solCodeRelease) fetch(ctx context.Context, notify func(string), transport http.RoundTripper, dir *os.Root, name string) error {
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

func (release solCodeRelease) download(ctx context.Context, notify func(string), transport http.RoundTripper, archive io.Writer) (int64, error) {
	notify("正在下载 SolCode " + solCodeVersion + "…")
	client := http.Client{Transport: transport, CheckRedirect: solCodeRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, solCodeBaseURL+release.archive, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		// A failed redirect may include GitHub's signed asset URL.
		return 0, errors.New("SolCode 下载失败，请检查内核主机到 GitHub 的网络连接后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("SolCode 下载失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength > solCodeArchiveLimit {
		return 0, errors.New("SolCode 下载包过大")
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(archive, hash), io.LimitReader(resp.Body, solCodeArchiveLimit+1))
	if err != nil {
		return 0, fmt.Errorf("SolCode 下载中断：%w", err)
	}
	if size > solCodeArchiveLimit {
		return 0, errors.New("SolCode 下载包过大")
	}
	notify("正在校验 SolCode 安装包…")
	if hex.EncodeToString(hash.Sum(nil)) != release.digest {
		return 0, errors.New("SolCode 安装包 SHA-256 校验失败，官方滚动版本可能已更新，请更新 AI 对话插件")
	}
	return size, ctx.Err()
}

func (release solCodeRelease) unpack(ctx context.Context, notify func(string), dir *os.Root, name string, archive *io.SectionReader) error {
	notify("正在安装 SolCode…")
	stage := ".install-" + rand.Text()
	out, err := dir.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(stage)
	err = extractSolCode(ctx, archive, release.archive, name, out)
	if err == nil {
		err = out.Chmod(0700)
	}
	info, statErr := out.Stat()
	closeErr := out.Close()
	if err != nil {
		return fmt.Errorf("SolCode 安装失败：%w", err)
	}
	if closeErr != nil {
		return closeErr
	}
	if statErr != nil || !info.Mode().IsRegular() || !clientSameEntry(dir, stage, info) {
		return errors.New("SolCode 临时文件已更改")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := dir.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return errors.New("SolCode 安装目标已更改，请重试")
	}
	return dir.Rename(stage, name)
}

func solCodeRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) > 5 || u.Scheme != "https" || u.User != nil || (u.Host != "github.com" && u.Host != "release-assets.githubusercontent.com" && u.Host != "objects.githubusercontent.com") {
		return errors.New("拒绝不可信的 SolCode 下载重定向")
	}
	return nil
}

func solCodeFile(dir *os.Root, name string, flags int) (*os.File, error) {
	before, err := dir.Lstat(name)
	if err != nil && !(os.IsNotExist(err) && flags&os.O_CREATE != 0) {
		return nil, err
	}
	invalid := errors.New("SolCode 安装文件必须是无链接的普通文件")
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

// scripts/build-computeruse.sh also packs a TUI and third-party notices.
// Never use an archive entry as a destination path or trust its mode bits.
func extractSolCode(ctx context.Context, src *io.SectionReader, archive, name string, dst io.Writer) error {
	invalid := errors.New("SolCode 安装包内容无效")
	copyBinary := func(r io.Reader) error {
		n, err := io.Copy(dst, io.LimitReader(solCodeReader{ctx, r}, solCodeBinaryLimit+1))
		if err != nil {
			return err
		}
		if n == 0 || n > solCodeBinaryLimit {
			return invalid
		}
		return nil
	}
	if strings.HasSuffix(archive, ".zip") {
		z, err := zip.NewReader(src, src.Size())
		if err != nil {
			return invalid
		}
		var binary *zip.File
		for _, entry := range z.File {
			if entry.Name != name {
				continue
			}
			if binary != nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 > solCodeBinaryLimit {
				return invalid
			}
			binary = entry
		}
		if binary == nil {
			return invalid
		}
		f, err := binary.Open()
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
	t := tar.NewReader(io.LimitReader(solCodeReader{ctx, gz}, solCodeBinaryLimit+1))
	found := false
	for {
		h, err := t.Next()
		if err == io.EOF && found {
			return nil
		}
		if err != nil {
			return invalid
		}
		if h.Name != name {
			continue
		}
		if found || h.Typeflag != tar.TypeReg || h.Size > solCodeBinaryLimit {
			return invalid
		}
		if err := copyBinary(t); err != nil {
			return err
		}
		found = true
	}
}

type solCodeReader struct {
	ctx context.Context
	io.Reader
}

func (r solCodeReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

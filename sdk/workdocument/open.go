package workdocument

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solosw/AplaResearch/sdk/nativeprompt"
)

func checkContent(name string, data []byte) error {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case imageType(ext):
		_, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err == nil {
			return nil
		}
	case ext == ".pdf":
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			return nil
		}
	case ext == ".docx" || ext == ".xlsx" || ext == ".pptx":
		if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
			return nil
		}
	default:
		if utf8.Valid(data) && !bytes.ContainsRune(data, 0) && !bytes.HasPrefix(data, []byte("#!")) {
			return nil
		}
	}
	return errors.New("文件类型不支持或与扩展名不符")
}

func confirmation(owner string) func(context.Context, string) error {
	return func(ctx context.Context, message string) error {
		if unsafeText(owner) {
			return errPath
		}
		return nativeprompt.Confirm(ctx, "插件「"+owner+"」请求打开文档。\n\n"+message)
	}
}

func OpenLocal(ctx context.Context, owner, workspace, value string) error {
	return openLocal(ctx, workspace, value, confirmation(owner), launch)
}

func openLocal(ctx context.Context, workspace, value string, approve func(context.Context, string) error, open func(string) error) error {
	rel, err := relative(workspace, value, runtime.GOOS == "windows")
	if err != nil {
		return err
	}
	original, info, err := inspect(workspace, rel)
	if err != nil {
		return err
	}
	defer original.Close()
	absolute := filepath.Join(workspace, filepath.FromSlash(rel))
	if err := approve(ctx, "使用系统默认应用打开本机工作区中的路径？\n\n"+absolute); err != nil {
		return err
	}
	// Files may have been replaced while the native prompt was up.
	f, current, err := inspect(workspace, rel)
	if err != nil {
		return err
	}
	defer f.Close()
	if !os.SameFile(info, current) {
		return errors.New("路径已变更，请重新打开")
	}
	if !current.IsDir() {
		data, err := io.ReadAll(io.LimitReader(f, 64<<10))
		if err != nil {
			return err
		}
		// A bounded prefix may end partway through a UTF-8 rune.
		if int64(len(data)) < current.Size() {
			for i := 0; i < 3 && len(data) > 0 && !utf8.Valid(data); i++ {
				data = data[:len(data)-1]
			}
		}
		if err := checkContent(rel, data); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return open(absolute)
}

// OpenRemote never interprets a server path as a local path. The caller
// supplies bytes only, never a destination, file mode, or application.
func OpenRemote(ctx, lifetime context.Context, owner, endpoint, workspace, value string, fetch func(string) ([]byte, error)) error {
	return openRemote(ctx, lifetime, endpoint, workspace, value, fetch, confirmation(owner), launch)
}

func openRemote(ctx, lifetime context.Context, endpoint, workspace, value string, fetch func(string) ([]byte, error), approve func(context.Context, string) error, open func(string) error) error {
	rel, err := relative(workspace, value, false)
	if err != nil || unsafeText(endpoint) || !document(strings.ToLower(path.Ext(rel))) {
		return errPath
	}
	message := fmt.Sprintf("从 %s 下载远程文件并用本机默认应用打开临时副本？\n\n%s\n\n仅打开可信文件。修改不会同步到远端，副本将在关闭工作区或一小时后清理。", endpoint, path.Join(workspace, rel))
	if err := approve(ctx, message); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := fetch(rel)
	if err != nil {
		return err
	}
	if len(data) > maxCopy {
		return errors.New("SSH 文件临时副本上限为 640 KiB")
	}
	if err := checkContent(rel, data); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "AplaResearch-*")
	if err != nil {
		return err
	}
	dest := filepath.Join(dir, path.Base(rel))
	cleanup := func() { os.Remove(dest); os.Remove(dir) }
	if err = os.WriteFile(dest, data, 0600); err == nil {
		err = markRemote(dest)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = open(dest)
	}
	if err != nil {
		cleanup()
		return err
	}
	go func() {
		select {
		case <-lifetime.Done():
		case <-time.After(time.Hour):
		}
		cleanup()
	}()
	return nil
}

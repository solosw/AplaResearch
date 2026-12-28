package vstheme

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"aplaresearch/internal/repository"
)

const (
	maxArchive  = 32 << 20
	maxExpanded = 128 << 20
	maxEntries  = 4096
	maxRead     = 32 << 20
)

// Load reads only theme data. The package root, or the containing directory
// for a standalone JSON file, is the boundary for all includes.
func Load(ctx context.Context, source string) (Pack, error) {
	if err := ctx.Err(); err != nil {
		return Pack{}, err
	}
	if strings.Contains(source, "://") {
		dir, cleanup, err := repository.Fetch(ctx, source)
		if err != nil {
			return Pack{}, err
		}
		defer cleanup()
		source = dir
	} else if strings.HasPrefix(source, "~/") || strings.HasPrefix(source, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return Pack{}, err
		}
		source = filepath.Join(home, source[2:])
	}
	if strings.TrimSpace(source) == "" {
		return Pack{}, errors.New("请选择主题目录、.vsix 或主题 JSON 文件")
	}
	name, err := filepath.Abs(source)
	if err != nil {
		return Pack{}, err
	}
	info, err := os.Lstat(name)
	if err != nil {
		return Pack{}, err
	}
	var l loader
	var standalone string
	switch {
	case info.IsDir():
	case !info.Mode().IsRegular():
		return Pack{}, errors.New("请选择普通文件或目录，不接受链接")
	case strings.EqualFold(filepath.Ext(name), ".vsix"):
		f, err := os.Open(name)
		if err != nil {
			return Pack{}, err
		}
		defer f.Close()
		l.files, err = openVSIX(f, info.Size())
		if err != nil {
			return Pack{}, err
		}
	case jsonFile(name):
		if filepath.Base(name) != "package.json" {
			standalone = name
		}
		name = filepath.Dir(name)
	default:
		return Pack{}, errors.New("支持主题目录、.vsix、.json 和 .jsonc 文件")
	}
	if l.files == nil {
		root, err := os.OpenRoot(name)
		if err != nil {
			return Pack{}, err
		}
		defer root.Close()
		l.files = root.FS()
	}
	p, err := l.load(ctx, standalone)
	if err != nil {
		return Pack{}, err
	}
	if err := Validate(p); err != nil {
		return Pack{}, err
	}
	return p, ctx.Err()
}

func jsonFile(name string) bool {
	ext := path.Ext(name)
	return strings.EqualFold(ext, ".json") || strings.EqualFold(ext, ".jsonc")
}

func safePath(name string) bool {
	return name != "." && len(name) <= 1024 && strings.Count(name, "/") < 32 && fs.ValidPath(name) &&
		!strings.ContainsAny(name, "\\:") && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Inspect the central directory, then open referenced JSON files directly from
// the archive. No extension files are extracted to disk.
func openVSIX(f io.ReaderAt, size int64) (fs.FS, error) {
	if size > maxArchive {
		return nil, errors.New("VSIX 文件超过 32 MiB")
	}
	z, err := zip.NewReader(f, size)
	if err != nil {
		return nil, fmt.Errorf("无法打开 VSIX 文件: %w", err)
	}
	if len(z.File) > maxEntries {
		return nil, errors.New("VSIX 中的文件和目录超过 4096 项")
	}
	remaining := uint64(maxExpanded)
	seen := make(map[string]bool)
	for _, entry := range z.File {
		name := strings.TrimSuffix(entry.Name, "/")
		mode := entry.Mode()
		if !safePath(name) || seen[name] || !mode.IsRegular() && mode.Type() != fs.ModeDir {
			return nil, errors.New("VSIX 包含危险路径、重复条目、链接或特殊文件")
		}
		seen[name] = true
		if entry.UncompressedSize64 > remaining {
			return nil, errors.New("VSIX 解压大小超过 128 MiB")
		}
		remaining -= entry.UncompressedSize64
	}
	return fs.Sub(z, "extension")
}

type loader struct {
	files fs.FS
	read  int64
}

func (l *loader) readJSON(ctx context.Context, name string, dst any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !safePath(name) || !jsonFile(name) {
		return errors.New("主题文件必须是包内的 JSON 或 JSONC 文件")
	}
	// Lstat each component before opening so even internal symlinks and
	// non-regular files such as named pipes are refused.
	prefix := ""
	for part := range strings.SplitSeq(name, "/") {
		prefix = path.Join(prefix, part)
		info, err := fs.Lstat(l.files, prefix)
		if err != nil {
			return err
		}
		if prefix != name && !info.IsDir() || prefix == name && !info.Mode().IsRegular() {
			return errors.New("主题路径包含链接或特殊文件")
		}
		if prefix == name && (info.Size() > maxFileBytes || info.Size() > maxRead-l.read) {
			return errors.New("主题单文件超过 2 MiB 或累计读取超过 32 MiB")
		}
	}
	f, err := l.files.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	limit := min(int64(maxFileBytes), maxRead-l.read)
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return errors.New("主题单文件超过 2 MiB 或累计读取超过 32 MiB")
	}
	l.read += int64(len(data))
	if err := decode(data, dst); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return ctx.Err()
}

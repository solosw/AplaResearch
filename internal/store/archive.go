package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk"
)

const (
	maxArchiveEntries = 4096
	maxExpandedSize   = 512 << 20
	maxManifestSize   = 1 << 20
)

// PutArchive stages the core's copy of the upload in the same transaction as
// directory installs. An install ID constrains the manifest, not existence.
func (s *Store) PutArchive(ctx context.Context, req link.Request, src io.ReaderAt, lock func(string) (func(), error)) error {
	if err := req.ValidateArchive(); err != nil {
		return err
	}
	base, err := s.packageDir()
	if err != nil {
		return err
	}
	change := packageChange{dependency: req.Method == "dependency", update: req.Method == "update", sync: req.Method == "sync", enable: req.Enabled}
	return s.stagePackage(ctx, base, change, lock, func(next string) (Plugin, error) {
		if err := extractArchive(ctx, src, req.ArchiveSize, next); err != nil {
			return Plugin{}, fmt.Errorf("解压插件 ZIP 失败: %w", err)
		}
		p, err := validatePackage(next, req.ID, installArchive)
		if err != nil {
			return Plugin{}, err
		}
		if req.ArchiveVersion != "" && req.ArchiveVersion != p.Version {
			return Plugin{}, fmt.Errorf("插件 %s 清单版本 %q 与指定版本 %q 不一致", p.ID, p.Version, req.ArchiveVersion)
		}
		return p, nil
	})
}

// Bound the central directory reads before zip.NewReader allocates one File
// per record. The ZIP's own entry count may wrap or be deliberately false.
type archiveReader struct {
	ctx       context.Context
	src       io.ReaderAt
	remaining int64
}

func (r *archiveReader) ReadAt(b []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(b)) > r.remaining {
		return 0, errors.New("ZIP 读取量超限")
	}
	n, err := r.src.ReadAt(b, off)
	r.remaining -= int64(n)
	return n, err
}

func archivePrefix(files []*zip.File) (string, error) {
	if len(files) > maxArchiveEntries {
		return "", errors.New("ZIP 条目过多")
	}
	var manifest string
	remaining := uint64(maxExpandedSize)
	seen := make(map[string]bool)
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || name == "." || len(name) > 1024 || strings.Count(name, "/") >= 32 {
			return "", fmt.Errorf("无效的 ZIP 路径 %q", name)
		}
		for part := range strings.SplitSeq(name, "/") {
			if !sdk.ValidWindowsName(part) {
				return "", fmt.Errorf("无效的 ZIP 文件名 %q", part)
			}
		}
		key := strings.ToUpper(name)
		if _, exists := seen[key]; exists {
			return "", fmt.Errorf("重复的 ZIP 路径 %q", name)
		}
		seen[key] = !strings.HasSuffix(f.Name, "/")
		mode := f.Mode()
		if (!mode.IsRegular() && mode.Type() != fs.ModeDir) || f.ExternalAttrs&0x400 != 0 ||
			mode.IsDir() != strings.HasSuffix(f.Name, "/") || (mode.IsDir() && f.UncompressedSize64 != 0) {
			return "", fmt.Errorf("ZIP 不允许链接或特殊文件 %q", name)
		}
		if f.Flags&1 != 0 || f.UncompressedSize64 > remaining || f.CompressedSize64 > link.MaxArchiveSize {
			return "", fmt.Errorf("ZIP 文件加密或大小超限 %q", name)
		}
		remaining -= f.UncompressedSize64
		if path.Base(name) == "plugin.json" {
			if manifest != "" || mode.IsDir() || strings.Count(name, "/") > 1 || f.UncompressedSize64 > maxManifestSize {
				return "", errors.New("ZIP 必须只有一个根目录或一层子目录中的 plugin.json，且不超过 1 MiB")
			}
			manifest = name
		}
	}
	// A file cannot also be an implicit parent, including on Windows.
	for name := range seen {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if seen[dir] {
				return "", fmt.Errorf("ZIP 文件与目录冲突 %q", dir)
			}
		}
	}
	if manifest == "" {
		return "", errors.New("ZIP 缺少 plugin.json")
	}
	return strings.TrimSuffix(manifest, "plugin.json"), nil
}

// PreviewArchive reads the manifest and icon. The receiving core still validates
// the entire package transactionally before installing it.
func PreviewArchive(ctx context.Context, data []byte, target string) (link.Plugin, error) {
	reader := &archiveReader{ctx: ctx, src: bytes.NewReader(data), remaining: 2 << 20}
	z, err := zip.NewReader(reader, int64(len(data)))
	if err != nil {
		return link.Plugin{}, err
	}
	prefix, err := archivePrefix(z.File)
	if err != nil {
		return link.Plugin{}, err
	}
	for _, file := range z.File {
		if !strings.HasPrefix(file.Name, prefix) {
			return link.Plugin{}, errors.New("ZIP 外层目录之外不能包含其他条目")
		}
	}
	reader.remaining = int64(len(data)) + 2<<20
	f, err := z.Open(prefix + "plugin.json")
	if err != nil {
		return link.Plugin{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxManifestSize+1))
	if err != nil {
		return link.Plugin{}, err
	}
	var m struct {
		ID, Name, Version, Protocol    string
		Dependencies                   json.RawMessage
		Entry, Platform, Entries, Icon json.RawMessage
	}
	if len(raw) > maxManifestSize || json.Unmarshal(raw, &m) != nil || !externalID(m.ID) || strings.TrimSpace(m.Name) == "" || packageVersion(m.Version) == "" {
		return link.Plugin{}, errors.New("plugin.json 缺少有效的插件 ID、名称或版本")
	}
	deps, err := link.ParseDependencies(m.ID, m.Dependencies)
	if err != nil {
		return link.Plugin{}, err
	}
	switch m.Protocol {
	case "theme":
	case "", "jsonrpc", "stream":
		if target != "" {
			entry, err := selectEntry(target, m.Entry, m.Platform, m.Entries)
			if err != nil {
				return link.Plugin{}, err
			}
			if _, err := fs.Stat(z, prefix+entry); err != nil {
				return link.Plugin{}, fmt.Errorf("ZIP 缺少入口 %q", entry)
			}
		}
	default:
		return link.Plugin{}, fmt.Errorf("不支持的协议 %q", m.Protocol)
	}
	p := link.Plugin{ID: m.ID, Name: m.Name, Version: m.Version, Protocol: m.Protocol, Dependencies: deps}
	if m.Icon != nil {
		var name string
		if json.Unmarshal(m.Icon, &name) != nil || !fs.ValidPath(name) || !strings.EqualFold(path.Ext(name), ".png") {
			return link.Plugin{}, errors.New("请指定插件包内 PNG 图标的相对路径")
		}
		file, err := z.Open(prefix + name)
		if err != nil {
			return link.Plugin{}, err
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, link.MaxPluginIconSize+1))
		if err != nil {
			return link.Plugin{}, err
		}
		if _, err := link.DecodePluginIcon(data); err != nil {
			return link.Plugin{}, err
		}
		p.Icon = base64.StdEncoding.EncodeToString(data)
	}
	return p, nil
}

func extractArchive(ctx context.Context, src io.ReaderAt, size int64, dst string) error {
	reader := &archiveReader{ctx: ctx, src: src, remaining: 2 << 20}
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return err
	}
	prefix, err := archivePrefix(archive.File)
	if err != nil {
		return err
	}
	// Include local headers and data descriptors, but bound overlapping bodies.
	reader.remaining = size + 2<<20
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	dirs := make(map[string]string)
	for _, f := range archive.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, ok := strings.CutPrefix(f.Name, prefix)
		if !ok {
			return errors.New("ZIP 外层目录之外不能包含其他条目")
		}
		if name == "" {
			continue
		}
		dir, file := path.Split(name)
		// Create implicit directories exactly once. Mkdir (not MkdirAll)
		// also detects aliases on case- or normalization-insensitive volumes.
		parent := dst
		for part := range strings.SplitSeq(dir, "/") {
			if part == "" {
				continue
			}
			parent = filepath.Join(parent, part)
			key := strings.ToUpper(parent)
			if prev, exists := dirs[key]; exists {
				if prev != parent {
					return fmt.Errorf("ZIP 目录大小写冲突 %q", dir)
				}
				continue
			}
			if len(dirs) >= maxArchiveEntries {
				return errors.New("ZIP 目录过多")
			}
			if err := os.Mkdir(parent, 0700); err != nil {
				return err
			}
			dirs[key] = parent
		}
		if file != "" {
			if err := extractFile(f, filepath.Join(parent, file)); err != nil {
				return err
			}
		}
	}
	return nil
}

func extractFile(f *zip.File, dst string) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	mode := fs.FileMode(0600)
	if f.Mode()&0111 != 0 {
		mode = 0700
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	// Read through EOF for CRC and reject output beyond the declared size.
	n, err := io.Copy(out, io.LimitReader(in, int64(f.UncompressedSize64)+1))
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = zip.ErrFormat
	}
	return errors.Join(err, out.Close())
}

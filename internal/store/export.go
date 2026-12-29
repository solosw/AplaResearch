package store

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk/webasset"
)

// ExportPlugin writes a single-target ZIP for UpdateArchive. Discard dst on error.
func (s *Store) ExportPlugin(ctx context.Context, p Plugin, target string, dst io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if target != "linux-amd64" && target != "linux-arm64" {
		return fmt.Errorf("不支持的 SSH 插件平台 %q", target)
	}
	if !externalID(p.ID) || packageVersion(p.Version) == "" {
		return errors.New("无效的插件 ID 或版本")
	}
	lock, _, err := s.registry(false)
	if err != nil {
		return err
	}
	defer lock.Close()
	base, err := s.packageDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, p.ID)
	if err := directory(dir, false); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat("plugin.json")
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxManifestSize {
		return errors.New("plugin.json 必须是普通文件且不超过 1 MiB")
	}
	f, err := openExportFile(root, "plugin.json", info)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxManifestSize+1))
	f.Close()
	if err != nil {
		return err
	}
	var m struct {
		ID, Name, Version, Protocol    string
		Dependencies                   json.RawMessage
		Entry, Platform, Entries, Icon json.RawMessage
		Colors                         link.Theme
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	deps, err := link.ParseDependencies(m.ID, m.Dependencies)
	if err != nil {
		return err
	}
	if m.ID != p.ID || m.Version != p.Version || !slices.Equal(deps, p.Dependencies) || strings.TrimSpace(m.Name) == "" {
		return errors.New("插件清单已变更，请重新扫描")
	}
	var entry string
	switch m.Protocol {
	case "theme":
		if m.Entry != nil || m.Entries != nil || m.Platform != nil {
			return errors.New("主题不能声明可执行入口")
		}
		if err := m.Colors.Validate(); err != nil {
			return err
		}
	case "", "stream", "jsonrpc":
		entry, err = selectEntry(target, m.Entry, m.Platform, m.Entries)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("不支持的插件协议 %q", m.Protocol)
	}

	sources := make(map[string]fs.FileInfo)
	if entry != "" {
		if err := exportSources(ctx, root, entry, m.Entries, sources); err != nil {
			return err
		}
	}
	// Reuse the receiver's path, count and expanded-size checks before streaming.
	files := []*zip.File{{FileHeader: zip.FileHeader{Name: "plugin.json", UncompressedSize64: uint64(len(data))}}}
	iconPath, icon, err := ReadPluginIcon(dir, m.Icon)
	if err != nil {
		return err
	}
	if iconPath != "" {
		delete(sources, iconPath)
		files = append(files, &zip.File{FileHeader: zip.FileHeader{Name: iconPath, UncompressedSize64: uint64(len(icon))}})
	}
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		files = append(files, &zip.File{FileHeader: zip.FileHeader{Name: name, UncompressedSize64: uint64(sources[name].Size())}})
	}
	if _, err := archivePrefix(files); err != nil {
		return err
	}
	z := zip.NewWriter(&exportWriter{ctx, dst, link.MaxArchiveSize})
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		h := &file.FileHeader
		h.Method = zip.Deflate
		h.SetMode(0600)
		if h.Name == entry {
			h.SetMode(0700)
		}
		out, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		if h.Name == "plugin.json" {
			_, err = out.Write(data)
		} else if h.Name == iconPath {
			_, err = out.Write(icon)
		} else {
			err = exportFile(ctx, root, h, sources[h.Name], target, out)
		}
		if err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return ctx.Err()
}

func exportSources(ctx context.Context, root *os.Root, entry string, raw json.RawMessage, sources map[string]fs.FileInfo) error {
	var entries map[string]string
	if raw != nil {
		// selectEntry has already validated the mapping.
		_ = json.Unmarshal(raw, &entries)
	}
	dirs := 0
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || strings.Count(name, "/") >= 31 ||
				(!strings.HasPrefix(entry, name+"/") && !exportAssetDir(name)) {
				return fs.SkipDir
			}
			dirs++
			if dirs > maxArchiveEntries {
				return errors.New("ZIP 目录过多")
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if name != entry && !exportAsset(name, entries) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if len(sources)+1 >= maxArchiveEntries {
			return errors.New("ZIP 条目过多")
		}
		sources[name] = info
		return nil
	})
	if err == nil && sources[entry] == nil {
		return fmt.Errorf("未找到普通入口文件 %q", entry)
	}
	return err
}

// Only runtime files from packaging/copyPluginAssets belong in a remote install.
func exportAssetDir(name string) bool {
	base, _, _ := strings.Cut(name, "/")
	if base != "assets" && base != "static" && base != "dist" {
		return false
	}
	switch strings.ToLower(path.Base(name)) {
	case "config", "data", "logs", "history", "src", "bin", "agents":
		return false
	}
	return true
}

func exportAsset(name string, entries map[string]string) bool {
	for _, other := range entries {
		if strings.EqualFold(name, other) {
			return false
		}
	}
	nested := strings.Contains(name, "/")
	if strings.EqualFold(name, "vite.config.js") {
		return false
	}
	if nested && !exportAssetDir(path.Dir(name)) {
		return false
	}
	if strings.HasPrefix(name, "dist/") {
		return webasset.Valid(name)
	}
	ext := path.Ext(name)
	switch ext {
	case ".js", ".css", ".html", ".svg", ".png", ".jpg", ".webp", ".wasm":
		return true
	case ".json":
		// JSON can also hold credentials or user preferences. Only ship static
		// data and translation resources, never arbitrary configuration files.
		return nested && (path.Base(name) == "data.json" || strings.Contains(name, "/i18n/") || strings.Contains(name, "/locales/"))
	case ".jpeg", ".gif", ".ico", ".avif", ".woff", ".woff2", ".ttf", ".otf", ".mjs":
		return nested
	}
	return false
}

type exportWriter struct {
	ctx       context.Context
	dst       io.Writer
	remaining int64
}

func (w *exportWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(b)) > w.remaining {
		return 0, errors.New("ZIP 文件大小超限")
	}
	w.remaining -= int64(len(b))
	return w.dst.Write(b)
}

// Recheck the opened handle in case a file was replaced after discovery.
func openExportFile(root *os.Root, name string, expected fs.FileInfo) (*os.File, error) {
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, expected) || info.Size() != expected.Size() {
		f.Close()
		return nil, fmt.Errorf("插件文件已变更 %q", name)
	}
	return f, nil
}

func exportFile(ctx context.Context, root *os.Root, h *zip.FileHeader, expected fs.FileInfo, target string, out io.Writer) error {
	in, err := openExportFile(root, h.Name, expected)
	if err != nil {
		return err
	}
	defer in.Close()
	if h.Mode()&0111 != 0 {
		if err := checkNativeFile(in, h.Name, target); err != nil {
			return err
		}
	}
	size := int64(h.UncompressedSize64)
	n, err := io.Copy(&exportWriter{ctx, out, size}, io.LimitReader(in, size+1))
	if err != nil {
		return err
	}
	if n != size {
		return io.ErrUnexpectedEOF
	}
	return nil
}

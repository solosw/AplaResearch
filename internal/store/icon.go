package store

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk"
)

// ReadPluginIcon resolves an optional manifest icon inside its package. The
// packager and SSH exporter use the exact bytes validated here.
func ReadPluginIcon(dir string, raw json.RawMessage) (string, []byte, error) {
	if raw == nil {
		return "", nil, nil
	}
	var name string
	if !utf8.Valid(raw) || json.Unmarshal(raw, &name) != nil || !fs.ValidPath(name) || !strings.EqualFold(path.Ext(name), ".png") || len(name) > 1024 || strings.Count(name, "/") >= 32 {
		return "", nil, errors.New("请指定插件包内 PNG 图标的相对路径")
	}
	if err := directory(dir, false); err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	var info fs.FileInfo
	var local string
	for part := range strings.SplitSeq(name, "/") {
		if !sdk.ValidWindowsName(part) {
			return "", nil, errors.New("插件图标路径无效")
		}
		local = filepath.Join(local, part)
		info, err = root.Lstat(local)
		if err != nil {
			return "", nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", nil, errors.New("插件图标路径不能包含链接")
		}
	}
	if !info.Mode().IsRegular() || info.Size() > link.MaxPluginIconSize {
		return "", nil, errors.New("插件图标必须是大小不超过 32 KiB 的普通文件")
	}
	f, err := openExportFile(root, name, info)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, link.MaxPluginIconSize+1))
	if err != nil {
		return "", nil, err
	}
	if _, err := link.DecodePluginIcon(data); err != nil {
		return "", nil, err
	}
	return name, data, nil
}

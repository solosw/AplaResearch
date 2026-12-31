package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Apply the same path rules on every host, including Windows device names,
// alternate streams and aliases that Win32 would silently normalize.
func validName(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "/\\:<>\"|?*") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	stem, _, _ := strings.Cut(name, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	// A DOS short name can resolve to an unrelated long name on Windows.
	if _, n, ok := strings.Cut(stem, "~"); ok && n != "" && len(stem) <= 8 && strings.Trim(n, "0123456789") == "" {
		return false
	}
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return false
	}
	if strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT") {
		switch stem[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}

func childDir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !safeEntry(info) {
		return nil, errors.New("路径包含链接或非目录项")
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		child.Close()
		return nil, errors.New("目录已变化，请刷新后重试")
	}
	return child, nil
}

// Pin each directory before resolving the next name. Root alone also allows
// symlinks pointing inside the workspace, which the editor must not follow.
func parentDir(root *os.Root, rel string, exclude os.FileInfo) (*os.Root, string, error) {
	dir, err := root.OpenRoot(".")
	if err != nil {
		return nil, "", err
	}
	for {
		name, rest, more := strings.Cut(rel, "/")
		if !validName(name) {
			dir.Close()
			return nil, "", errors.New("请使用工作区相对路径，目录间用 / 分隔，不能包含保留名称或特殊字符")
		}
		if !more {
			return dir, name, nil
		}
		next, err := childDir(dir, name)
		dir.Close()
		if err != nil {
			return nil, "", err
		}
		// Compare identities so case and Unicode aliases cannot hide a descendant.
		if exclude != nil && exclude.IsDir() {
			info, err := next.Stat(".")
			if err != nil || os.SameFile(info, exclude) {
				next.Close()
				if err != nil {
					return nil, "", err
				}
				return nil, "", errors.New("不能把目录复制或移动到自身或其子目录中")
			}
		}
		dir, rel = next, rest
	}
}

func execute(root *os.Root, method string, p params) (any, error) {
	result, err := operate(root, method, p)
	switch {
	case err == nil:
		switch method {
		case "files.upload":
			if p.Final && !p.Abort {
				invalidateGit()
			}
		case "files.create", "files.write", "files.copy", "files.paste", "files.rename", "files.delete":
			invalidateGit()
		}
		return result, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, errors.New("文件或目录不存在，请刷新后重试")
	case errors.Is(err, fs.ErrExist):
		return nil, errors.New("目标已存在，请使用其他名称")
	case errors.Is(err, fs.ErrPermission):
		return nil, errors.New("权限不足，无法操作该文件或目录")
	default:
		return nil, fmt.Errorf("文件操作失败：%w", err)
	}
}

func operate(root *os.Root, method string, p params) (any, error) {
	if method == "files.upload" {
		return upload(root, p)
	}
	if method == "files.identify" {
		return identify(root, p.Paths)
	}
	if method == "files.search" {
		return search(root, p.Query)
	}
	if method == "files.list" && p.Path == "" {
		if p.Refresh {
			invalidateGit()
		}
		return list(root, root, "")
	}
	dir, name, err := parentDir(root, p.Path, nil)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	ok := map[string]bool{"ok": true}
	switch method {
	case "files.list":
		child, err := childDir(dir, name)
		if err != nil {
			return nil, err
		}
		defer child.Close()
		return list(root, child, p.Path)
	case "files.create":
		if p.Dir == nil {
			return nil, errors.New("请指定创建文件还是目录")
		}
		if *p.Dir {
			return ok, dir.Mkdir(name, 0755)
		}
		f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return nil, err
		}
		return ok, f.Close()
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !safeEntry(info) {
		// A concurrent atomic save can unlink the inode during Lstat.
		if method == "files.write" && info.Mode().IsRegular() {
			if current, err := dir.Lstat(name); err == nil && !os.SameFile(info, current) {
				return nil, errConflict
			}
		}
		return nil, errors.New("不支持链接或特殊文件")
	}
	switch method {
	case "files.read":
		doc, err := readText(dir, name, info)
		if p.ExternalFallback && (errors.Is(err, errLarge) || errors.Is(err, errBinary)) {
			return map[string]bool{"external": true}, nil
		}
		return doc, err
	case "files.write":
		return save(dir, name, info, p)
	case "files.copy", "files.rename", "files.paste":
		copying := method == "files.copy"
		destination := p.To
		if method == "files.paste" {
			if p.Destination == nil || p.Cut == nil {
				return nil, errors.New("请指定粘贴目录和操作类型")
			}
			copying = !*p.Cut
			// Do not clean untrusted input before parentDir checks each component.
			destination = name
			if *p.Destination != "" {
				destination = *p.Destination + "/" + name
			}
		}
		target, to, err := parentDir(root, destination, info)
		if err != nil {
			return nil, err
		}
		defer target.Close()
		var result any = ok
		if method == "files.paste" {
			if copying && destination == p.Path {
				to, err = copyName(target, name, info.IsDir())
				if err != nil {
					return nil, err
				}
			}
			result = map[string]string{"path": path.Join(*p.Destination, to)}
		}
		if _, err := target.Lstat(to); err == nil {
			return nil, fs.ErrExist
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if copying {
			return result, copyEntry(dir, name, info, target, to)
		}
		src, err := dir.Open(".")
		if err != nil {
			return nil, err
		}
		defer src.Close()
		dst, err := target.Open(".")
		if err != nil {
			return nil, err
		}
		defer dst.Close()
		return result, renameExclusive(src, name, dst, to)
	case "files.delete":
		// A single Remove also protects against a new child arriving after confirmation.
		if err := dir.Remove(name); err != nil {
			if info.IsDir() {
				return nil, fmt.Errorf("无法删除目录，请先确认目录为空（%w）", err)
			}
			return nil, err
		}
		return ok, nil
	}
	return nil, errors.New("未知文件操作")
}

type identifiedEntry struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	MIME string `json:"mime"`
}

func identify(root *os.Root, paths []string) (any, error) {
	if len(paths) == 0 || len(paths) > 64 {
		return nil, errors.New("请提供 1 至 64 个文件或目录")
	}
	items := make([]identifiedEntry, 0, len(paths))
	for _, path := range paths {
		if filepath.IsAbs(path) {
			// Rel cleans its input. Never collapse a traversal through a link.
			rel, err := filepath.Rel(root.Name(), path)
			if err != nil || filepath.Clean(path) != filepath.FromSlash(path) || !filepath.IsLocal(rel) {
				return nil, errors.New("只能识别当前工作区内的文件或目录")
			}
			path = filepath.ToSlash(rel)
		}
		dir, name, err := parentDir(root, path, nil)
		if err != nil {
			return nil, err
		}
		info, err := dir.Lstat(name)
		dir.Close()
		if err != nil {
			return nil, err
		}
		if !safeEntry(info) {
			return nil, errors.New("不支持链接或特殊文件")
		}
		item := identifiedEntry{Path: path, Name: name, Kind: "directory", MIME: "inode/directory"}
		if !info.IsDir() {
			item.Kind, item.Size = "file", info.Size()
			item.MIME, _, _ = strings.Cut(mime.TypeByExtension(filepath.Ext(name)), ";")
			if item.MIME == "" {
				item.MIME = "application/octet-stream"
			}
		}
		items = append(items, item)
	}
	return map[string]any{"items": items}, nil
}

type entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

func list(root, dir *os.Root, path string) (any, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries := []entry{}
	size := 0
	for {
		names, err := f.Readdirnames(128)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if !validName(name) {
				continue
			}
			info, err := dir.Lstat(name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !safeEntry(info) {
				continue
			}
			e := entry{name, info.IsDir()}
			b, _ := json.Marshal(e)
			size += len(b) + 1
			if size >= maxMessage {
				return nil, errors.New("目录项过多，编码后超过 1 MiB，无法完整列出")
			}
			entries = append(entries, e)
		}
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	result := map[string]any{"entries": entries}
	if path == "" {
		result["changes"] = true
		result["upload"] = true
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	if marks := gitDecorations(root, path, names); len(marks) > 0 {
		// Optional metadata must not prevent listing a large directory.
		if data, _ := json.Marshal(marks); size+len(data)+512 < maxMessage {
			result["decorations"] = marks
		}
	}
	return result, nil
}

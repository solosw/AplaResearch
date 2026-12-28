package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

const clientFileLimit = 128 << 10

var errClientFileChanged = errors.New("文件或所在目录已变化，请重新请求授权")

type clientFileParams struct {
	Path        string
	Content     *string
	Line, Limit *int
}

// Only inspect metadata until the user grants this specific operation. Do not
// retain file descriptors while a request is waiting or after it is dismissed.
func prepareClientFile(workspace, method string, raw json.RawMessage) (title, detail string, run func() (any, error), err error) {
	var p clientFileParams
	writing := method == "fs/write_text_file"
	if !writing && method != "fs/read_text_file" || len(raw) > 6*clientFileLimit+8192 || !utf8.Valid(raw) || json.Unmarshal(raw, &p) != nil {
		return "", "", nil, errors.New("无效的文件操作或参数过大")
	}
	if writing && runtime.GOOS == "windows" {
		return "", "", nil, errors.New("当前平台不支持 ACP 写入文件")
	}
	if writing {
		if p.Content == nil || p.Line != nil || p.Limit != nil || !clientText(*p.Content) || strings.ContainsRune(*p.Content, utf8.RuneError) {
			return "", "", nil, errors.New("仅支持 128 KiB 以内、不含敏感凭据的完整 UTF-8 文本")
		}
	} else if p.Content != nil || p.Line != nil && *p.Line < 1 || p.Limit != nil && *p.Limit < 0 {
		return "", "", nil, errors.New("读取行号须大于零，行数不能为负数")
	}
	if !filepath.IsAbs(workspace) || !filepath.IsAbs(p.Path) || filepath.Clean(p.Path) != p.Path || strings.ContainsRune(p.Path, utf8.RuneError) {
		return "", "", nil, errors.New("文件路径须为当前工作区内的规范绝对路径")
	}
	rel, err := filepath.Rel(workspace, p.Path)
	rel = filepath.ToSlash(rel)
	if err != nil || !validChangePath(rel) || !filepath.IsLocal(filepath.FromSlash(rel)) || strings.Count(rel, "/") > 32 {
		return "", "", nil, errors.New("文件必须位于当前工作区内")
	}
	components := strings.Split(rel, "/")
	for _, s := range components {
		if strings.HasPrefix(s, ".") || privateChangeName(s) || strings.TrimSpace(s) != s || strings.HasSuffix(s, ".") || runtime.GOOS == "windows" && strings.Contains(s, "~") {
			return "", "", nil, errors.New("不能访问隐藏、敏感或保留路径")
		}
	}
	dir, err := clientDirectory(workspace, components[:len(components)-1])
	if err != nil {
		return "", "", nil, err
	}
	defer dir.Close()
	parent, err := dir.Stat(".")
	if err != nil {
		return "", "", nil, errClientFileChanged
	}
	name := components[len(components)-1]
	before, err := dir.Lstat(name)
	if writing && errors.Is(err, os.ErrNotExist) {
		before = nil
	} else if err != nil || !before.Mode().IsRegular() || !changeEntry(before) || before.Size() > clientFileLimit {
		return "", "", nil, errors.New("仅可访问已存在、无链接且不超过 128 KiB 的普通文件")
	}
	title = "读取文件 · " + rel
	detail = "允许后会将文件内容发送给 Agent。\n" + p.Path
	if p.Line != nil {
		detail += fmt.Sprintf("\n从第 %d 行开始", *p.Line)
	}
	if p.Limit != nil {
		detail += fmt.Sprintf("\n最多 %d 行", *p.Limit)
	}
	if writing {
		title = "新建文件 · " + rel
		if before != nil {
			title = "覆盖文件 · " + rel
		}
		preview := *p.Content
		if len(preview) > 4096 {
			preview = preview[:4096]
			for !utf8.ValidString(preview) {
				preview = preview[:len(preview)-1]
			}
			preview += "\n…（仅显示开头，授权将写入全部内容）"
		}
		detail = fmt.Sprintf("%s\n将写入完整文件（%d 字节），请先核对路径和内容。\n\n%s", p.Path, len(*p.Content), preview)
	}
	var used atomic.Bool
	return title, detail, func() (any, error) {
		if used.Swap(true) {
			return nil, errors.New("本次文件授权已使用")
		}
		current, err := clientDirectory(workspace, components[:len(components)-1])
		if err != nil {
			return nil, err
		}
		defer current.Close()
		if info, err := current.Stat("."); err != nil || !os.SameFile(parent, info) {
			return nil, errClientFileChanged
		}
		var original *os.File
		var text string
		if before != nil {
			flags := changeReadFlags
			if writing {
				flags |= os.O_RDWR
			}
			if !clientSameEntry(current, name, before) {
				return nil, errClientFileChanged
			}
			original, err = current.OpenFile(name, flags, 0)
			if err != nil {
				return nil, errClientFileChanged
			}
			defer original.Close()
			if writing && lockFile(original) != nil {
				return nil, errClientFileChanged
			}
			if !clientUnchanged(current, name, original, before) {
				return nil, errClientFileChanged
			}
			data, err := io.ReadAll(io.LimitReader(original, clientFileLimit+1))
			if err != nil || int64(len(data)) != before.Size() || !clientUnchanged(current, name, original, before) {
				return nil, errClientFileChanged
			}
			text = string(data)
			if !clientText(text) {
				return nil, errors.New("不能访问二进制文件或包含敏感凭据的文本")
			}
		}
		if writing {
			if err := commitClientText(current, name, original, before, text, *p.Content); err != nil {
				return nil, err
			}
			return struct{}{}, nil
		}
		line := 1
		if p.Line != nil {
			line = *p.Line
		}
		if line != 1 || p.Limit != nil {
			text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
			lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			lines = lines[min(line-1, len(lines)):]
			if p.Limit != nil {
				lines = lines[:min(*p.Limit, len(lines))]
			}
			text = strings.Join(lines, "\n")
		}
		return map[string]string{"content": text}, nil
	}, nil
}

func clientText(s string) bool {
	return len(s) <= clientFileLimit && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !strings.Contains(s, "PRIVATE KEY-----") && !credential.MatchString(s)
}

func clientDirectory(workspace string, components []string) (*os.Root, error) {
	root, err := os.Lstat(workspace)
	if err != nil || !root.IsDir() || !changeEntry(root) {
		return nil, errClientFileChanged
	}
	dir, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, errClientFileChanged
	}
	if info, err := dir.Stat("."); err != nil || !os.SameFile(root, info) {
		dir.Close()
		return nil, errClientFileChanged
	}
	for _, part := range components {
		child := skillDirectory(dir, part)
		dir.Close()
		if child == nil {
			return nil, errors.New("目标目录必须已存在且不能包含链接")
		}
		dir = child
	}
	return dir, nil
}

func clientSameEntry(dir *os.Root, name string, before os.FileInfo) bool {
	entry, err := dir.Lstat(name)
	return err == nil && changeEntry(entry) && os.SameFile(before, entry)
}

func clientUnchanged(dir *os.Root, name string, f *os.File, before os.FileInfo) bool {
	info, err := f.Stat()
	return err == nil && info.Mode().IsRegular() && changeOpened(f, info) && os.SameFile(before, info) &&
		before.Size() == info.Size() && before.Mode() == info.Mode() && before.ModTime().Equal(info.ModTime()) &&
		clientSameChangeTime(before, info) && clientSameEntry(dir, name, before)
}

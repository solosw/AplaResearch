// Package workdocument restricts document access to ordinary workspace files.
package workdocument

import (
	"errors"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
)

const maxCopy = 640 << 10

var errPath = errors.New("只能访问当前工作区内的普通文档、图片或目录，不能包含链接或敏感路径")

func unsafeText(s string) bool {
	return s == "" || len(s) > 4096 || !utf8.ValidString(s) || strings.ContainsAny(s, "\u2028\u2029") || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) >= 0
}

// SSH hosts use POSIX paths even when the desktop runs on Windows.
func relative(workspace, value string, windows bool) (string, error) {
	if unsafeText(workspace) || unsafeText(value) {
		return "", errPath
	}
	if strings.HasPrefix(strings.ToLower(value), "file:") {
		u, err := url.Parse(value)
		if err != nil || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") || u.RawQuery != "" || u.Fragment != "" || !path.IsAbs(u.Path) || unsafeText(u.Path) {
			return "", errPath
		}
		value = u.Path
		if windows && len(value) > 3 && value[2] == ':' {
			value = value[1:]
		}
	}
	if windows {
		workspace = strings.ReplaceAll(workspace, "\\", "/")
		value = strings.ReplaceAll(value, "\\", "/")
	}
	if strings.HasPrefix(value, "//") || strings.HasPrefix(workspace, "//") || strings.Contains(value, "\\") {
		return "", errPath
	}
	if windows && len(value) > 2 && value[1] == ':' {
		if len(workspace) < 3 || !strings.EqualFold(value[:2], workspace[:2]) || value[2] != '/' {
			return "", errPath
		}
		value = value[2:]
		workspace = workspace[2:]
	} else if windows {
		if path.IsAbs(value) || len(workspace) < 3 || workspace[1] != ':' {
			return "", errPath
		}
		workspace = workspace[2:]
	}
	if !path.IsAbs(workspace) {
		return "", errPath
	}
	if path.IsAbs(value) {
		prefix := strings.TrimSuffix(path.Clean(workspace), "/") + "/"
		if !strings.HasPrefix(value, prefix) {
			return "", errPath
		}
		value = value[len(prefix):]
	}
	value = strings.TrimSuffix(strings.TrimPrefix(value, "./"), "/")
	if len(value) > 1024 || strings.Count(value, "/") > 32 {
		return "", errPath
	}
	for name := range strings.SplitSeq(value, "/") {
		lower := strings.ToLower(name)
		if name == "" || name[0] == '.' || strings.TrimRight(name, " .") != name || strings.ContainsAny(name, ":<>\"|?*") || !filepath.IsLocal(name) || strings.ContainsAny(name, "~") {
			return "", errPath
		}
		if strings.Contains(lower, "credential") || strings.Contains(lower, "secret") || strings.Contains(lower, "password") || strings.HasPrefix(lower, "token.") || strings.HasPrefix(lower, "id_rsa") || strings.HasPrefix(lower, "id_ed25519") {
			return "", errPath
		}
		switch lower {
		case "auth.json", "agents.json", "mcp.json", "kubeconfig", "id_ecdsa", "id_dsa":
			return "", errPath
		}
		switch path.Ext(lower) {
		case ".app", ".bundle", ".plugin", ".framework", ".workflow", ".pkg", ".action", ".prefpane", ".wdgt", ".env", ".pem", ".key", ".p12", ".pfx":
			return "", errPath
		}
	}
	return value, nil
}

// EditorPath normalizes an editor target without reading it on the desktop.
// The workspace provider must still verify the path on the originating host.
func EditorPath(workspace, value string, windows bool) (string, error) {
	return relative(workspace, value, windows)
}

func imageType(ext string) bool {
	switch ext {
	case ".png", ".jpeg", ".jpg", ".gif", ".webp":
		return true
	}
	return false
}

func textSource(ext string) bool {
	switch ext {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rb":
		return true
	}
	return false
}

func document(ext string) bool {
	switch ext {
	case ".txt", ".md", ".markdown", ".rst", ".csv", ".tsv", ".json", ".jsonl", ".yaml", ".yml", ".toml", ".xml", ".go", ".rs", ".c", ".cpp", ".h", ".hpp", ".java", ".kt", ".swift", ".vue", ".css", ".sql", ".diff", ".patch", ".pdf", ".docx", ".xlsx", ".pptx":
		return true
	}
	return imageType(ext) || runtime.GOOS != "windows" && textSource(ext)
}

// Pin directories and verify each opened identity. os.Root alone permits
// symlinks pointing elsewhere inside the same workspace.
func inspect(workspace, rel string) (*os.File, os.FileInfo, error) {
	info, err := os.Lstat(workspace)
	if err != nil || !info.IsDir() || !regular(info) {
		return nil, nil, errPath
	}
	dir, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, nil, errPath
	}
	defer func() { dir.Close() }()
	for {
		root, err := dir.Stat(".")
		if err != nil || !os.SameFile(root, info) {
			return nil, nil, errPath
		}
		name, rest, more := strings.Cut(rel, "/")
		info, err = dir.Lstat(name)
		if err != nil || !regular(info) {
			return nil, nil, errPath
		}
		if !more {
			if !info.IsDir() && !document(strings.ToLower(path.Ext(name))) {
				return nil, nil, errPath
			}
			f, err := dir.OpenFile(name, readFlags, 0)
			if err != nil {
				return nil, nil, errPath
			}
			current, err := f.Stat()
			if err != nil || !os.SameFile(info, current) || !regular(current) || !safeHandle(f, current) {
				f.Close()
				return nil, nil, errPath
			}
			return f, current, nil
		}
		if !info.IsDir() {
			return nil, nil, errPath
		}
		next, err := dir.OpenRoot(name)
		if err != nil {
			return nil, nil, errPath
		}
		dir.Close()
		dir = next
		rel = rest
	}
}

// OpenChecked pins a validated document or directory. The caller must close it.
func OpenChecked(workspace, value string) (*os.File, os.FileInfo, error) {
	rel, err := relative(workspace, value, runtime.GOOS == "windows")
	if err != nil {
		return nil, nil, err
	}
	return inspect(workspace, rel)
}

// Copy only accepts the exact normalized relative path shown by the desktop.
func Copy(workspace, value string) ([]byte, error) {
	rel, err := relative(workspace, value, runtime.GOOS == "windows")
	if err != nil || rel != value {
		return nil, errPath
	}
	f, info, err := inspect(workspace, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info.IsDir() {
		return nil, errors.New("远端目录不能作为文件打开")
	}
	if info.Size() < 0 || info.Size() > maxCopy {
		return nil, errors.New("SSH 文件临时副本上限为 640 KiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCopy+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, errors.New("文件读取失败或内容已变化")
	}
	return data, nil
}

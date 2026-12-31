package main

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// Send checked bytes, never a path that Chrome could reopen after replacement.
type uiFile struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Data string `json:"data"`
}

var uiPrivateName = regexp.MustCompile(`(?i)credential|passwd|password|secret|token|api[-_]?key|^id_(rsa|dsa|ecdsa|ed25519)|^cookies?(\.|$)|^login data|^wallet|^kubeconfig|[.](?:key|pem|pfx|p12|kdbx?|jks|env|sqlite3?|db|ppk|ovpn|keystore)$`)
var uiPrivateContent = regexp.MustCompile(`(?i)-----BEGIN [^-\r\n]{0,64}PRIVATE KEY-----|(?:api[-_]?key|passwd|password|authorization|secret|token|cookie|密码|令牌)["']?\s*[:=：]\s*\S|(?:bearer|basic)\s+[a-z0-9+/_=-]{8,}|(?:sk-|gh[pousr]_|github_pat_|AKIA)[a-z0-9_-]{12,}|[a-z]+://[^/\s:]+:[^/\s@]+@`)
var uiInvalidFile = errors.New("只能上传工作区内非隐藏、不含敏感信息的普通文件，禁止链接，合计不超过 8 MiB")

func uiUpload(workspace string, a fields) ([]uiFile, error) {
	paths, ok := a["files"].([]any)
	if !ok || len(paths) == 0 || len(paths) > 16 || !filepath.IsAbs(workspace) {
		return nil, uiInvalidFile
	}
	base, err := os.Lstat(workspace)
	if err != nil || !base.IsDir() {
		return nil, uiInvalidFile
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, uiInvalidFile
	}
	defer root.Close()
	if now, err := root.Stat("."); err != nil || !os.SameFile(base, now) {
		return nil, uiInvalidFile
	}
	remaining := 8 << 20
	var files []uiFile
	for _, raw := range paths {
		name, ok := raw.(string)
		if !ok || name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, uiInvalidFile
		}
		name = filepath.FromSlash(name)
		if filepath.Clean(name) != name {
			return nil, uiInvalidFile
		}
		if filepath.IsAbs(name) {
			name, err = filepath.Rel(workspace, name)
			if err != nil {
				return nil, uiInvalidFile
			}
		}
		if !filepath.IsLocal(name) || strings.ContainsAny(filepath.ToSlash(name), ":\\") {
			return nil, uiInvalidFile
		}
		data, err := uiReadFile(root, name, remaining)
		if err != nil {
			return nil, err
		}
		remaining -= len(data)
		kind := mime.TypeByExtension(filepath.Ext(name))
		if kind == "" {
			kind = http.DetectContentType(data)
		}
		files = append(files, uiFile{filepath.Base(name), strings.Split(kind, ";")[0], base64.StdEncoding.EncodeToString(data)})
	}
	return files, nil
}

func uiReadFile(root *os.Root, name string, remaining int) ([]byte, error) {
	parts := strings.Split(filepath.ToSlash(name), "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ".") || strings.Trim(part, " .") != part || uiPrivateName.MatchString(part) {
			return nil, uiInvalidFile
		}
		current, err := root.Lstat(part)
		if err != nil || current.Mode()&os.ModeSymlink != 0 {
			return nil, uiInvalidFile
		}
		if i < len(parts)-1 {
			if !current.IsDir() {
				return nil, uiInvalidFile
			}
			child, err := root.OpenRoot(part)
			if err != nil {
				return nil, uiInvalidFile
			}
			defer child.Close()
			if now, err := child.Stat("."); err != nil || !os.SameFile(current, now) {
				return nil, uiInvalidFile
			}
			root = child
			continue
		}
		if !current.Mode().IsRegular() || current.Size() > int64(remaining) {
			return nil, uiInvalidFile
		}
		f, err := root.Open(part)
		if err != nil {
			return nil, uiInvalidFile
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !os.SameFile(current, info) || !uiSingleLink(f, info) {
			return nil, uiInvalidFile
		}
		data, err := io.ReadAll(io.LimitReader(f, int64(remaining)+1))
		if err != nil || len(data) > remaining || uiPrivateContent.Match(data) {
			return nil, uiInvalidFile
		}
		return data, nil
	}
	return nil, uiInvalidFile
}

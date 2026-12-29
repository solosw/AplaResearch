// Package releases downloads plugin archives on the desktop, even for SSH workspaces.
package releases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk"
	"golang.org/x/mod/semver"
)

const latest = "https://github.com/solosw/AplaResearch/releases/latest/download/"
const maxIndexSize = 1 << 20

type Plugin struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description"`
	Dependencies []string `json:"dependencies,omitempty"`
	Icon         string   `json:"icon,omitempty"`
	Asset        string   `json:"asset"`
	SHA256       string   `json:"sha256"`
}

func (p Plugin) NewerThan(version string) bool {
	return semver.Compare("v"+strings.TrimPrefix(p.Version, "v"), "v"+strings.TrimPrefix(version, "v")) > 0
}

func (p Plugin) valid() bool {
	digest, err := hex.DecodeString(p.SHA256)
	return err == nil && len(digest) == sha256.Size && sdk.ValidPluginID(p.ID) && p.Asset == p.ID+".zip" && strings.TrimSpace(p.Name) != "" && semver.IsValid("v"+strings.TrimPrefix(p.Version, "v"))
}

func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "#\\") || strings.IndexFunc(raw, unicode.IsSpace) >= 0 || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return errors.New("请填写不带用户名、密码或片段的 HTTPS 下载链接")
	}
	return nil
}

// A release asset redirects to a signed storage URL. Never include the URL
// or user-provided query parameters in errors and notifications.
func fetch(ctx context.Context, address string, maxSize int64, dst io.Writer) error {
	if err := ValidateURL(address); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("下载地址无效")
	}
	client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 8 {
			return errors.New("重定向次数过多")
		}
		next.Header.Del("Referer")
		return ValidateURL(next.URL.String())
	}}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("下载失败，请检查 HTTPS 链接、网络和证书")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("下载失败（HTTP %d）", res.StatusCode)
	}
	limitErr := fmt.Errorf("下载文件超过 %d MiB", maxSize>>20)
	if res.ContentLength > maxSize {
		return limitErr
	}
	n, err := io.Copy(dst, io.LimitReader(res.Body, maxSize+1))
	if err != nil {
		return errors.New("下载中断，请检查网络与可用磁盘空间")
	}
	if n > maxSize {
		return limitErr
	}
	if n == 0 {
		return errors.New("下载文件为空")
	}
	return nil
}

func List(ctx context.Context) ([]Plugin, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var buf strings.Builder
	if err := fetch(ctx, latest+"plugins.json", maxIndexSize, &buf); err != nil {
		return nil, fmt.Errorf("无法读取官方插件列表，请确认最新 Release 已包含 plugins.json。%w", err)
	}
	return parseIndex(buf.String())
}

func parseIndex(data string) ([]Plugin, error) {
	var index struct {
		Plugins []struct {
			Plugin
			Dependencies json.RawMessage `json:"dependencies"`
		} `json:"plugins"`
	}
	if json.Unmarshal([]byte(data), &index) != nil || index.Plugins == nil {
		return nil, errors.New("官方插件列表格式无效")
	}
	seen := map[string]bool{}
	plugins := make([]Plugin, 0, len(index.Plugins))
	ids := make([]string, 0, len(index.Plugins))
	graph := make(map[string][]string, len(index.Plugins))
	for _, record := range index.Plugins {
		p := record.Plugin
		id := strings.ToLower(p.ID)
		if !p.valid() || seen[id] {
			return nil, errors.New("官方插件信息不完整或 ID 重复")
		}
		seen[id] = true
		deps, err := link.ParseDependencies(p.ID, record.Dependencies)
		if err != nil {
			return nil, fmt.Errorf("官方插件 %s 的依赖无效：%w", p.ID, err)
		}
		p.Dependencies = deps
		plugins = append(plugins, p)
		ids = append(ids, p.ID)
		graph[p.ID] = p.Dependencies
	}
	if _, err := link.DependencyOrder(ids, graph); err != nil {
		return nil, fmt.Errorf("官方插件依赖无效：%w", err)
	}
	return plugins, nil
}

// Download returns a closed, private temporary file owned by the caller.
func Download(ctx context.Context, address string, official *Plugin) (string, error) {
	if official != nil {
		if !official.valid() || link.ValidateDependencies(official.ID, official.Dependencies) != nil {
			return "", errors.New("官方插件记录无效，请刷新列表")
		}
		address = latest + official.Asset
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	f, err := os.CreateTemp("", "apla-plugin-*.zip")
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	err = fetch(ctx, address, link.MaxArchiveSize, io.MultiWriter(f, digest))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && official != nil && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), official.SHA256) {
		err = errors.New("官方 ZIP 校验失败，请刷新插件列表后重试")
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

package pages

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"aplaresearch/internal/store"
)

func (m *pluginManager) manageArchive(d *Desktop, req link.Request, source string) {
	if d.busy || d.active == nil || d.disconnected {
		return
	}
	w := d.active
	snapshot := d.connectionFor(w.client).snapshot
	drop, official := m.preview, m.selectedRelease
	var catalog []releases.Plugin
	if official != nil {
		catalog = m.catalog.plugins
	}
	// A URL may upgrade an installed editor even from the install form.
	blocked := map[string]string{}
	if source != "" && req.ID == "" {
		for _, session := range d.sessions {
			if session.client != w.client {
				continue
			}
			for _, e := range session.ui {
				if e.page != nil && e.page.editor != nil && e.page.editor.preventClose() {
					blocked[e.owner] = d.tr("请先完成文件操作并保存修改：", "Finish file operations and save changes in ") + session.path
				}
			}
		}
	}
	d.runManagement(w, req.Op, false, func() (*link.Snapshot, error) {
		path := drop.path
		if path == "" {
			var err error
			path, err = releases.Download(w.ctx, source, official)
			if err != nil {
				return nil, err
			}
			defer os.Remove(path)
		}
		data, err := readDroppedZIP(path)
		if err != nil {
			return nil, err
		}
		if drop.path != "" && sha256.Sum256(data) != drop.digest {
			return nil, errors.New("ZIP 文件已更改，请重新拖入并确认")
		}
		root, err := previewPlugin(w.ctx, data, snapshot.Platform, official)
		if err != nil {
			return nil, err
		}
		if req.ID != "" && root.ID != req.ID {
			return nil, errors.New("ZIP 与要更新的插件 ID 不符")
		}
		if message := blocked[root.ID]; message != "" {
			return nil, errors.New(message)
		}
		req.ID, req.ArchiveVersion = root.ID, root.Version
		if len(root.Dependencies) == 0 {
			return w.client.UpdateArchiveData(w.ctx, req, data)
		}
		if !snapshot.PluginDependencies {
			return nil, errors.New("当前内核不支持插件依赖，请升级内核后重试")
		}
		old := installedPlugin(snapshot.Plugins, root.ID)
		if old.ID != "" && !(releases.Plugin{Version: root.Version}).NewerThan(old.Version) {
			return nil, fmt.Errorf("插件 %s 已装版本 %s，所选版本必须更高", root.ID, old.Version)
		}
		if catalog == nil {
			catalog, err = releases.List(w.ctx)
			if err != nil {
				return nil, err
			}
		}
		deps, err := requiredDownloads(root, snapshot.Plugins, catalog)
		if err != nil {
			return nil, err
		}
		return w.installWithDependencies(req, data, snapshot.Platform, deps)
	})
}

func previewPlugin(ctx context.Context, data []byte, target string, official *releases.Plugin) (link.Plugin, error) {
	p, err := store.PreviewArchive(ctx, data, target)
	if err != nil {
		return link.Plugin{}, err
	}
	if official != nil && (p.ID != official.ID || p.Version != official.Version || !slices.Equal(p.Dependencies, official.Dependencies) || !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), official.SHA256)) {
		return link.Plugin{}, fmt.Errorf("插件 %s 的 ZIP 或清单与官方索引不一致，请刷新后重试", official.ID)
	}
	return p, nil
}

// An installed version can require different plugins from the latest release.
func requiredDownloads(root link.Plugin, installed []link.Plugin, catalog []releases.Plugin) ([]releases.Plugin, error) {
	available := make(map[string]releases.Plugin, len(catalog))
	graph := make(map[string][]string, len(catalog))
	for _, p := range catalog {
		available[p.ID] = p
		graph[p.ID] = p.Dependencies
	}
	for _, p := range installed {
		graph[p.ID] = p.Dependencies
	}
	graph[root.ID] = root.Dependencies
	order, err := link.DependencyOrder([]string{root.ID}, graph)
	if err != nil {
		return nil, fmt.Errorf("无法从官方列表补齐依赖：%w", err)
	}
	active := installedPlugin(installed, root.ID).Enabled
	var downloads []releases.Plugin
	for _, id := range order[:len(order)-1] {
		release, ok := available[id]
		if !ok {
			return nil, fmt.Errorf("依赖 %s 未在官方列表提供下载", id)
		}
		existing := installedPlugin(installed, id)
		if active && !existing.Enabled {
			return nil, fmt.Errorf("更新前请先停用 %s，或先安装并启用依赖 %s", root.ID, id)
		}
		if existing.ID == "" {
			downloads = append(downloads, release)
		}
	}
	return downloads, nil
}

func (w *workspaceSession) installWithDependencies(req link.Request, data []byte, target string, deps []releases.Plugin) (*link.Snapshot, error) {
	// Validate the entire download set before the first upload. Keep ZIPs on disk
	// and pin the exact bytes on reread so a substituted file cannot be installed.
	var paths []string
	for _, dep := range deps {
		path, err := releases.Download(w.ctx, "", &dep)
		if err != nil {
			return nil, fmt.Errorf("无法下载依赖 %s：%w", dep.ID, err)
		}
		defer os.Remove(path)
		buf, err := readDroppedZIP(path)
		if err != nil {
			return nil, err
		}
		if _, err := previewPlugin(w.ctx, buf, target, &dep); err != nil {
			return nil, fmt.Errorf("依赖 %s 无效：%w", dep.ID, err)
		}
		paths = append(paths, path)
	}
	var last *link.Snapshot
	var added []string
	failed := func(id string, err error) (*link.Snapshot, error) {
		if last == nil {
			return nil, fmt.Errorf("安装 %s 失败：%w", id, err)
		}
		return last, fmt.Errorf("安装 %s 失败，已保留依赖 %s。%w", id, strings.Join(added, ", "), err)
	}
	for i, dep := range deps {
		buf, err := readDroppedZIP(paths[i])
		if err != nil {
			return failed(dep.ID, err)
		}
		if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(buf)), dep.SHA256) {
			return failed(dep.ID, errors.New("依赖 ZIP 已更改"))
		}
		next, err := w.client.UpdateArchiveData(w.ctx, link.Request{Op: "dependency", ID: dep.ID, ArchiveVersion: dep.Version}, buf)
		if err != nil {
			return failed(dep.ID, err)
		}
		last = next
		added = append(added, dep.ID)
	}
	next, err := w.client.UpdateArchiveData(w.ctx, req, data)
	if err != nil {
		return failed(req.ID, err)
	}
	return next, nil
}

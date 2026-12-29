package pages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"golang.org/x/mod/semver"
)

// One per connection attempt. Never consult the active workspace during a dial.
type sshPluginSync struct {
	progressLabel string
	changed       int
}

func (s *sshPluginSync) run(ctx context.Context, client *link.Client, snap *link.Snapshot, progress func(string)) *link.Snapshot {
	target := snap.Platform
	if target != "linux-amd64" && target != "linux-arm64" {
		snap.Warning = strings.TrimSpace(snap.Warning + "\n无法确定 Linux 平台，未同步本机插件。")
		return snap
	}
	local, err := store.Open()
	if err != nil {
		snap.Warning = strings.TrimSpace(snap.Warning + "\n无法读取本机插件目录，未同步插件。")
		return snap
	}
	plugins, err := local.Plugins()
	warnings := []string{snap.Warning}
	if err != nil {
		warnings = append(warnings, "部分本机插件无法读取。"+err.Error())
	}
	installed := make(map[string]link.Plugin, len(snap.Plugins))
	graph := make(map[string][]string)
	for _, p := range snap.Plugins {
		installed[p.ID] = p
		graph[p.ID] = p.Dependencies
	}
	pending := make(map[string]store.Plugin)
	for _, p := range plugins {
		version := "v" + strings.TrimPrefix(p.Version, "v")
		if !semver.IsValid(version) {
			warnings = append(warnings, p.ID+" 的本机版本无效，已跳过。")
			continue
		}
		if old, ok := installed[p.ID]; ok {
			remote := "v" + strings.TrimPrefix(old.Version, "v")
			if !semver.IsValid(remote) {
				warnings = append(warnings, p.ID+" 的远端版本无法比较，已跳过。")
				continue
			}
			if semver.Compare(version, remote) <= 0 {
				continue
			}
			p.Enabled = old.Enabled
		}
		if len(p.Dependencies) > 0 && !snap.PluginDependencies {
			warnings = append(warnings, p.ID+" 未同步。请升级远端内核以支持插件依赖。")
			continue
		}
		pending[p.ID] = p
		graph[p.ID] = p.Dependencies
	}
	upload := func(p store.Plugin) (*link.Snapshot, error) {
		if p.Enabled {
			for _, dep := range p.Dependencies {
				if !installed[dep].Enabled {
					return nil, fmt.Errorf("远端依赖 %s 未启用。", dep)
				}
			}
		}
		if progress != nil {
			progress(fmt.Sprintf(s.progressLabel, p.ID))
		}
		return uploadSSHPlugin(ctx, client, local, p, target)
	}
	// Resolve roots separately so a broken chain cannot block unrelated uploads.
	for _, root := range plugins {
		if _, ok := pending[root.ID]; !ok {
			continue
		}
		order, err := link.DependencyOrder([]string{root.ID}, graph)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 未同步。%v", root.ID, err))
			continue
		}
		for _, id := range order {
			p, ok := pending[id]
			if !ok {
				continue
			}
			select {
			case <-ctx.Done():
				return snap
			case <-client.Done():
				return snap
			default:
			}
			delete(pending, id)
			next, err := upload(p)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s 未同步。%v", id, err))
				delete(graph, id)
				if id != root.ID {
					warnings = append(warnings, fmt.Sprintf("%s 未同步。依赖 %s 同步失败。", root.ID, id))
				}
				break
			}
			s.changed++
			snap = next
			clear(installed)
			for _, current := range snap.Plugins {
				installed[current.ID] = current
			}
		}
	}
	if snap.Warning != warnings[0] {
		warnings = append(warnings, snap.Warning)
	}
	snap.Warning = strings.TrimSpace(strings.Join(warnings, "\n"))
	return snap
}

func uploadSSHPlugin(ctx context.Context, client *link.Client, local *store.Store, p store.Plugin, target string) (*link.Snapshot, error) {
	f, err := os.CreateTemp("", "apla-sync-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(local.ExportPlugin(ctx, p, target, f), f.Close()); err != nil {
		return nil, err
	}
	return client.UpdateArchive(ctx, link.Request{Op: "sync", ID: p.ID, ArchiveVersion: p.Version, Enabled: p.Enabled}, f.Name())
}

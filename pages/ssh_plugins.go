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
	versions := make(map[string]string, len(snap.Plugins))
	for _, p := range snap.Plugins {
		versions[p.ID] = p.Version
	}
	for _, p := range plugins {
		select {
		case <-ctx.Done():
			return snap
		case <-client.Done():
			return snap
		default:
		}
		version := "v" + strings.TrimPrefix(p.Version, "v")
		if !semver.IsValid(version) {
			warnings = append(warnings, p.ID+" 的本机版本无效，已跳过。")
			continue
		}
		if installed, ok := versions[p.ID]; ok {
			remote := "v" + strings.TrimPrefix(installed, "v")
			if !semver.IsValid(remote) {
				warnings = append(warnings, p.ID+" 的远端版本无法比较，已跳过。")
				continue
			}
			if semver.Compare(version, remote) <= 0 {
				continue
			}
		}
		if progress != nil {
			progress(fmt.Sprintf(s.progressLabel, p.ID))
		}
		next, err := uploadSSHPlugin(ctx, client, local, p, target)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 未同步。%v", p.ID, err))
			continue
		}
		s.changed++
		snap = next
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

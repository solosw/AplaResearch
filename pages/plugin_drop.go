package pages

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"aplaresearch/internal/store"
)

type archivePreview struct {
	owner  *workspaceSession
	path   string
	plugin link.Plugin
	digest [sha256.Size]byte
	err    error
}

func readDroppedZIP(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > link.MaxArchiveSize {
		return nil, fmt.Errorf("请拖入非空的普通 ZIP 文件，大小不超过 %d MiB", link.MaxArchiveSize>>20)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("ZIP 文件已更改，请重新拖入")
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	var end [1]byte
	if n, err := f.Read(end[:]); n != 0 || err != io.EOF {
		return nil, errors.New("ZIP 文件已更改，请重新拖入")
	}
	return data, nil
}

func (p archivePreview) upload(req link.Request) (*link.Snapshot, error) {
	data, err := readDroppedZIP(p.path)
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(data) != p.digest {
		return nil, errors.New("ZIP 文件已更改，请重新拖入并确认")
	}
	return p.owner.client.UpdateArchiveData(p.owner.ctx, req, data)
}

func (m *pluginManager) dropHint(d *Desktop) W {
	if m.hoverZIP {
		return box(d.colors.Selection, 6, inset(8, 4, d.singleLine(d.tr("松开以检查插件 ZIP", "Release to inspect the plugin ZIP"), d.colors.Text)))
	}
	return d.singleLine(d.tr("也可直接拖入本地 ZIP，确认后安装或更新。", "Drop a local ZIP here to review and install or update it."), d.colors.Muted)
}

func (m *pluginManager) handleDrop(d *Desktop, pt dragPoint) {
	if d.busy || d.rpcBusy() || d.disconnected || d.active == nil || m.form.Op == "uninstall" {
		return
	}
	hover := pt.phase == "enter" || pt.phase == "over"
	if hover != m.hoverZIP {
		m.hoverZIP = hover
		d.invalidate()
	}
	if pt.phase != "drop" {
		return
	}
	if m.form.Op == "" {
		m.openForm(d, "install", "")
	}
	m.selectSource(d, "drop")
	d.invalidate()
	if len(pt.paths) != 1 || !filepath.IsAbs(pt.paths[0]) || !strings.EqualFold(filepath.Ext(pt.paths[0]), ".zip") {
		m.problem = d.tr("请一次拖入一个本地插件 ZIP。", "Drop one local plugin ZIP at a time.")
		return
	}
	var target string
	if e := d.connectionFor(d.client); e != nil && e.snapshot != nil {
		target = e.snapshot.Platform
	}
	result := archivePreview{path: pt.paths[0], owner: d.active}
	done := make(chan archivePreview, 1)
	m.pending = done
	go func() {
		data, err := readDroppedZIP(result.path)
		if err == nil {
			result.plugin, err = store.PreviewArchive(result.owner.ctx, data, target)
			if err == nil {
				result.digest = sha256.Sum256(data)
			}
		}
		result.err = err
		done <- result
		d.invalidate()
	}()
}

func (m *pluginManager) receiveDrop(d *Desktop) {
	select {
	case p := <-m.pending:
		m.pending = nil
		if p.owner != d.active || d.disconnected {
			m.closeForm(d)
			return
		}
		if p.err != nil {
			m.problem = p.err.Error()
			return
		}
		id := p.plugin.ID
		old := installedPlugin(d.plugins, id)
		switch {
		case m.form.ID != "" && m.form.ID != id:
			m.problem = d.tr("拖入的插件 ID 与要更新的插件不符。", "The ZIP has a different plugin ID.")
		case old.ID != "" && !(releases.Plugin{Version: p.plugin.Version}).NewerThan(old.Version):
			m.problem = fmt.Sprintf(d.tr("已安装 %s，所选版本 %s 必须更高。", "Installed %s. Selected version %s must be newer."), old.Version, p.plugin.Version)
		default:
			if old.ID != "" {
				m.form.Op, m.form.ID = "update", id
			}
			m.preview = p
		}
	default:
	}
}

package pages

import (
	"slices"
	"strings"
	"time"

	"aplaresearch/internal/link"
)

// Owned by a single desktop window. Never persist a browser URL, session
// credential or pending operation. A fresh dial must authenticate normally.
type offlinePages struct {
	fingerprint, root, platform string
	entries                     []*uiEntry
	until                       time.Time
	timer                       *time.Timer
}

// A confirmed disconnect must close workers while RPC is still available.
func (d *Desktop) disconnect(client *link.Client) {
	if d.connectionFor(client) == nil {
		return
	}
	d.clientMu.Lock()
	d.reconnecting = client
	d.clientMu.Unlock()
	d.busy, d.managing = true, client
	d.progress = d.tr("正在断开…", "Disconnecting…")
	wait := d.closeWorkers(func(p *pluginPage) bool { return p.session.client == client })
	go func() {
		wait()
		client.Close()
	}()
}

func (d *Desktop) keepOffline(e *desktopEndpoint) {
	s := e.snapshot
	if e.client == d.reconnecting || !strings.HasPrefix(e.name, sshPrefix) || e.fingerprint == "" || s == nil || !s.PageLeases || s.Root == "" {
		return
	}
	// An inactive window can go several minutes without a frame.
	lost := time.Now()
	if at := e.lostAt.Load(); at != nil {
		lost = *at
	}
	until := lost.Add(5 * time.Minute)
	if !time.Now().Before(until) {
		return
	}
	if e.client == d.client {
		d.display(nil, nil) // save selection and hide native views before moving them
	}
	pending := &offlinePages{fingerprint: e.fingerprint, root: s.Root, platform: s.Platform, until: until}
	var stop []func()
	for _, w := range d.sessions {
		if w.client != e.client || w.path == "" {
			continue
		}
		w.ui = slices.DeleteFunc(w.ui, func(entry *uiEntry) bool {
			p := entry.page
			if !entry.canBackground() {
				return false
			}
			p.binding.Store(nil)
			pending.entries = append(pending.entries, entry)
			if p.native != nil {
				stop = append(stop, p.native.Close)
			}
			stop = append(stop, p.server.Close)
			return true
		})
	}
	if len(stop) == 0 {
		return
	}
	if d.offline == nil {
		d.offline = make(map[string]*offlinePages)
	}
	// Stop JS workers, HTTP and heartbeats even if Gio does not draw a frame. Only the
	// window goroutine touches native views and the offline collection.
	pending.timer = time.AfterFunc(time.Until(pending.until), func() {
		for _, closeMount := range stop {
			closeMount()
		}
		d.invalidate()
	})
	d.offline[e.name] = pending
}

func (d *Desktop) discardOffline(endpoint string) {
	pending := d.offline[endpoint]
	delete(d.offline, endpoint)
	pending.timer.Stop()
	for _, entry := range pending.entries {
		entry.page.close()
	}
}

func (d *Desktop) restoreOffline(e *desktopEndpoint) {
	pending := d.offline[e.name]
	if pending == nil {
		return
	}
	s := e.snapshot
	if pending.fingerprint != e.fingerprint || pending.root != s.Root || pending.platform != s.Platform ||
		!s.PageLeases || !time.Now().Before(pending.until) || !pending.timer.Stop() {
		d.discardOffline(e.name)
		return
	}
	delete(d.offline, e.name)
	for _, entry := range pending.entries {
		p := entry.page
		w := d.sessionFor(e.client, p.session.path)
		old := (*p.session.uiSources.Load())[p.owner]
		if w == nil || !slices.Contains(s.OpenWorkspaces, w.path) || findUI(w.ui, entry.key) != nil ||
			old == nil || !p.server.KeepingAlive() {
			p.close()
			continue
		}
		if current := (*w.uiSources.Load())[p.owner]; current == nil || !current.Equal(*old) {
			p.close()
			continue
		}
		w.ui = append(w.ui, entry)
		p.server.SetTheme(d.vue.theme)
		p.bindServer(w, true)
	}
	if d.client == e.client {
		d.switchUI()
	}
}

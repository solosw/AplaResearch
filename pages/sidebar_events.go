package pages

import (
	"context"
	"slices"
	"strings"

	"aplaresearch/internal/link"
)

type sidebarItem struct {
	Plugin, ID, Title, Folder string
	Active, Disabled          bool
}

type sidebarReply struct {
	plugin, folder string
	items          []link.SidebarButton
	source         context.Context
	activation     context.Context
	title, text    string
	err            error
}

type sidebarSource struct {
	plugin  link.Plugin
	entry   link.Sidebar
	ctx     context.Context
	cancel  context.CancelFunc
	loading map[string]bool
}

// One generation owns its own response queue. Workers never touch the UI cache.
type sidebarState struct {
	client         *link.Client
	buttons        []sidebarItem
	providers      []string
	sources        map[string]*sidebarSource
	ctx            context.Context
	cancel         context.CancelFunc
	replies        chan sidebarReply
	slots          chan struct{}
	folders        map[string]map[string][]sidebarItem
	active, hidden sidebarItem
	activation     context.Context
	stopActivation context.CancelFunc
	title, text    string
}

func (d *Desktop) eventsFor(w *workspaceSession) *sidebarState {
	if w == nil || w == d.active {
		return &d.events
	}
	return &w.events
}

func (d *Desktop) clearSidebar() { d.stopSessionSidebar(d.active) }

func (d *Desktop) stopSessionSidebar(w *workspaceSession) {
	e := d.eventsFor(w)
	if e.cancel != nil {
		e.cancel()
	}
	*e = sidebarState{}
}

func (e *sidebarState) activating() bool {
	return e.activation != nil && e.activation.Err() == nil
}

func (d *Desktop) sidebarRunning(w *workspaceSession) bool {
	e := d.eventsFor(w)
	if e.activating() {
		return true
	}
	// Older cores resolve sidebar.items against the current directory too.
	if w != nil && len(e.sources) != 0 {
		endpoint := d.connectionFor(w.client)
		if endpoint != nil && (endpoint.snapshot == nil || endpoint.snapshot.OpenWorkspaces == nil) {
			for _, source := range e.sources {
				if len(source.loading) > 0 {
					return true
				}
			}
		}
	}
	return false
}

func (d *Desktop) syncSidebar(s *link.Snapshot) { d.syncSessionSidebar(d.active, s) }

func (d *Desktop) syncSessionSidebar(w *workspaceSession, s *link.Snapshot) {
	e := d.eventsFor(w)
	client := d.client
	if w != nil {
		client = w.client
	}
	if client == nil || len(s.Sidebars) == 0 {
		d.stopSessionSidebar(w)
		return
	}
	if e.client != client || e.ctx == nil || sessionFromContext(e.ctx) != w {
		d.stopSessionSidebar(w)
		e.client = client
		d.startSidebar(w)
	}
	// Keep outstanding requests and cached results for unchanged plugins.
	previous := e.sources
	e.sources = make(map[string]*sidebarSource)
	e.buttons, e.providers = nil, nil
	for _, entry := range s.Sidebars {
		i := slices.IndexFunc(s.Plugins, func(p link.Plugin) bool { return p.ID == entry.Plugin && p.Enabled && p.Protocol == "jsonrpc" })
		if i < 0 {
			continue
		}
		source := previous[entry.Plugin]
		if source == nil || source.plugin != s.Plugins[i] || source.entry.Folders != entry.Folders || !slices.Equal(source.entry.Buttons, entry.Buttons) {
			entry.Buttons = slices.Clone(entry.Buttons)
			source = &sidebarSource{plugin: s.Plugins[i], entry: entry, loading: make(map[string]bool)}
			source.ctx, source.cancel = context.WithCancel(e.ctx)
		}
		e.sources[entry.Plugin] = source
		for _, b := range entry.Buttons {
			e.buttons = append(e.buttons, sidebarItem{Plugin: entry.Plugin, ID: b.ID, Title: b.Title})
		}
		if entry.Folders {
			e.providers = append(e.providers, entry.Plugin)
		}
	}
	for plugin, old := range previous {
		if e.sources[plugin] != old {
			old.cancel()
			for _, folder := range e.folders {
				delete(folder, plugin)
			}
			if e.active.Plugin == plugin || e.hidden.Plugin == plugin {
				e.clearActivation()
			}
		}
	}
}

func (d *Desktop) startSidebar(w *workspaceSession) {
	e := d.eventsFor(w)
	ctx := d.ctx
	if w != nil {
		ctx = w.bind(w.ctx)
	}
	e.ctx, e.cancel = context.WithCancel(ctx)
	e.replies = make(chan sidebarReply, 8)
	e.slots = make(chan struct{}, 4)
	e.folders = make(map[string]map[string][]sidebarItem)
}

func (d *Desktop) refreshSidebar() {
	e := &d.events
	if e.cancel == nil {
		return
	}
	if d.sidebarRunning(d.active) {
		d.notify("当前工作区的插件任务正在运行，请在完成后刷新。", false)
		return
	}
	e.cancel()
	e.clearActivation()
	d.startSidebar(d.active)
	for _, source := range e.sources {
		source.ctx, source.cancel = context.WithCancel(e.ctx)
		clear(source.loading)
	}
}

func (d *Desktop) sidebarButtons() []sidebarItem {
	e := &d.events
	for i, item := range e.buttons {
		e.buttons[i].Active = e.active.Folder == "" && e.active.Plugin == item.Plugin && e.active.ID == item.ID
	}
	return e.buttons
}

func (d *Desktop) sessionItems(w *workspaceSession) []sidebarItem {
	if w == nil || w.client != d.eventsFor(w).client || d.sessionChanging(w) {
		return nil
	}
	return d.sidebarItems(d.eventsFor(w), w.path)
}

func (d *Desktop) folderItems(path string) []sidebarItem {
	if d.active != nil {
		return d.sessionItems(d.sessionFor(d.client, path))
	}
	if d.events.client != d.client {
		return nil
	}
	return d.sidebarItems(&d.events, path)
}

func (d *Desktop) sidebarItems(e *sidebarState, path string) []sidebarItem {
	if path == "" || len(e.providers) == 0 {
		return nil
	}
	folder := e.folders[path]
	if folder == nil {
		folder = make(map[string][]sidebarItem)
		e.folders[path] = folder
	}
	// The UI swaps sidebar states on focus changes. Capture only stable values.
	client, slots, replies, invalidate := e.client, e.slots, e.replies, d.invalidate
	for _, plugin := range e.providers {
		source := e.sources[plugin]
		if _, ok := folder[plugin]; ok || source == nil || source.loading[path] {
			continue
		}
		source.loading[path] = true
		ctx := source.ctx
		go func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			var result struct{ Items []link.SidebarButton }
			err := client.Call(ctx, plugin, "sidebar.items", map[string]string{"folder": path}, &result)
			select {
			case replies <- sidebarReply{plugin: plugin, source: ctx, folder: path, items: result.Items, err: err}:
				invalidate()
			case <-ctx.Done():
			}
		}()
	}
	// Keep provider order stable even if responses arrive in reverse order.
	var items []sidebarItem
	for _, plugin := range e.providers {
		for _, item := range folder[plugin] {
			item.Active = e.active.Folder == path && e.active.Plugin == plugin && e.active.ID == item.ID
			items = append(items, item)
		}
	}
	if len(folder) < len(e.providers) {
		items = append(items, sidebarItem{Folder: path, Title: "正在加载…", Disabled: true})
	}
	return items
}

// Hiding the panel leaves the action and its result with the session.
func (d *Desktop) returnToWorkspace() {
	d.clearPicker()
	e := &d.events
	if e.active.Plugin != "" {
		e.hidden, e.active = e.active, sidebarItem{}
	}
	d.revealWorkspace()
}

func (e *sidebarState) clearActivation() {
	if e.stopActivation != nil {
		e.stopActivation()
	}
	e.activation, e.stopActivation = nil, nil
	e.active, e.hidden = sidebarItem{}, sidebarItem{}
	e.title, e.text = "", ""
}

func (d *Desktop) activateSessionItem(w *workspaceSession, item sidebarItem) {
	if w == nil || item.Disabled || d.sessionFor(w.client, w.path) != w {
		return
	}
	d.focusSession(w)
	if d.active == w {
		d.activateSidebar(item)
	}
}

func (d *Desktop) activateSidebar(item sidebarItem) {
	e := &d.events
	if item.Disabled || e.client == nil || e.client != d.client || e.sources[item.Plugin] == nil {
		return
	}
	kind, folder, available := "button", d.workspace, e.buttons
	if item.Folder != "" {
		kind, folder, available = "item", item.Folder, e.folders[item.Folder][item.Plugin]
	}
	if !slices.ContainsFunc(available, func(i sidebarItem) bool { return i.Plugin == item.Plugin && i.ID == item.ID }) {
		return
	}
	if d.sessionChanging(d.active) {
		d.notify("内核正在切换工作区，请稍后再试。", false)
		return
	}
	d.clearPicker()
	d.revealWorkspace()
	// Reopening the hidden item must not issue the same plugin command twice.
	wasHidden := e.hidden.Plugin != ""
	if wasHidden {
		e.active, e.hidden = e.hidden, sidebarItem{}
		d.invalidate()
	}
	same := e.active.Plugin == item.Plugin && e.active.ID == item.ID && e.active.Folder == item.Folder
	if e.activating() || (wasHidden && same) {
		if !same {
			d.notify("「"+e.active.Title+"」正在运行，请在完成后再打开「"+item.Title+"」。", false)
		}
		return
	}
	e.clearActivation()
	e.activation, e.stopActivation = context.WithCancel(e.sources[item.Plugin].ctx)
	e.active, e.title, e.text = item, item.Title, "正在加载…"
	ctx, client, replies, invalidate := e.activation, e.client, e.replies, d.invalidate
	go func() {
		var result struct{ Title, Text string }
		err := client.Call(ctx, item.Plugin, "sidebar.activate", map[string]string{"folder": folder, "id": item.ID, "kind": kind}, &result)
		select {
		case replies <- sidebarReply{plugin: item.Plugin, activation: ctx, title: result.Title, text: result.Text, err: err}:
			invalidate()
		case <-ctx.Done():
		}
	}()
	d.invalidate()
}

func (d *Desktop) processSidebar() {
	if d.events.client == d.client {
		d.drainSidebar(&d.events)
	}
	for _, w := range d.allSessions() {
		if w != d.active && w.events.client == w.client {
			d.drainSidebar(&w.events)
		}
	}
}

func (d *Desktop) drainSidebar(e *sidebarState) {
	for {
		select {
		case r := <-e.replies:
			if r.source != nil && r.source.Err() != nil {
				continue
			}
			if r.activation != nil {
				if e.activation != r.activation {
					continue
				}
				e.stopActivation()
				if r.err != nil {
					e.text = r.err.Error()
				} else {
					if strings.TrimSpace(r.title) != "" {
						e.title = r.title
					}
					e.text = r.text
				}
			} else {
				if source := e.sources[r.plugin]; source != nil {
					delete(source.loading, r.folder)
				}
				var items []sidebarItem
				if r.err == nil {
					seen := make(map[string]bool)
					for _, i := range r.items {
						if strings.TrimSpace(i.ID) == "" || strings.TrimSpace(i.Title) == "" || seen[i.ID] {
							continue
						}
						seen[i.ID] = true
						items = append(items, sidebarItem{Plugin: r.plugin, ID: i.ID, Title: i.Title, Folder: r.folder})
					}
				}
				e.folders[r.folder][r.plugin] = items
			}
			if r.err != nil {
				d.notify(r.plugin+" · "+r.err.Error(), true)
			}
		default:
			return
		}
	}
}

func (d *Desktop) sidebarResult() (title, text string) {
	if d.events.active.Plugin == "" {
		return "", ""
	}
	return d.events.title, d.events.text
}

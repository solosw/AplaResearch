package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"aplaresearch/internal/link"
)

type sidebarItem struct {
	Plugin, ID, Title, TitleEn, Folder, Icon string
	UpdatedAt                                int64
	Pinned, workspaceMenu, customMenu        bool
	doubleClick                              *itemAction
	Active, Disabled                         bool
	registered                               *folderEntry
	menu                                     *itemMenu
}

func (d *Desktop) sidebarText(title, titleEn string) string {
	if titleEn != "" {
		return d.tr(title, titleEn)
	}
	return title
}

func (d *Desktop) sidebarItemTitle(item sidebarItem) string {
	return d.sidebarText(item.Title, item.TitleEn)
}

// A sidebar action may open a page instead of returning text. Preserve the active
// editor until its own callback tells us where the result belongs.
type sidebarListKey struct{}

type sidebarTargetKey struct{}
type sidebarTarget struct {
	tool   string
	opened bool
}

type sidebarListItem struct {
	ID, Title, TitleEn, Icon     string
	UpdatedAt                    int64
	Pinned                       bool
	Placement, Menu, DoubleClick string
	Actions                      json.RawMessage
}

// Keep legacy rows readable when their optional commands are malformed.
func (i sidebarListItem) item(plugin, folder string) (sidebarItem, error) {
	item := sidebarItem{Plugin: plugin, ID: i.ID, Title: i.Title, Folder: folder}
	menu, err := parseItemMenu(i.Actions)
	if err != nil {
		return item, err
	}
	invalid := errors.New("无效的工作区子项信息")
	if i.TitleEn != "" && !validUITitle(i.TitleEn) || i.Icon != "" && !validUIID(i.Icon) || i.UpdatedAt < 0 {
		return item, invalid
	}
	if i.Placement != "" && (i.Placement != "workspaceMenu" || menu != nil || !validUITitle(i.Title) || !validUIID(i.ID)) {
		return item, invalid
	}
	if menu != nil && (!validSettingText(i.ID) || !validSettingText(i.Title)) || i.Menu != "" && (i.Menu != "custom" || menu == nil) {
		return item, invalid
	}
	if i.DoubleClick != "" {
		if menu == nil {
			return item, invalid
		}
		n := slices.IndexFunc(menu.actions, func(a itemAction) bool { return a.id == i.DoubleClick })
		if n < 0 {
			return item, invalid
		}
		item.doubleClick = &menu.actions[n]
	}
	item.TitleEn, item.Icon, item.Pinned, item.UpdatedAt = i.TitleEn, i.Icon, i.Pinned, i.UpdatedAt
	item.menu, item.customMenu, item.workspaceMenu = menu, i.Menu == "custom", i.Placement == "workspaceMenu"
	return item, nil
}

type sidebarActionCall struct {
	plugin string
	ctx    context.Context
	cancel context.CancelFunc
}

type sidebarReply struct {
	plugin, folder string
	items          []sidebarListItem
	action         *sidebarActionCall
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
	stale   bool
}

// One generation owns its own response queue. Workers never touch the UI cache.
type sidebarState struct {
	client         *link.Client
	buttons        []sidebarItem
	tabs           []*uiEntry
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
	action         *sidebarActionCall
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
	if w != nil && len(w.folders.entries) != 0 {
		d.removeFolderEntries(w, "", nil)
	}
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
	if e.activating() || e.action != nil {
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
	// Open folders can also receive actions from a business call without a
	// static sidebar declaration. They share this queue with legacy actions.
	if client == nil || len(s.Sidebars) == 0 && (w == nil || w.path == "") {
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
	e.buttons, e.providers, e.tabs = nil, nil, nil
	for _, entry := range s.Sidebars {
		i := slices.IndexFunc(s.Plugins, func(p link.Plugin) bool { return p.ID == entry.Plugin && p.Enabled && p.Protocol == "jsonrpc" })
		if i < 0 {
			continue
		}
		source := previous[entry.Plugin]
		if source == nil || !source.plugin.Equal(s.Plugins[i]) || source.entry.Folders != entry.Folders || !slices.Equal(source.entry.Buttons, entry.Buttons) || (w != nil && !w.currentUISource(source.ctx, entry.Plugin)) {
			entry.Buttons = slices.Clone(entry.Buttons)
			source = &sidebarSource{plugin: s.Plugins[i], entry: entry, loading: make(map[string]bool)}
			ctx := e.ctx
			if w != nil {
				ctx = w.bind(ctx)
			}
			source.ctx, source.cancel = context.WithCancel(ctx)
		}
		e.sources[entry.Plugin] = source
		for _, b := range entry.Buttons {
			if b.Region == "tab" {
				if w != nil && w.path != "" {
					e.tabs = append(e.tabs, &uiEntry{UIItem: UIItem{ID: b.ID, Title: b.Title}, titleEn: b.TitleEn, owner: entry.Plugin, key: uiKey(w, entry.Plugin, b.ID), region: UITab})
				}
				continue
			}
			e.buttons = append(e.buttons, sidebarItem{Plugin: entry.Plugin, ID: b.ID, Title: b.Title, TitleEn: b.TitleEn, Icon: b.Icon})
		}
		if entry.Folders {
			e.providers = append(e.providers, entry.Plugin)
		}
	}
	for plugin, old := range previous {
		if e.sources[plugin] != old {
			old.cancel()
			if e.action != nil && e.action.ctx.Err() != nil {
				e.stopAction()
			}
			for _, folder := range e.folders {
				delete(folder, plugin)
			}
			if e.active.Plugin == plugin && e.active.registered == nil || e.hidden.Plugin == plugin && e.hidden.registered == nil {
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
		d.notify(d.tr("当前工作区的插件任务正在运行，请在完成后刷新。", "Plugin task running. Refresh when it finishes."), false)
		return
	}
	e.cancel()
	e.clearActivation()
	d.startSidebar(d.active)
	for _, source := range e.sources {
		source.ctx, source.cancel = context.WithCancel(e.ctx)
		clear(source.loading)
		source.stale = false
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
		ctx := context.WithValue(source.ctx, sidebarListKey{}, true)
		go func() {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			var result struct{ Items []sidebarListItem }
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
			item.Active = e.active.registered == nil && e.active.Folder == path && e.active.Plugin == plugin && e.active.ID == item.ID
			items = append(items, item)
		}
	}
	if len(folder) < len(e.providers) {
		items = append(items, sidebarItem{Folder: path, Title: d.tr("正在加载…", "Loading…"), Disabled: true})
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
	if w == nil || item.Disabled || item.Folder == "" || item.Folder != w.path || d.sessionFor(w.client, w.path) != w {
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
	d.runSidebar(item, e.sources[item.Plugin].ctx, "sidebar.activate", kind, folder)
}

func (d *Desktop) runSidebar(item sidebarItem, source context.Context, method, kind, folder string) {
	e := &d.events
	if d.sessionChanging(d.active) {
		d.notify(d.tr("内核正在切换工作区，请稍后再试。", "Switching workspaces. Try again shortly."), false)
		return
	}
	if e.action != nil {
		d.notify(d.tr("子项操作正在运行，请稍后再试。", "Action in progress. Try again shortly."), false)
		return
	}
	d.clearPicker()
	deferResult := kind == "button" || kind == "item" && item.registered == nil
	if !deferResult || d.settings || d.active == nil {
		d.revealWorkspace()
	}
	// Restore hidden results. A completed directory action is a repeatable command.
	wasHidden := e.hidden.Plugin != ""
	if wasHidden {
		e.active, e.hidden = e.hidden, sidebarItem{}
		d.invalidate()
	}
	same := e.active.registered == item.registered && e.active.Plugin == item.Plugin && e.active.ID == item.ID && e.active.Folder == item.Folder
	if e.activating() || (wasHidden && same && kind != "action") {
		if wasHidden && same {
			d.revealWorkspace()
		}
		if !same {
			d.notify(fmt.Sprintf(d.tr("「%s」正在运行，请在完成后再打开「%s」。", "Wait for “%s” to finish before opening “%s”."), d.sidebarItemTitle(e.active), d.sidebarItemTitle(item)), false)
		}
		return
	}
	e.clearActivation()
	if deferResult {
		source = context.WithValue(source, sidebarTargetKey{}, &sidebarTarget{tool: d.tool})
	}
	e.activation, e.stopActivation = context.WithCancel(source)
	e.active, e.title, e.text = item, d.sidebarItemTitle(item), d.tr("正在加载…", "Loading…")
	d.callSidebar(e, e.activation, method, map[string]string{"folder": folder, "id": item.ID, "kind": kind}, sidebarReply{plugin: item.Plugin, activation: e.activation})
}

func (e *sidebarState) refreshItems(folder, plugin string) {
	// An overlapping list reply predates the change.
	delete(e.folders[folder], plugin)
	if source := e.sources[plugin]; source != nil && source.loading[folder] {
		source.stale = true
	}
}

func (e *sidebarState) stopAction() {
	e.action.cancel()
	e.action = nil
}

// Extra commands use the item's session without focusing it or replacing a
// visible or hidden sidebar result. Only the current menu can dispatch them.
func (d *Desktop) runItemAction(w *workspaceSession, item sidebarItem, action *itemAction, value string) {
	e := d.eventsFor(w)
	if action.copyField != "" || item.menu == nil || item.Disabled || item.Folder == "" || e.ctx == nil || e.ctx.Err() != nil || e.client == nil || d.sessionChanging(w) {
		return
	}
	if w != nil {
		if w.path != item.Folder || w.client != e.client || d.sessionFor(w.client, w.path) != w || w.ctx.Err() != nil {
			return
		}
	} else if d.active != nil || d.client != e.client || d.disconnected || item.Folder != d.workspace {
		return
	}
	if !slices.ContainsFunc(item.menu.actions, func(a itemAction) bool { return a == *action }) {
		return
	}
	var source context.Context
	method := "sidebar.activate"
	if entry := item.registered; entry != nil {
		if w == nil || entry.kind != "item" || entry.method == "" || entry.menu != item.menu || w.folders.find(item.Plugin, item.ID) != entry || entry.source == nil {
			return
		}
		sources := w.uiSources.Load()
		if sources == nil || (*sources)[item.Plugin] != entry.source {
			return
		}
		source, method = w.bind(e.ctx), entry.method
	} else {
		provider := e.sources[item.Plugin]
		if provider == nil || provider.ctx.Err() != nil || w != nil && !w.currentUISource(provider.ctx, item.Plugin) {
			return
		}
		if !slices.ContainsFunc(e.folders[item.Folder][item.Plugin], func(i sidebarItem) bool { return i.ID == item.ID && i.menu == item.menu }) {
			return
		}
		source = provider.ctx
	}
	if e.activating() || e.action != nil {
		d.notify(d.tr("当前工作区的插件任务正在运行，请稍后再试。", "Plugin task running. Try again shortly."), false)
		return
	}
	params := map[string]string{"folder": item.Folder, "kind": "item", "id": item.ID, "action": action.id}
	if action.input != nil {
		if !validSettingText(value) {
			d.notify(d.tr("请输入不超过 512 个字符的单行文本。", "Enter one line of up to 512 characters."), true)
			return
		}
		params["value"] = value
	}
	ctx, cancel := context.WithCancel(source)
	e.action = &sidebarActionCall{plugin: item.Plugin, ctx: ctx, cancel: cancel}
	d.callSidebar(e, ctx, method, params, sidebarReply{plugin: item.Plugin, folder: item.Folder, action: e.action})
}

func (d *Desktop) callSidebar(e *sidebarState, ctx context.Context, method string, params map[string]string, reply sidebarReply) {
	client, replies, invalidate := e.client, e.replies, d.invalidate
	var version string
	if w := sessionFromContext(ctx); w != nil && w.currentUISource(ctx, reply.plugin) {
		// The caller may have outlived changes to other plugins' installations.
		ctx = w.bind(ctx)
		version = (*w.uiSources.Load())[reply.plugin].Version
	}
	go func() {
		var result struct{ Title, Text string }
		reply.err = client.CallVersion(ctx, reply.plugin, version, method, params, &result)
		reply.title, reply.text = result.Title, result.Text
		select {
		case replies <- reply:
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
			if r.action != nil {
				if e.action != r.action || r.action.ctx.Err() != nil {
					continue
				}
				e.stopAction()
				if r.err == nil {
					e.refreshItems(r.folder, r.plugin)
					if message := strings.TrimSpace(r.title + "\n" + r.text); message != "" {
						d.notify(r.plugin+" · "+message, false)
					}
				}
			} else if r.activation != nil {
				if e.activation != r.activation {
					continue
				}
				e.stopActivation()
				if target, _ := r.activation.Value(sidebarTargetKey{}).(*sidebarTarget); target != nil {
					if target.opened && r.err == nil {
						e.clearActivation()
						continue
					}
					if e == &d.events && e.active.Plugin != "" && !d.settings && d.tool == target.tool {
						d.revealWorkspace()
					}
				}
				entry := e.active.registered
				if entry == nil {
					entry = e.hidden.registered
				}
				if entry != nil && (entry.source == nil || r.err == nil && r.title == "" && r.text == "") {
					e.clearActivation()
					continue
				}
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
					if source.stale {
						source.stale = false
						continue
					}
				}
				var items []sidebarItem
				if r.err == nil {
					seen := make(map[string]int)
					for _, i := range r.items {
						if strings.TrimSpace(i.ID) == "" || strings.TrimSpace(i.Title) == "" {
							continue
						}
						if index, dup := seen[i.ID]; dup {
							if items[index].menu != nil || i.Actions != nil || items[index].workspaceMenu || i.Placement != "" {
								items[index].workspaceMenu = false
								items[index].menu, items[index].doubleClick, items[index].customMenu = nil, nil, false
								r.err = errors.New(d.tr("重复的子项标识，已禁用该项操作", "Duplicate item ID. Actions disabled."))
							}
							continue
						}
						item, err := i.item(r.plugin, r.folder)
						if err != nil {
							r.err = err
						}
						seen[i.ID] = len(items)
						items = append(items, item)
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

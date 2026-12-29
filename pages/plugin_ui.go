package pages

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"aplaresearch/internal/link"
	"gioui.org/widget"
)

// UIRegion is a workbench or settings extension point.
type UIRegion string

const (
	UISidebar  UIRegion = "sidebar"
	UILeft     UIRegion = "left"
	UIToolbar  UIRegion = "toolbar"
	UITab      UIRegion = "tab"
	UIRight    UIRegion = "right"
	UIBottom   UIRegion = "bottom"
	UIStatus   UIRegion = "status"
	UISettings UIRegion = "settings"
)

// UIItem is a view, a button pointing at a view, or a settings section.
// Only built-in Go plugins supply native callbacks. Vue pages register separately.
type UIItem struct {
	ID      string               `json:"id"`
	Title   string               `json:"title"`
	Text    string               `json:"text,omitempty"`
	Target  string               `json:"target,omitempty"`
	Fields  []SettingField       `json:"fields,omitempty"`
	Draw    func(C, *Desktop) D  `json:"-"`
	OnClick func(*Desktop)       `json:"-"`
	OnDrag  func(DragEvent) bool `json:"-"`
}

type uiEntry struct {
	UIItem
	region            UIRegion
	key, owner, scope string
	closed, selected  bool
	background        bool // Hidden from the tab strip, with the page and its worker still mounted.
	page              *pluginPage
	titleEn           string
	settingsLanguage  string
	form              settingForm
	list              widget.List
	selection         widget.Selectable
}

func (e *uiEntry) label() string {
	if e.scope != "" {
		return e.owner + " · " + e.Title
	}
	return e.Title
}

func (e *uiEntry) pinnedEditor() bool {
	if e == nil || e.ID != e.owner || e.page == nil || e.page.registration.Kind != "editor" {
		return false
	}
	sources := e.page.session.uiSources.Load()
	return sources != nil && (*sources)[e.owner] != nil && (*sources)[e.owner].Editor
}

func (e *uiEntry) canBackground() bool {
	return e.scope != "" && e.page != nil && e.page.registration.Background &&
		(e.region == UITab || e.region == UIRight || e.region == UIBottom) &&
		!e.page.closing && e.page.server != nil && e.page.server.KeepingAlive()
}

func (e *uiEntry) prefKey() string { return e.scope + e.key }

var uiIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func validUIID(s string) bool { return uiIDPattern.MatchString(s) }

func validUITitle(s string) bool {
	return validSettingText(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 64
}

func uiKey(w *workspaceSession, owner, id string) string {
	if w == nil {
		return "go:" + owner + ":" + id
	}
	return "rpc:" + owner + ":" + id
}

func (d *Desktop) registry(w *workspaceSession) *[]*uiEntry {
	if w == nil {
		return &d.ui
	}
	return &w.ui
}

func findUI(entries []*uiEntry, key string) *uiEntry {
	for _, e := range entries {
		if e.key == key {
			return e
		}
	}
	return nil
}

func (d *Desktop) uiEntry(key string) *uiEntry {
	if d.active != nil && strings.HasPrefix(key, "rpc:") {
		return findUI(d.active.ui, key)
	}
	return findUI(d.ui, key)
}

func (d *Desktop) uiItems(region UIRegion) []*uiEntry {
	var items []*uiEntry
	appendRegion := func(entries []*uiEntry) {
		for _, e := range entries {
			if e.region == region && !e.closed {
				items = append(items, e)
			}
		}
	}
	appendRegion(d.ui)
	if d.active != nil {
		appendRegion(d.active.ui)
	}
	return items
}

func (d *Desktop) openTabs() []*uiEntry {
	var tabs []*uiEntry
	for _, key := range d.tabs {
		if e := d.uiEntry(key); e != nil && e.region == UITab {
			tabs = append(tabs, e)
		}
	}
	return tabs
}

// RegisterUI adds or updates one built-in contribution on the window goroutine.
func (d *Desktop) RegisterUI(owner string, region UIRegion, item UIItem) error {
	if !validUIID(owner) {
		return errors.New("无效的内置插件标识")
	}
	return d.registerUI(nil, owner, region, item, nil)
}

func (d *Desktop) registerUI(w *workspaceSession, owner string, region UIRegion, item UIItem, page *pageRegistration) error {
	if !validUIID(item.ID) || !validUITitle(item.Title) {
		return errors.New("无效的界面标识或标题")
	}
	entries := d.registry(w)
	key := uiKey(w, owner, item.ID)
	old := findUI(*entries, key)
	if (old != nil && old.region != region) || (w != nil && region != UITab && findUI(d.eventsFor(w).tabs, key) != nil) {
		return errors.New("该标识已用于其他界面区域")
	}
	if item.OnDrag != nil && dragRegion(region) == "" {
		return errors.New("只能在左、中、右栏注册拖拽处理函数")
	}
	if region != UISettings && item.Fields != nil {
		return errors.New("仅设置分类可以注册配置项")
	}
	if (region != UISidebar && region != UIToolbar && region != UIStatus) && (item.Target != "" || item.OnClick != nil) {
		return errors.New("仅按钮可以指定点击行为")
	}
	switch region {
	case UISidebar, UIToolbar, UIStatus:
		if item.Text != "" || item.Draw != nil || (item.Target != "") == (item.OnClick != nil) {
			return errors.New("按钮需要一个目标或点击回调")
		}
		if item.Target != "" {
			target := findUI(*entries, uiKey(w, owner, item.Target))
			if target == nil || !validUIID(item.Target) || target.Target != "" || target.OnClick != nil {
				return errors.New("按钮目标必须是本插件已注册的面板、标签页或设置分类")
			}
		}
	case UILeft, UITab, UIRight, UIBottom:
		if page != nil {
			break
		}
		if (item.Draw != nil && item.Text != "") || (item.Draw == nil && strings.TrimSpace(item.Text) == "") || len(item.Text) > 65536 || !utf8.ValidString(item.Text) {
			return errors.New("视图需要绘制函数或 1 至 65536 字节的文本")
		}
	case UISettings:
		if page != nil {
			if page.Kind != "" && page.Kind != "vue" && page.Kind != "html" || item.Draw != nil || item.Fields != nil || item.Text != "" {
				return errors.New("设置页面只能使用 Vue 模块或 HTML")
			}
			break
		}
		if !validSettingText(item.Text) || (item.Draw != nil && item.Fields != nil) {
			return errors.New("设置说明无效或同时指定了绘制函数和配置项")
		}
		if item.Draw == nil {
			if err := validateSettingFields(item.Fields); err != nil {
				return err
			}
			item.Fields = slices.Clone(item.Fields)
			for i := range item.Fields {
				item.Fields[i].Options = slices.Clone(item.Fields[i].Options)
			}
		}
	default:
		return errors.New("不支持的界面区域")
	}
	e := &uiEntry{UIItem: item, region: region, key: key, owner: owner}
	if w != nil {
		// An endpoint can serve several workspaces. Preferences belong to that core account.
		endpoint := d.connectionFor(w.client)
		if endpoint == nil || endpoint.snapshot == nil {
			return errors.New("内核尚未同步插件列表")
		}
		e.scope = strconv.Quote(w.endpoint) + ":" + strconv.Quote(endpoint.snapshot.Root) + ":"
		if old == nil {
			count := 0
			for _, entry := range *entries {
				if entry.owner == owner {
					count++
				}
			}
			if count >= 64 {
				return errors.New("每个插件最多注册 64 个界面项")
			}
		}
	}
	if old == nil {
		*entries = append(*entries, e)
	} else {
		// An idempotent refresh must not discard drafts or reopen a closed tab.
		if !reflect.DeepEqual(old.Fields, item.Fields) {
			for _, field := range old.Fields {
				if !slices.ContainsFunc(item.Fields, func(f SettingField) bool {
					return f.ID == field.ID && f.Type == field.Type && slices.Equal(f.Options, field.Options)
				}) {
					delete(old.form, field.ID)
				}
			}
		}
		if old.Text != item.Text {
			old.selection = widget.Selectable{}
			old.list = widget.List{}
		}
		old.UIItem = item
		e = old
	}
	if e.page != nil && !e.page.matches(page) {
		e.background = false
		e.page.close()
		e.page = nil
	}
	if page != nil && e.page == nil {
		e.page = &pluginPage{registration: page, session: w, owner: owner}
	}
	if w == nil || w == d.active {
		if region == UITab && old == nil {
			if e.pinnedEditor() {
				d.tabs = slices.Insert(d.tabs, 0, key)
			} else {
				d.tabs = append(d.tabs, key)
			}
		}
		d.invalidate()
	}
	return nil
}

// SettingValue reads a built-in plugin's saved value or its declared default.
func (d *Desktop) SettingValue(owner, section, field string) (string, error) {
	return d.settingValue(findUI(d.ui, uiKey(nil, owner, section)), field)
}

// OpenUI shows a registered Go view or settings section.
func (d *Desktop) OpenUI(owner, id string) error {
	e := findUI(d.ui, uiKey(nil, owner, id))
	if e == nil || e.Target != "" || e.OnClick != nil {
		return errors.New("找不到已注册的视图")
	}
	d.openUI(e)
	return nil
}

func (d *Desktop) activateUI(e *uiEntry) {
	if e != nil && d.active != nil {
		if group := d.active.groups[e.owner]; group != nil && e == group.tab {
			if selected := d.selectedGroupPage(group); selected != nil {
				d.openUI(selected)
			} else {
				d.newGroupPage(group)
			}
			return
		}
	}
	if e != nil && findUI(d.events.tabs, e.key) == e {
		if open := d.uiEntry(e.key); open != nil && open.region == UITab {
			d.openUI(open)
		} else if source := d.events.sources[e.owner]; source != nil && d.active != nil {
			d.runSidebar(sidebarItem{Plugin: e.owner, ID: e.ID, Title: e.Title}, source.ctx, "sidebar.activate", "button", d.active.path)
		}
		return
	}
	if d.uiEntry(e.key) != e {
		return
	}
	if e.OnClick != nil {
		e.OnClick(d)
		return
	}
	if e.Target != "" {
		key := strings.TrimSuffix(e.key, e.ID) + e.Target
		e = d.uiEntry(key)
		if e == nil {
			return
		}
	}
	if e.region == UIBottom && d.bottomPanel == e.key {
		// Clicking the active label collapses the pane, keeping the page alive.
		d.bottomPanel = ""
		d.invalidate()
		return
	}
	d.openUI(e)
}

func (d *Desktop) openUI(e *uiEntry) {
	e.closed, e.background = false, false
	if d.settings && (e.region == UILeft || e.region == UIRight || e.region == UIBottom) {
		d.show(d.tool)
	}
	switch e.region {
	case UISettings:
		d.show(e.key)
	case UITab:
		if old := d.groupFor(d.uiEntry(d.tool)); old != nil {
			old.menu.close()
		}
		if group := d.groupFor(e); group != nil {
			group.selected = e.key
		}
		d.clearPicker()
		if !slices.Contains(d.tabs, e.key) {
			d.tabs = append(d.tabs, e.key)
		}
		d.show(e.key)
		if d.prefs.HideCenter {
			d.prefs.HideCenter = false
			d.savePrefs()
		}
	case UILeft:
		d.leftPanel = e.key
		if d.prefs.HideLeft {
			d.prefs.HideLeft = false
			d.savePrefs()
		}
	case UIRight:
		d.rightPanel = e.key
		if d.prefs.HideRight {
			d.prefs.HideRight = false
			d.savePrefs()
		}
	case UIBottom:
		d.bottomPanel = e.key
	}
	d.invalidate()
}

// CloseUI hides a view. A button can reopen it until the view is unregistered.
func (d *Desktop) CloseUI(owner, id string) {
	if e := findUI(d.ui, uiKey(nil, owner, id)); e != nil {
		d.closeUI(e)
	}
}

func (d *Desktop) closeUI(e *uiEntry) {
	if d.uiEntry(e.key) != e || e.pinnedEditor() {
		return
	}
	if e.page != nil && e.page.editor != nil && e.page.editor.preventClose() {
		d.openUI(e)
		return
	}
	if e.canBackground() {
		d.hideUI(e, true)
		d.tree.current = "" // Reveal the task under its folder on the next frame.
		d.notify(d.tr("已转入后台，可在工作区的「后台任务」中恢复或结束。", "Moved to Background tasks. Reopen or end it under its workspace."), false)
		return
	}
	d.dismissUI(d.active, e)
}

func (d *Desktop) dismissUI(w *workspaceSession, e *uiEntry) {
	// Standalone RPC panels are registered on demand. Keep views targeted
	// by buttons so they can reopen without another plugin call.
	if e.scope != "" && (e.region == UILeft || e.region == UITab || e.region == UIRight || e.region == UIBottom) && (e.page == nil || e.page.registration.Kind != "editor") {
		if !slices.ContainsFunc(w.ui, func(item *uiEntry) bool {
			return item.owner == e.owner && item.Target == e.ID
		}) {
			d.unregisterUI(w, e.owner, e.ID)
			return
		}
	}
	if w == d.active {
		d.hideUI(e, false)
	} else {
		e.background = false
		e.page.close()
	}
}

// Drop finished workers even when their workspace or the sidebar is hidden.
func (d *Desktop) pruneBackground() bool {
	live := false
	for _, w := range d.sessions {
		// Dismissing a standalone page removes it from w.ui.
		for _, e := range slices.Backward(w.ui) {
			if !e.background {
				continue
			}
			if e.canBackground() {
				live = true
			} else {
				d.dismissUI(w, e)
			}
		}
	}
	return live
}

func (d *Desktop) hideUI(e *uiEntry, background bool) {
	e.background = background
	if !background {
		e.page.close()
	}
	switch e.region {
	case UITab:
		e.closed = true
		if i := slices.Index(d.tabs, e.key); i >= 0 {
			d.tabs = slices.Delete(d.tabs, i, i+1)
			if d.tool == e.key {
				d.tool = "apla.workspace"
				if len(d.tabs) > 0 {
					d.tool = d.tabs[min(i, len(d.tabs)-1)]
				}
				if group := d.groupFor(e); group != nil {
					group.menu.close()
					group.selected = d.tool
					if next := d.selectedGroupPage(group); next != nil {
						d.tool, group.selected = next.key, next.key
					} else {
						group.selected = ""
					}
				}
			}
		}
	case UILeft:
		if d.leftPanel == e.key {
			d.leftPanel = ""
		}
		e.closed = true
	case UIRight, UIBottom:
		selected := &d.rightPanel
		if e.region == UIBottom {
			selected = &d.bottomPanel
		}
		if *selected == e.key {
			items := d.uiItems(e.region)
			i := slices.Index(items, e)
			*selected = ""
			if i+1 < len(items) {
				*selected = items[i+1].key
			} else if i > 0 {
				*selected = items[i-1].key
			}
		}
		e.closed = true
	case UISettings:
		if d.section == e.key {
			d.show("apla.settings")
		}
	}
	d.invalidate()
}

// UnregisterUI removes a view and its dependent buttons. An empty id removes all contributions of owner.
func (d *Desktop) UnregisterUI(owner, id string) { d.unregisterUI(nil, owner, id) }

func (d *Desktop) unregisterUI(w *workspaceSession, owner, id string) {
	entries := d.registry(w)
	remove := func(e *uiEntry) bool {
		return e.owner == owner && (id == "" || e.ID == id || e.Target == id)
	}
	// Resolve neighbouring selections before DeleteFunc compacts the registry.
	for _, e := range *entries {
		if !remove(e) {
			continue
		}
		if w == nil || w == d.active {
			d.hideUI(e, false)
			d.clearUIButtons(e.key)
		} else {
			e.background = false
			e.page.close()
		}
	}
	*entries = slices.DeleteFunc(*entries, remove)
}

func (d *Desktop) clearUIButtons(key string) {
	for id := range d.buttons {
		if strings.HasSuffix(id, ":"+key) || strings.Contains(id, ":"+key+":") {
			delete(d.buttons, id)
		}
	}
}

// Each enabled installation gets a stable identity. Bind an immutable snapshot
// to every call so a late response cannot recreate UI after a disable/enable.
type uiSources map[string]*link.Plugin
type uiSourceKey struct{}

func (w *workspaceSession) currentUISource(ctx context.Context, id string) bool {
	bound, _ := ctx.Value(uiSourceKey{}).(*uiSources)
	now := w.uiSources.Load()
	return bound != nil && now != nil && (*bound)[id] != nil && (*bound)[id] == (*now)[id]
}

func (d *Desktop) syncSessionUI(w *workspaceSession, s *link.Snapshot, changed bool) {
	var previous uiSources
	if src := w.uiSources.Load(); src != nil {
		previous = *src
	}
	next := make(uiSources)
	for _, p := range s.Plugins {
		if p.Enabled && p.Protocol == "jsonrpc" {
			if old := previous[p.ID]; !changed && old != nil && old.Equal(p) {
				next[p.ID] = old
			} else {
				next[p.ID] = &p
			}
		}
	}
	for id, old := range previous {
		if next[id] != old {
			d.unregisterUI(w, id, "")
			d.clearFolderPlugin(w, id)
			delete(w.groups, id)
		}
	}
	w.uiSources.Store(&next)
	if w.path == "" {
		return
	}
	for _, p := range s.Plugins {
		if next[p.ID] == nil {
			continue
		}
		if p.Editor {
			page := &pageRegistration{ID: p.ID, Title: p.Name, TitleEn: p.NameEn, Region: UITab, Kind: "editor"}
			if err := d.registerUI(w, p.ID, UITab, UIItem{ID: page.ID, Title: page.Title}, page); err != nil {
				d.notify(err.Error(), true)
			}
		}
		if p.GroupMethod != "" && w.groups[p.ID] == nil {
			if w.groups == nil {
				w.groups = make(map[string]*tabGroup)
			}
			tab := &uiEntry{UIItem: UIItem{ID: p.ID, Title: p.Name}, owner: p.ID, key: "group:" + p.ID, titleEn: p.NameEn, region: UITab}
			w.groups[p.ID] = &tabGroup{tab: tab}
		}
	}
}

func (d *Desktop) resetUI() {
	d.tool = "apla.workspace"
	d.tabs = nil
	d.leftPanel = ""
	d.rightPanel, d.bottomPanel = "", ""
	for _, e := range d.uiItems(UITab) {
		if e.pinnedEditor() {
			d.tabs = append(d.tabs, e.key)
			d.tool = e.key
			continue
		}
		d.closeUI(e)
	}
}

// Never carry a remote selection over to a different session with the same plugin ID.
func (d *Desktop) switchUI() {
	// The next workspace may have the same IDs in a different order.
	d.uiBars.tabs.count, d.uiBars.right.count, d.uiBars.bottom.count = -1, -1, -1
	if strings.HasPrefix(d.section, "rpc:") {
		d.show("apla.settings")
	}
	if strings.HasPrefix(d.tool, "rpc:") {
		d.tool = "apla.workspace"
	}
	d.uiBars.left.count = -1
	if strings.HasPrefix(d.leftPanel, "rpc:") {
		d.leftPanel = ""
	}
	if strings.HasPrefix(d.rightPanel, "rpc:") {
		d.rightPanel = ""
	}
	if strings.HasPrefix(d.bottomPanel, "rpc:") {
		d.bottomPanel = ""
	}
	d.tabs = nil
	for _, e := range d.uiItems(UITab) {
		if e.pinnedEditor() {
			d.tabs = slices.Insert(d.tabs, 0, e.key)
		} else {
			d.tabs = append(d.tabs, e.key)
		}
	}
	if d.active != nil {
		for _, e := range d.active.ui {
			if !e.selected || e.closed {
				continue
			}
			switch e.region {
			case UITab:
				d.tool = e.key
			case UILeft:
				d.leftPanel = e.key
			case UIRight:
				d.rightPanel = e.key
			case UIBottom:
				d.bottomPanel = e.key
			}
		}
	}
}

package pages

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"image"
	"net"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/layout"
	"gioui.org/widget"
)

// Endpoint and session collections are owned by the window goroutine.
// A client, path and context are immutable once published to page callers.
type desktopEndpoint struct {
	name, fingerprint string
	sshID             string
	lostAt            atomic.Pointer[time.Time]
	client            *link.Client
	snapshot          *link.Snapshot
	themes            []themeChoice
	selected, pending *workspaceSession
}

type workspaceSession struct {
	client         *link.Client
	endpoint, path string
	ctx            context.Context
	cancel         context.CancelFunc
	events         sidebarState
	folders        folderRegistry
	ui             []*uiEntry
	uiSources      atomic.Pointer[uiSources]
	groups         map[string]*tabGroup
	sidebarSynced  bool
	*consoleState
	workspacePage, pluginsPage Page
	calls                      atomic.Int64
}

// Keep Gio widget addresses stable when switching the visible console.
type consoleState struct {
	selected                           string
	methods                            []string
	method                             string
	params                             widget.Editor
	output                             string
	outputSelection                    widget.Selectable
	outputList, detailList, methodList widget.List
	rpcProgress                        string
	packageOp, packageErr              string
	packageSerial                      uint64
}

func newConsole() *consoleState {
	c := new(consoleState)
	c.outputList.Axis, c.detailList.Axis = layout.Vertical, layout.Vertical
	c.reset()
	return c
}

type sessionKey struct{}

func (w *workspaceSession) bind(ctx context.Context) context.Context {
	ctx = context.WithValue(link.WithWorkspace(ctx, w.path), sessionKey{}, w)
	return context.WithValue(ctx, uiSourceKey{}, w.uiSources.Load())
}

func sessionFromContext(ctx context.Context) *workspaceSession {
	w, _ := ctx.Value(sessionKey{}).(*workspaceSession)
	return w
}

func (d *Desktop) allSessions() []*workspaceSession { return d.sessions }

func (d *Desktop) openSessions() []*workspaceSession {
	var open []*workspaceSession
	for _, w := range d.sessions {
		if w.path != "" {
			open = append(open, w)
		}
	}
	return open
}

func (d *Desktop) sessionFor(client *link.Client, path string) *workspaceSession {
	for _, w := range d.sessions {
		if w.client == client && w.path == path {
			return w
		}
	}
	return nil
}

func (d *Desktop) sessionPlugins(w *workspaceSession) []link.Plugin {
	if w == d.active {
		return d.plugins
	}
	if w != nil {
		if e := d.connectionFor(w.client); e != nil && e.snapshot != nil {
			return e.snapshot.Plugins
		}
	}
	return nil
}

func (d *Desktop) rpcBusy() bool { return d.active != nil && d.active.rpcProgress != "" }

func (d *Desktop) sessionRunning(w *workspaceSession) bool {
	if w == nil || w.ctx.Err() != nil {
		return false
	}
	if w.rpcProgress != "" || w.calls.Load() > 0 || d.sidebarRunning(w) {
		return true
	}
	for _, e := range w.ui {
		if p := e.page; p != nil && p.server != nil && p.server.KeepingAlive() {
			return true
		}
	}
	return false
}

func (d *Desktop) liveEndpoints() []string {
	var names []string
	for _, e := range d.endpoints {
		if d.endpointClient(e.name) != nil {
			names = append(names, e.name)
		}
	}
	return names
}

func (d *Desktop) endpointClient(endpoint string) *link.Client {
	for _, e := range d.endpoints {
		if e.name == endpoint {
			select {
			case <-e.client.Done():
				return nil
			default:
				return e.client
			}
		}
	}
	return nil
}

func (d *Desktop) connectionFor(client *link.Client) *desktopEndpoint {
	for _, e := range d.endpoints {
		if e.client == client {
			return e
		}
	}
	return nil
}

func (d *Desktop) activateEndpoint(endpoint string) bool {
	e := d.connectionFor(d.endpointClient(endpoint))
	if e == nil {
		return false
	}
	d.focusSession(e.selected)
	return true
}

func (d *Desktop) focusSession(w *workspaceSession) {
	if w == nil || w.ctx.Err() != nil || d.endpointClient(w.endpoint) != w.client {
		return
	}
	d.clearPicker()
	d.cancelWorkspaceIntent()
	d.focusVersion++
	e := d.connectionFor(w.client)
	d.display(e, w)
	if w.path != "" && e.snapshot != nil && e.snapshot.OpenWorkspaces != nil && (d.busy || e.snapshot.Workspace != w.path) {
		e.pending = w
		d.persistSelection()
	}
}

// A newer selection supersedes an unsent one on the same connection. Never
// reactivate a workspace from the acknowledgement of an earlier selection.
func (d *Desktop) persistSelection() {
	if d.busy {
		return
	}
	for _, e := range d.endpoints {
		w := e.pending
		e.pending = nil
		if w == nil || w != e.selected || w.ctx.Err() != nil || e.snapshot.Workspace == w.path {
			continue
		}
		d.startManagement(w, link.Request{Op: "workspace.open", Path: w.path}, true)
		return
	}
}

// Old cores always resolve the current path at execution time. Exclude new
// calls while switching that path. Admission and the running check must be
// atomic with respect to pageCall on other goroutines.
func (d *Desktop) sessionChanging(w *workspaceSession) bool {
	return w != nil && (w == d.changing || (d.reconnecting != nil && w.client == d.reconnecting))
}

func (d *Desktop) beginChange(w *workspaceSession, closing bool) bool {
	d.clientMu.Lock()
	defer d.clientMu.Unlock()
	if !closing && d.sessionRunning(w) {
		return false
	}
	d.changing = w
	return true
}

// Once confirmed, no new task may start on the client being replaced.
func (d *Desktop) beginReconnect(endpoint string, confirmed bool) bool {
	client := d.endpointClient(endpoint)
	d.clientMu.Lock()
	defer d.clientMu.Unlock()
	if !confirmed && d.clientRunning(client) {
		return false
	}
	d.reconnecting = client
	return true
}

func (d *Desktop) endChange() {
	d.clientMu.Lock()
	d.changing, d.reconnecting = nil, nil
	d.clientMu.Unlock()
}

func (d *Desktop) closeSession(w *workspaceSession) {
	if w == nil || w.path == "" || w.ctx.Err() != nil || d.busy {
		return
	}
	if w.hasPendingFiles("") {
		d.notify(d.tr("请先等待文件操作完成，并保存或关闭修改过的文件。", "Wait for file operations to finish and save or close modified files."), true)
		return
	}
	d.beginChange(w, true)
	d.startManagement(w, link.Request{Op: "workspace.close", Path: w.path}, false)
}

func (d *Desktop) addSession(e *desktopEndpoint, path string) *workspaceSession {
	if w := d.sessionFor(e.client, path); w != nil {
		return w
	}
	ctx, cancel := context.WithCancel(d.ctx)
	w := &workspaceSession{client: e.client, endpoint: e.name, path: path, ctx: ctx, cancel: cancel,
		consoleState: newConsole(), workspacePage: Workspace(), pluginsPage: Plugins()}
	d.sessions = append(d.sessions, w)
	return w
}

func (d *Desktop) removeSession(w *workspaceSession) {
	d.stopSessionSidebar(w)
	w.cancel()
	for _, entry := range w.ui {
		entry.page.close()
	}
	d.sessions = slices.DeleteFunc(d.sessions, func(item *workspaceSession) bool { return item == w })
}

// Publish both pointers under a single lock. Sidebar state is moved, while
// editors and list state stay at their original addresses.
func (d *Desktop) display(e *desktopEndpoint, w *workspaceSession) {
	if w != d.active || w == nil {
		// A queued click belongs to the session that drew its button.
		d.buttons = make(map[string]*widget.Clickable)
		d.clearPicker()
		d.pluginModal = nil
		if d.active != nil {
			for _, entry := range d.active.ui {
				entry.selected = entry.key == d.tool || entry.key == d.leftPanel || entry.key == d.rightPanel || entry.key == d.bottomPanel
				if page := entry.page; page != nil {
					if page.editor != nil {
						page.editor.suspendEditor()
					}
					if page.visible {
						page.view.show("", image.Rectangle{})
					}
					page.drawn, page.visible = false, false
				}
			}
			for _, group := range d.active.groups {
				group.menu.close()
			}
			d.active.events = d.events
		}
		d.events = sidebarState{}
		var client *link.Client
		if w != nil {
			d.events, w.events = w.events, sidebarState{}
			d.consoleState = w.consoleState
			client = w.client
		} else {
			d.consoleState = newConsole()
		}
		for i, p := range d.pages {
			switch p.ID {
			case "apla.workspace":
				if w == nil {
					d.pages[i] = Workspace()
				} else {
					d.pages[i] = w.workspacePage
				}
			case "apla.plugins":
				if w == nil {
					d.pages[i] = Plugins()
				} else {
					d.pages[i] = w.pluginsPage
				}
			}
		}
		d.clientMu.Lock()
		d.client, d.active = client, w
		d.clientMu.Unlock()
		d.switchUI()
	}
	d.disconnected = w == nil
	if w == nil {
		d.root, d.workspace, d.warning = "", "", ""
		d.recent, d.plugins = nil, nil
		return
	}
	e.selected = w
	d.endpoint, d.workspace = w.endpoint, w.path
	if s := e.snapshot; s != nil {
		d.root, d.recent, d.plugins, d.warning = s.Root, s.Recent, s.Plugins, s.Warning
	} else {
		d.root, d.recent, d.plugins, d.warning = "", nil, nil, ""
	}
}

// The snapshot describes one endpoint. History and plugin operations must not
// change the selected session, even when the core reports another current path.
func (d *Desktop) updateSnapshot(e *desktopEndpoint, snapshot *link.Snapshot, r response) {
	s := *snapshot
	previous := e.snapshot
	initial := previous == nil || r.connecting
	e.snapshot = &s
	e.themes = snapshotThemes(e.name, &s)
	if s.OpenWorkspaces == nil {
		s.Warning = d.tr("旧版内核仅支持一个工作区，请升级内核以同时打开多个文件夹。", "Upgrade the core to open more than one folder. ") + s.Warning
	}
	var plugins []link.Plugin
	if previous != nil {
		plugins = previous.Plugins
	}
	changed := previous == nil || previous.Root != s.Root
	refresh := changed || !slices.EqualFunc(plugins, s.Plugins, link.Plugin.Equal) || !reflect.DeepEqual(previous.Sidebars, s.Sidebars)

	if r.op == "workspace.close" && r.owner != nil {
		d.removeSession(r.owner)
		if e.selected == r.owner {
			e.selected = nil
		}
	}
	if initial || r.op == "workspace.open" || e.selected == nil {
		if s.OpenWorkspaces == nil {
			// Older cores have no path binding. Only their current directory is usable.
			for _, w := range slices.Clone(d.sessions) {
				if w.client == e.client && w.path != s.Workspace {
					d.removeSession(w)
				}
			}
		} else {
			for _, path := range s.OpenWorkspaces {
				if path != "" {
					d.addSession(e, path)
				}
			}
		}
		current := d.addSession(e, s.Workspace)
		if initial || e.selected == nil || s.OpenWorkspaces == nil || (!r.persist && r.focusVersion == d.focusVersion) {
			e.selected = current
		}
	}
	if d.client == e.client || d.client == nil || (r.connecting && r.focusVersion == d.focusVersion) {
		d.display(e, e.selected)
	}
	for _, w := range d.sessions {
		if w.client != e.client {
			continue
		}
		w.syncPlugins(plugins, &s, changed)
		if refresh || !w.sidebarSynced {
			d.syncSessionUI(w, &s, changed)
			d.syncSessionSidebar(w, &s)
			w.sidebarSynced = true
		}
	}
}

func (d *Desktop) attach(endpoint string, client *link.Client, s *link.Snapshot) {
	d.adopt(response{connecting: true, endpoint: endpoint, client: client, snapshot: s, focusVersion: d.focusVersion})
}

func (d *Desktop) adopt(r response) {
	endpoint, client, s := r.endpoint, r.client, r.snapshot
	var selectedPath string
	for _, e := range d.endpoints {
		if e.name == endpoint {
			if e.client == client {
				return
			}
			if r.focusVersion != d.focusVersion && e.selected != nil {
				selectedPath = e.selected.path
			}
			d.closeWorkers(func(p *pluginPage) bool { return p.session.client == e.client })()
			d.detach(e)
			break
		}
	}
	e := &desktopEndpoint{name: endpoint, client: client, fingerprint: r.fingerprint}
	if r.fingerprint != "" {
		e.sshID = rand.Text()
	}
	d.endpoints = append(d.endpoints, e)
	client.SetHostHandler(func(ctx context.Context, pluginID, method string, params json.RawMessage) (json.RawMessage, error) {
		return d.callHost(ctx, client, pluginID, method, params)
	})
	if s == nil {
		d.display(e, d.addSession(e, ""))
	} else {
		d.updateSnapshot(e, s, r)
		d.restoreOffline(e)
		// A click during an explicit reconnect takes precedence over the list
		// fetched by the candidate before the old connection was replaced.
		if selectedPath != "" && selectedPath != s.Workspace {
			if w := d.sessionFor(client, selectedPath); w != nil {
				e.selected, e.pending = w, w
				if d.client == client {
					d.display(e, w)
				}
			}
		}
	}
	go func() {
		select {
		case <-client.Done():
			now := time.Now()
			e.lostAt.Store(&now)
			d.invalidate()
		case <-d.ctx.Done():
		}
	}()
}

func (d *Desktop) detach(e *desktopEndpoint) {
	if d.managing == e.client {
		d.busy, d.progress, d.managing = false, "", nil
		d.endChange()
	}
	for _, w := range slices.Clone(d.sessions) {
		if w.client == e.client {
			d.removeSession(w)
		}
	}
	if d.client == e.client {
		d.display(nil, nil)
	}
	d.endpoints = slices.DeleteFunc(d.endpoints, func(other *desktopEndpoint) bool { return other == e })
	e.client.Close()
}

func (d *Desktop) checkConnections() {
	for endpoint, pending := range d.offline {
		if !time.Now().Before(pending.until) {
			d.discardOffline(endpoint)
		}
	}
	for _, e := range slices.Clone(d.endpoints) {
		select {
		case <-e.client.Done():
			d.keepOffline(e)
			d.detach(e)
			if len(d.endpoints) == 0 {
				d.warning = d.tr("内核已断开，可前往设置中的 SSH 服务器重新连接。", "Core disconnected. Reconnect in Settings → SSH servers.")
			}
			message := d.connectionLabel(e.name) + d.tr(" 已断开", " disconnected")
			if d.offline[e.name] != nil {
				message += d.tr("，请在 5 分钟内重新连接以恢复仍在运行的任务。", ". Reconnect within 5 minutes to resume running tasks.")
			}
			d.notify(message, true)
		default:
		}
	}
	if d.client == nil && len(d.endpoints) > 0 {
		e := d.endpoints[0]
		d.display(e, e.selected)
	}
	d.persistSelection()
}

// The window can change focus while a page call is in progress. Link both
// lifetimes without retaining callbacks after a completed call or stream.
// A nil owner selects the foreground session for a new workbench action.
// Mounted pages always supply their original session, even while hidden.
func (d *Desktop) pageCall(ctx context.Context, w *workspaceSession) (*link.Client, context.Context, func()) {
	d.clientMu.RLock()
	if w == nil {
		w = d.active
	}
	client := d.client
	if w != nil {
		client = w.client
	}
	if d.sessionChanging(w) {
		client, w = nil, nil
	}
	if w != nil {
		w.calls.Add(1)
	}
	d.clientMu.RUnlock()
	if w == nil {
		return client, ctx, func() {}
	}
	ctx, cancel := context.WithCancel(w.bind(ctx))
	stop := context.AfterFunc(w.ctx, cancel)
	if w.ctx.Err() != nil {
		cancel()
	}
	return client, ctx, func() { stop(); cancel(); w.calls.Add(-1) }
}

type sessionStream struct {
	net.Conn
	stop    func() bool
	release func()
}

func (s *sessionStream) Close() error {
	if s.stop() {
		s.release()
	}
	return s.Conn.Close()
}

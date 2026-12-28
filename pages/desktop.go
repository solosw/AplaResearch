// Package pages hosts Go page plugins. Only the window goroutine changes UI state.
package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"aplaresearch/internal/link"
	"aplaresearch/internal/releases"
	"aplaresearch/internal/store"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type Page struct {
	ID, Title, Description string
	Draw, Side             func(C, *Desktop) D
}

type Desktop struct {
	appearance              appearance
	Theme                   *material.Theme
	extraFont               string
	colors                  palette
	pages                   []Page
	ui                      []*uiEntry
	uiBars                  uiBars
	pluginIcons             pluginIconCache
	vue                     vueDisplay
	leftPanel               string
	rightPanel, bottomPanel string
	drag                    dragState
	tool                    string
	tabs                    []string
	settings                bool
	section                 string
	tree                    treeState
	events                  sidebarState
	picker                  pickerState
	intent                  workspaceIntent
	prefs                   preferences
	savedPrefs              preferences
	pluginModal             W
	pluginSettingsPage      *uiEntry
	pluginDrop              *pluginManager
	notices                 notificationState
	buttons                 map[string]*widget.Clickable
	search                  widget.Editor

	ctx               context.Context
	invalidate        func()
	done              chan response
	hostCalls         chan hostCall
	busy, connecting  bool
	progress, warning string

	ssh             sshState
	sshCoreDir      string
	sshProgress     <-chan string
	passwords       sshPasswords
	connectionError string
	starting        bool
	*consoleState
	active       *workspaceSession
	changing     *workspaceSession
	reconnecting *link.Client
	endpoints    []*desktopEndpoint
	offline      map[string]*offlinePages
	sessions     []*workspaceSession
	managing     *link.Client
	focusVersion uint64
	cancel       context.CancelFunc

	clientMu                  sync.RWMutex
	client                    *link.Client
	disconnected              bool
	endpoint, root, workspace string
	recent                    []string

	plugins []link.Plugin
}

type response struct {
	owner            *workspaceSession
	focusVersion     uint64
	persist          bool
	rpcID, rpcMethod string
	client           *link.Client
	endpoint         string
	fingerprint      string
	connecting       bool
	passwordWarning  string
	unlocked         *sshVault
	pluginSync       *sshPluginSync
	snapshot         *link.Snapshot
	op               string
	methods          []string
	output           string
	err              error
}

// New restores local preferences and opens the SSH form for a remote target.
func New(ctx context.Context, target string, invalidate func()) *Desktop {
	d := newDesktop(ctx, invalidate)
	d.connect(target)
	if target != "" {
		d.starting = false
		if d.connectionError != "" {
			// Never echo a malformed command-line target that may contain credentials.
			target = "目标无效"
		}
		d.endpoint = sshPrefix + target
	}
	return d
}
func newDesktop(ctx context.Context, invalidate func()) *Desktop {
	th := material.NewTheme()
	th.Shaper = nil
	th.TextSize = defaultFontSize
	ctx, cancel := context.WithCancel(ctx)
	d := &Desktop{
		cancel: cancel, consoleState: newConsole(),
		Theme: th, ctx: ctx, invalidate: invalidate,
		buttons: make(map[string]*widget.Clickable), done: make(chan response, 1),
		hostCalls: make(chan hostCall, 16),
		endpoint:  "本机", disconnected: true, starting: true,
		pages: []Page{LayoutPlugin(), Settings(), Workspace(), Plugins(), Connection(), Notification()},
	}
	d.applyPalette(defaultPalette())
	d.search.SingleLine = true
	d.loadPrefs()
	d.syncFont()
	d.loadThemes()
	d.syncTheme()
	d.resetUI()
	return d
}

func (d *Desktop) page(id string) Page {
	for _, p := range d.pages {
		if p.ID == id {
			return p
		}
	}
	return Page{}
}
func (d *Desktop) show(id string) {
	previous := d.section
	switch id {
	case "apla.settings", "apla.appearance", "apla.plugins", "apla.connection", "apla.notification":
		d.settings = true
		d.section = id
		if id == "apla.settings" {
			d.section = ""
		}
		d.search.SetText("")
	case "apla.workspace":
		d.tool = id
		d.settings = false
		d.section = ""
	default:
		if e := d.uiEntry(id); e != nil {
			switch e.region {
			case UISettings:
				d.settings, d.section = true, id
				d.search.SetText("")
			case UITab:
				d.settings, d.section, d.tool = false, "", id
			}
		}
	}
	if previous == "apla.appearance" && d.section != previous {
		d.appearance.leave()
	}
	if previous == "apla.connection" && d.section != previous {
		d.clearSSHSecrets()
		d.cancelWorkspaceIntent()
	}
	if previous == "apla.plugins" && d.section != previous {
		d.pluginModal = nil
	}
}

func (d *Desktop) Layout(g C) {
	d.pluginSettingsPage = nil
	d.pluginDrop = nil
	d.pollSSHPasswords()
	select {
	case message := <-d.sshProgress:
		if d.ctx.Err() == nil {
			d.progress = message
		}
	default:
	}
	select {
	case r := <-d.done:
		d.complete(r)
	default:
	}
	d.checkConnections()
	d.ProcessHostCalls()
	d.processSidebar()
	d.pollCodePages(g)
	d.processPicker()
	// The workspace route hosts transient pickers and text results only when
	// a native Files tab is available. Restore it without changing visibility.
	if !d.settings && d.tool == "apla.workspace" && d.active != nil && d.picker.client == nil && d.picker.targets == nil && d.events.active.Plugin == "" {
		if e := d.uiEntry(uiKey(d.active, "files", "files")); e.pinnedFiles() && !e.closed {
			d.tool = e.key
		}
	}
	d.pollThemeImport()
	d.syncTheme()
	g = d.applyTypography(g)
	fill(g, d.colors.Background, 0)
	p := d.page("apla.layout")
	if d.settings {
		d.tree.menu.dismiss(d)
		p = d.page("apla.settings")
	}
	var toastHeight int
	layout.Stack{Alignment: layout.S}.Layout(g, layout.Stacked(func(c C) D {
		c.Constraints = g.Constraints
		return p.Draw(c, d)
	}), layout.Stacked(func(c C) D {
		dim := d.toast(c)
		toastHeight = dim.Size.Y
		return dim
	}))
	d.finishDrag(g, toastHeight)
	d.finishVue(g, toastHeight)
}

func (d *Desktop) setClient(client *link.Client) {
	if client != nil {
		d.attach(d.endpoint, client, nil)
	} else if e := d.connectionFor(d.client); e != nil {
		d.detach(e)
	} else {
		d.display(nil, nil)
	}
}

func (d *Desktop) Close() {
	d.drag.native.close()
	d.flushCodePages()
	d.appearance.leave()
	d.sshProgress = nil
	d.clearSSHSecrets()
	for endpoint := range d.offline {
		d.discardOffline(endpoint)
	}
	d.closeWorkers(func(*pluginPage) bool { return true })()
	if d.cancel != nil {
		d.cancel()
	}
	// Wait only for the database write, never for the SSH handshake.
	if pending := d.passwords.saving; pending.Remember {
		d.passwords.writeMu.Lock()
		_, _ = d.passwords.backend().removeUnused(pending.passwordAccount())
		d.passwords.writeMu.Unlock()
		d.passwords.saving = sshProfile{}
	}
	d.passwords.store = nil
	// A successful handshake may still be waiting for its next frame.
	for range len(d.done) {
		if r := <-d.done; r.connecting && r.client != nil {
			r.client.Close()
		}
	}
	for len(d.endpoints) > 0 {
		d.detach(d.endpoints[0])
	}
	d.clearPicker()
}

var errCandidateDisconnected = errors.New("连接失败，新内核在切换前已断开。")

func (d *Desktop) complete(r response) {
	if !r.connecting {
		if r.op == "" {
			if r.owner != nil && r.owner.ctx.Err() == nil {
				d.completeRPC(r)
			}
			return
		}
		if d.connectionFor(r.client) == nil || d.connecting || (d.managing != nil && d.managing != r.client) {
			return
		}
		d.managing = nil
	}
	d.connecting, d.busy, d.progress = false, false, ""
	defer d.persistSelection()
	if d.reconnecting != nil || d.changing != nil {
		defer d.endChange()
	}
	first := r.connecting && d.starting
	if r.connecting {
		d.sshProgress = nil
		d.starting = false
		if r.unlocked != nil {
			d.passwords.store = r.unlocked
		}
		// The connection may have closed while writing a credential.
		if r.err == nil {
			select {
			case <-r.client.Done():
				r.err = errCandidateDisconnected
				if r.passwordWarning != "" {
					d.passwords.saving = sshProfile{}
				}
			default:
			}
		}
	} else {
		switch r.op {
		case "install", "update", "uninstall":
			w := r.owner
			if w == nil {
				w = d.connectionFor(r.client).selected
			}
			w.packageSerial++
			w.packageOp, w.packageErr = r.op, ""
			if r.err != nil {
				w.packageErr = r.err.Error()
			}
		}
	}
	if r.err != nil {
		if r.connecting {
			d.connectionError = r.err.Error()
			// Preserve the folder request only while retrying the same SSH form.
			sameForm := d.ssh.mode == "dial" && d.settings && d.section == "apla.connection" &&
				d.intent.endpoint == r.endpoint && r.endpoint == sshPrefix+d.prefs.Servers[d.ssh.index].address()
			d.sshFailed(r.err)
			if !sameForm || (d.ssh.mode != "auth" && d.ssh.mode != "verify") ||
				errors.Is(r.err, errCandidateDisconnected) || errors.Is(r.err, context.Canceled) {
				d.cancelWorkspaceIntent()
			}
			if d.connectionError == "" { // Waiting for host key confirmation.
				return
			}
			if d.client == nil {
				d.warning = r.err.Error()
				if !d.settings {
					d.show("apla.connection")
				}
			}
		} else if d.client == r.client {
			d.warning = r.err.Error()
		}
		d.notify(r.err.Error(), true)
		return
	}
	if r.connecting {
		d.adopt(r)
		d.sshConnected(r.passwordWarning)
		if r.client == d.client {
			d.workspaceConnected()
		} else {
			d.cancelWorkspaceIntent()
		}
		if !first {
			message := d.tr("已连接 ", "Connected to ") + d.connectionLabel(r.endpoint)
			if r.pluginSync != nil {
				message += fmt.Sprintf(d.tr("，本次安装或更新了 %d 个插件。", ". Plugins installed or updated: %d."), r.pluginSync.changed)
			} else if strings.HasPrefix(r.endpoint, sshPrefix) && r.snapshot != nil {
				message += fmt.Sprintf(d.tr("，已同步 %d 个远端插件的信息。", ". Remote plugins synced: %d."), len(r.snapshot.Plugins))
			}
			d.notify(message, false)
		} else if r.client == d.client && d.endpoint == "本机" && d.prefs.StartOnDesktop {
			home, err := os.UserHomeDir()
			desktop := filepath.Join(home, "Desktop")
			if err == nil && desktop != d.workspace {
				if dir, err := os.OpenRoot(desktop); err == nil {
					dir.Close()
					d.manage(link.Request{Op: "workspace.open", Path: desktop})
				}
			}
		}
		if r.passwordWarning != "" {
			d.notify(r.passwordWarning, true)
		}
	} else if r.snapshot != nil {
		d.updateSnapshot(d.connectionFor(r.client), r.snapshot, r)
		if !r.persist {
			d.notify(d.operationStatus(r.op, true), false)
		}
	}
	if r.snapshot != nil && r.snapshot.Warning != "" {
		d.notify(r.snapshot.Warning, true)
	}
}

func (d *Desktop) completeRPC(r response) {
	w := r.owner
	w.rpcProgress = ""
	if w.selected != r.rpcID {
		return
	}
	if r.err != nil {
		w.output = r.err.Error()
		d.notify(w.output, true)
	} else if r.rpcMethod == "" {
		w.methods = r.methods
		w.method = ""
		w.methodList.Position = layout.Position{}
		if len(w.methods) > 0 {
			w.method = w.methods[0]
			w.output = d.tr("已注册  ", "Registered  ") + strings.Join(w.methods, "  ·  ")
		} else {
			w.output = d.tr("此插件没有注册方法。", "This plugin has no registered methods.")
		}
		d.notify(d.tr("已读取插件方法", "Plugin methods loaded"), false)
	} else {
		w.output = r.output
		d.notify(d.tr("已调用 ", "Called ")+r.rpcID+" · "+r.rpcMethod, false)
	}
	w.outputList.Position = layout.Position{}
}

func (d *Desktop) operationStatus(op string, done bool) string {
	status := func(name, active, finished string) string {
		if done {
			return d.tr(name+"完成", finished)
		}
		return d.tr("正在"+name+"…", active+"…")
	}
	switch op {
	case "workspace.open":
		return status("打开工作区", "Opening workspace", "Workspace opened")
	case "workspace.close":
		return status("关闭工作区", "Closing workspace", "Workspace closed")
	case "workspace.forget":
		return status("移除最近记录", "Removing recent entry", "Recent entry removed")
	case "install":
		return status("安装插件", "Installing plugin", "Plugin installed")
	case "update":
		return status("更新插件", "Updating plugin", "Plugin updated")
	case "uninstall":
		return status("卸载插件", "Uninstalling plugin", "Plugin uninstalled")
	case "enable":
		return status("更改启用状态", "Changing plugin status", "Plugin status changed")
	default:
		return status("扫描插件", "Scanning plugins", "Plugins scanned")
	}
}
func (d *Desktop) Refresh() { d.manage(link.Request{Op: "list"}) }
func (d *Desktop) manage(req link.Request) {
	if d.busy || d.active == nil || d.disconnected {
		return
	}
	if req.Op == "workspace.close" {
		w := d.active
		if req.Path != "" {
			w = d.sessionFor(d.client, req.Path)
		}
		d.closeSession(w)
		return
	}
	if req.Op == "uninstall" || req.Op == "enable" && !req.Enabled {
		for _, w := range d.sessions {
			if w.client == d.client && w.hasPendingFiles(req.ID) {
				d.notify(d.tr("请先在工作区完成文件操作并保存修改：", "Finish file operations and save changes in ")+w.path, true)
				return
			}
		}
	}
	if req.Op == "workspace.open" && req.Path != d.workspace {
		if s := d.connectionFor(d.client).snapshot; (s == nil || s.OpenWorkspaces == nil) && (d.active.hasPendingFiles("") || !d.beginChange(d.active, false)) {
			d.notify(d.tr("旧版内核仅支持一个工作区，请先结束任务或升级内核。", "Finish running tasks or upgrade the core to open multiple workspaces."), true)
			return
		}
	}
	d.startManagement(d.active, req, false)
}

func (d *Desktop) startManagement(w *workspaceSession, req link.Request, persist bool) {
	var wait func()
	switch {
	case req.Op == "workspace.close":
		wait = d.closeWorkers(func(p *pluginPage) bool { return p.session == w })
	case req.Op == "enable" && !req.Enabled:
		wait = d.closeWorkers(func(p *pluginPage) bool { return p.session.client == w.client && p.owner == req.ID })
	}
	d.runManagement(w, req.Op, persist, func() (*link.Snapshot, error) {
		if wait != nil {
			wait()
		}
		return w.client.Update(d.ctx, req)
	})
}

func (d *Desktop) manageArchive(req link.Request, source string, official *releases.Plugin) {
	if d.busy || d.active == nil || d.disconnected {
		return
	}
	w := d.active
	if official != nil {
		selected := *official
		official = &selected
		if req.ID == "" && req.Op == "install" {
			req.ID = selected.ID
		}
		req.ArchiveVersion = selected.Version
	}
	// A direct URL can upgrade an installed editor even from the install form.
	// Capture busy editors on the UI thread, then check only the downloaded ID.
	var blocked map[string]string
	if req.ID == "" {
		blocked = make(map[string]string)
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
		if official != nil && req.ID != official.ID {
			return nil, errors.New("官方插件和要更新的插件 ID 不符")
		}
		path, err := releases.Download(d.ctx, source, official)
		if err != nil {
			return nil, err
		}
		defer os.Remove(path)
		if len(blocked) != 0 {
			data, err := readDroppedZIP(path)
			if err != nil {
				return nil, err
			}
			p, err := store.PreviewArchive(d.ctx, data, "")
			if err != nil {
				return nil, err
			}
			if message := blocked[p.ID]; message != "" {
				return nil, errors.New(message)
			}
			req.ID = p.ID
			return w.client.UpdateArchiveData(d.ctx, req, data)
		}
		return w.client.UpdateArchive(d.ctx, req, path)
	})
}

func (d *Desktop) runManagement(w *workspaceSession, op string, persist bool, run func() (*link.Snapshot, error)) {
	d.managing, d.busy = w.client, true
	d.progress = d.operationStatus(op, false)
	r := response{op: op, client: w.client, owner: w, focusVersion: d.focusVersion, persist: persist}
	go func() {
		r.snapshot, r.err = run()
		select {
		case d.done <- r:
			d.invalidate()
		case <-d.ctx.Done():
		}
	}()
}

func (d *Desktop) apply(s *link.Snapshot) {
	if e := d.connectionFor(d.client); e != nil {
		d.updateSnapshot(e, s, response{connecting: true, focusVersion: d.focusVersion})
		return
	}
	d.syncPlugins(d.plugins, s, d.workspace != s.Workspace || d.root != s.Root)
	d.plugins, d.root, d.workspace, d.recent, d.warning = s.Plugins, s.Root, s.Workspace, s.Recent, s.Warning
}

func (d *consoleState) syncPlugins(previous []link.Plugin, s *link.Snapshot, changed bool) {
	before := d.selectedPlugin(previous)
	if d.selectedPlugin(s.Plugins).ID == "" {
		d.selected = ""
		if len(s.Plugins) > 0 {
			d.selected = s.Plugins[0].ID
		}
	}
	if changed || before != d.selectedPlugin(s.Plugins) {
		d.reset()
	}
}

func (d *consoleState) reset() {
	d.methods = nil
	d.method = ""
	// SetText alone leaves the prior plugin’s arguments in the undo history.
	d.params = widget.Editor{}
	d.params.SetText("{}")
	d.output = ""
	d.outputList.Position = layout.Position{}
}
func (d *Desktop) current() link.Plugin { return d.selectedPlugin(d.plugins) }
func (d *consoleState) selectedPlugin(plugins []link.Plugin) link.Plugin {
	for _, p := range plugins {
		if p.ID == d.selected {
			return p
		}
	}
	return link.Plugin{}
}

// Call routes a page request to the core active at the start of the call.
func (d *Desktop) Call(ctx context.Context, id, method string, params, result any) error {
	client, ctx, release := d.pageCall(ctx, nil)
	defer release()
	if client == nil {
		return net.ErrClosed
	}
	return client.Call(ctx, id, method, params, result)
}

// OpenStream connects a page to a stream plugin without encoding its bytes.
func (d *Desktop) OpenStream(ctx context.Context, id string) (net.Conn, error) {
	client, ctx, release := d.pageCall(ctx, nil)
	if client == nil {
		release()
		return nil, net.ErrClosed
	}
	conn, err := client.OpenStream(ctx, id)
	if err != nil {
		release()
		return nil, err
	}
	return &sessionStream{Conn: conn, stop: context.AfterFunc(ctx, release), release: release}, nil
}

func (d *Desktop) request(method string) {
	if d.rpcBusy() || d.disconnected || d.sessionChanging(d.active) {
		return
	}
	params := json.RawMessage(strings.TrimSpace(d.params.Text()))
	if method != "" && (!json.Valid(params) || (params[0] != '{' && params[0] != '[')) {
		d.output = d.tr("参数必须是 JSON 对象或数组。", "Parameters must be a JSON object or array.")
		d.notify(d.output, true)
		return
	}
	w := d.active
	if w == nil {
		return
	}
	id := w.selected
	w.rpcProgress = d.tr("正在读取插件方法…", "Loading plugin methods…")
	if method != "" {
		w.rpcProgress = d.tr("正在调用 ", "Calling ") + method + "…"
	}
	w.output = w.rpcProgress
	ctx := w.bind(w.ctx)
	go func() {
		r := response{owner: w, client: w.client, rpcID: id, rpcMethod: method}
		if method == "" {
			var reg struct{ Methods []string }
			r.err = w.client.Call(ctx, id, "", nil, &reg)
			r.methods = reg.Methods
		} else {
			var raw json.RawMessage
			r.err = w.client.Call(ctx, id, method, params, &raw)
			if r.err == nil {
				pretty, _ := json.MarshalIndent(raw, "", "  ")
				r.output = string(pretty)
			}
		}
		select {
		case d.done <- r:
			d.invalidate()
		case <-w.ctx.Done():
		}
	}()
}

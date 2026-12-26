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
	"slices"
	"strings"
	"sync"

	"aplaresearch/internal/link"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type Page struct {
	ID, Title, Description string
	Draw, Side             func(C, *Desktop) D
}

type Desktop struct {
	Theme       *material.Theme
	pages       []Page
	tool        string
	tabs        []string
	settings    bool
	section     string
	tree        treeState
	events      sidebarState
	picker      pickerState
	intent      workspaceIntent
	prefs       preferences
	savedPrefs  preferences
	pluginModal W
	notices     notificationState
	buttons     map[string]*widget.Clickable
	search      widget.Editor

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
	connecting       bool
	passwordWarning  string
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
	// Load local faces directly on macOS to avoid a separate font cache.
	if data, err := os.ReadFile("/System/Library/Fonts/STHeiti Light.ttc"); err == nil {
		if faces, err := opentype.ParseCollection(data); err == nil {
			fonts := append(slices.Clone(gofont.Collection()), faces...)
			th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(fonts))
		}
	}
	th.TextSize = 14
	th.ContrastBg = teal
	ctx, cancel := context.WithCancel(ctx)
	d := &Desktop{
		cancel: cancel, consoleState: newConsole(),
		Theme: th, ctx: ctx, invalidate: invalidate,
		buttons: make(map[string]*widget.Clickable), done: make(chan response, 1),
		hostCalls: make(chan hostCall, 16),
		endpoint:  "本机", disconnected: true, starting: true,
		pages: []Page{LayoutPlugin(), Settings(), Workspace(), Plugins(), Connection(), Notification()},
	}
	d.search.SingleLine = true
	d.loadPrefs()
	// Older desktop preferences also listed management panels as workbench tabs.
	d.tool = "apla.workspace"
	d.tabs = []string{d.tool}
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
	case "apla.settings", "apla.plugins", "apla.connection", "apla.notification":
		d.settings = true
		d.section = id
		if id == "apla.settings" {
			d.section = ""
		}
		d.search.SetText("")
	case "apla.workspace":
		d.settings = false
		d.section = ""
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
	d.processHostCalls()
	d.processSidebar()
	d.processPicker()
	fill(g, bg, 0)
	p := d.page("apla.layout")
	if d.settings {
		p = d.page("apla.settings")
	}
	layout.Stack{Alignment: layout.S}.Layout(g, layout.Stacked(func(c C) D {
		c.Constraints = g.Constraints
		return p.Draw(c, d)
	}), layout.Stacked(d.toast))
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
	d.sshProgress = nil
	d.clearSSHSecrets()
	if d.cancel != nil {
		d.cancel()
	}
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
		// The connection may have closed while the user authorized a keychain write.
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
			message := "已连接 " + r.endpoint
			if strings.HasPrefix(r.endpoint, sshPrefix) && r.snapshot != nil {
				message += fmt.Sprintf("，已同步 %d 个远端插件的信息。", len(r.snapshot.Plugins))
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
			d.notify(operationName(r.op)+"完成", false)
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
			w.output = "已注册  " + strings.Join(w.methods, "  ·  ")
		} else {
			w.output = "此插件没有注册方法。"
		}
		d.notify("已读取插件方法", false)
	} else {
		w.output = r.output
		d.notify("已调用 "+r.rpcID+" · "+r.rpcMethod, false)
	}
	w.outputList.Position = layout.Position{}
}

func operationName(op string) string {
	switch op {
	case "workspace.open":
		return "打开工作区"
	case "workspace.close":
		return "关闭工作区"
	case "workspace.forget":
		return "移除最近记录"
	case "install":
		return "安装插件"
	case "update":
		return "更新插件"
	case "uninstall":
		return "卸载插件"
	case "enable":
		return "更改启用状态"
	default:
		return "扫描插件"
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
	if req.Op == "workspace.open" && req.Path != d.workspace {
		if s := d.connectionFor(d.client).snapshot; (s == nil || s.OpenWorkspaces == nil) && !d.beginChange(d.active, false) {
			d.notify("旧版内核仅支持一个工作区，请先结束任务或升级内核。", true)
			return
		}
	}
	d.startManagement(d.active, req, false)
}

func (d *Desktop) startManagement(w *workspaceSession, req link.Request, persist bool) {
	d.managing, d.busy = w.client, true
	d.progress = "正在" + operationName(req.Op) + "…"
	r := response{op: req.Op, client: w.client, owner: w, focusVersion: d.focusVersion, persist: persist}
	go func() {
		r.snapshot, r.err = w.client.Update(d.ctx, req)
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
	client, ctx, release := d.pageCall(ctx)
	defer release()
	if client == nil {
		return net.ErrClosed
	}
	return client.Call(ctx, id, method, params, result)
}

// OpenStream connects a page to a stream plugin without encoding its bytes.
func (d *Desktop) OpenStream(ctx context.Context, id string) (net.Conn, error) {
	client, ctx, release := d.pageCall(ctx)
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
		d.output = "参数必须是 JSON 对象或数组。"
		d.notify(d.output, true)
		return
	}
	w := d.active
	if w == nil {
		return
	}
	id := w.selected
	w.rpcProgress = "正在读取插件方法…"
	if method != "" {
		w.rpcProgress = "正在调用 " + method + "…"
	}
	w.output = w.rpcProgress
	go func() {
		r := response{owner: w, client: w.client, rpcID: id, rpcMethod: method}
		ctx := w.bind(w.ctx)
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

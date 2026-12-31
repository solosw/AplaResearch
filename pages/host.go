package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"unicode/utf8"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk"
)

func publicMethods(id string) []string {
	switch id {
	case "apla.workspace":
		return []string{id + ".current", id + ".registerAction", id + ".registerItem", id + ".unregister", id + ".clear", id + ".refreshItems"}
	case "apla.layout":
		return []string{id + ".get", id + ".registerSidebarButton", id + ".registerToolbarButton", id + ".registerTab", id + ".registerPage", id + ".updatePage", id + ".registerRightPanel", id + ".registerBottomPanel", id + ".registerStatusItem", id + ".unregister"}
	case "apla.settings":
		return []string{id + ".get", id + ".registerSection", id + ".getValue"}
	case "apla.plugins":
		return []string{id + ".list", id + ".registerTab"}
	case "apla.storage":
		return []string{id + ".get", id + ".set", id + ".delete", id + ".keys"}
	case "apla.connection":
		return []string{id + ".status", id + ".sshInfo"}
	case "apla.notification":
		return []string{id + ".show"}
	}
	return nil
}

type hostCall struct {
	ctx                       context.Context
	client                    *link.Client
	pluginID, method, message string
	ui                        *uiRequest
	folder                    json.RawMessage
	channel                   json.RawMessage
	tab                       *tabRequest
	editor                    *editorRequest
	reply                     chan hostReply
}

type hostReply struct {
	result json.RawMessage
	err    error
}

type tabRequest struct {
	Plugin, ID string
	Params     json.RawMessage
}

type tabCallerKey struct{}

// Use the original call goroutine for the nested RPC. The window must remain
// free to handle the target's own callbacks, including registerPage.
func (d *Desktop) callTab(call hostCall) (json.RawMessage, error) {
	w, target := sessionFromContext(call.ctx), call.tab.Plugin
	client, ctx, release := d.pageCall(call.ctx, w)
	defer release()
	current := func() bool { return w.currentUISource(call.ctx, call.pluginID) && w.currentUISource(call.ctx, target) }
	if client != call.client || !current() {
		return nil, net.ErrClosed
	}
	sources := call.ctx.Value(uiSourceKey{}).(*uiSources)
	version := (*sources)[target].Version
	ctx = context.WithValue(ctx, tabCallerKey{}, call.pluginID)
	params := map[string]any{"caller": call.pluginID, "params": call.tab.Params}
	var result json.RawMessage
	err := client.CallVersion(ctx, target, version, target+".register", params, &result)
	if !current() {
		return nil, net.ErrClosed
	}
	return result, err
}

// Validate notification text and parameterless queries on the link goroutine.
func hostParams(method string, params json.RawMessage) (string, error) {
	if method != "apla.notification.show" {
		var compact bytes.Buffer
		if len(params) == 0 || json.Compact(&compact, params) == nil && (compact.String() == "{}" || compact.String() == "[]") {
			return "", nil
		}
		return "", errors.New("此内置方法不接受参数")
	}
	invalid := errors.New("通知仅接受 1 至 500 个字符的 message 字段")
	if len(params) > 8192 || !utf8.Valid(params) || !json.Valid(params) {
		return "", invalid
	}
	// Require exactly one key, including when a sender repeats the same key.
	dec := json.NewDecoder(bytes.NewReader(params))
	start, _ := dec.Token()
	key, _ := dec.Token()
	var message string
	if start != json.Delim('{') || key != "message" || dec.Decode(&message) != nil || dec.More() || utf8.RuneCountInString(message) > 500 {
		return "", invalid
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return "", invalid
	}
	return message, nil
}

// The outer plugin call can be waiting for this reply, so never use d.done or d.busy.
func (d *Desktop) callHost(ctx context.Context, client *link.Client, pluginID, method string, params json.RawMessage) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	call := hostCall{ctx: ctx, client: client, pluginID: pluginID, method: method, reply: make(chan hostReply, 1)}
	var err error
	if isUIMethod(method) {
		call.ui, err = decodeUIRequest(method, params)
	} else if method == "apla.connection.channel" {
		call.channel = params
	} else if method == "apla.plugins.registerTab" {
		call.tab = new(tabRequest)
		dec := json.NewDecoder(bytes.NewReader(params))
		dec.DisallowUnknownFields()
		if len(params) > 128<<10 || !utf8.Valid(params) || !json.Valid(params) || dec.Decode(call.tab) != nil ||
			!sdk.ValidPluginID(call.tab.Plugin) || !validUIID(call.tab.ID) || call.tab.ID != call.tab.Plugin ||
			len(call.tab.Params) == 0 || call.tab.Params[0] != '{' {
			return nil, errors.New("标签注册需要同名的 plugin、id 和对象参数 params")
		}
	} else if strings.HasPrefix(method, "apla.workspace.") && method != "apla.workspace.current" && slices.Contains(publicMethods("apla.workspace"), method) {
		call.folder = params
	} else {
		call.message, err = hostParams(method, params)
	}
	if err != nil {
		return nil, err
	}
	return d.submitHost(call)
}

func (d *Desktop) submitHost(call hostCall) (json.RawMessage, error) {
	ctx, client := call.ctx, call.client
	select {
	case d.hostCalls <- call:
		d.invalidate()
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-d.ctx.Done():
		return nil, d.ctx.Err()
	case <-client.Done():
		return nil, net.ErrClosed
	}
	select {
	case reply := <-call.reply:
		if reply.err == nil && call.tab != nil {
			return d.callTab(call)
		}
		if reply.err == nil && call.method == "apla.connection.channel" && call.channel != nil {
			grant := ctx.Value(sshGrantKey{}).(*sshGrant)
			return grant.openPeer(call)
		}
		return reply.result, reply.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-d.ctx.Done():
		return nil, d.ctx.Err()
	case <-client.Done():
		return nil, net.ErrClosed
	}
}

// ProcessHostCalls drains callbacks on the window event loop. Gio may wake an
// inactive window without a FrameEvent, so callbacks cannot depend on Layout.
func (d *Desktop) ProcessHostCalls() {
	for _, w := range d.sessions {
		for _, group := range w.groups {
			select {
			case err := <-group.opening:
				group.opening = nil
				if err != nil && w.ctx.Err() == nil {
					d.notify(w.path+" · "+err.Error(), true)
				}
			default:
			}
		}
	}
	// Leave new arrivals for the next event. A canceled caller cannot block the UI.
	for range len(d.hostCalls) {
		call := <-d.hostCalls
		result, err := d.dispatchHost(call)
		call.reply <- hostReply{result, err}
	}
}

func (d *Desktop) dispatchHost(call hostCall) (json.RawMessage, error) {
	if err := call.ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	if call.client == nil {
		return nil, net.ErrClosed
	}
	path, bound := link.WorkspaceFromContext(call.ctx)
	var endpoint string
	var external []link.Plugin
	w := sessionFromContext(call.ctx)
	if w != nil {
		// A reopened directory on the same core has a different session.
		if !bound || w.client != call.client || w.path != path || d.sessionFor(call.client, path) != w || w.ctx.Err() != nil {
			return nil, net.ErrClosed
		}
		endpoint, external = w.endpoint, d.sessionPlugins(w)
	} else {
		// Legacy calls have no workspace binding and may only use the current core.
		if bound || d.disconnected || d.client != call.client {
			return nil, net.ErrClosed
		}
		path, endpoint, external = d.workspace, d.endpoint, d.plugins
	}
	select {
	case <-call.client.Done():
		return nil, net.ErrClosed
	default:
	}
	if !slices.ContainsFunc(external, func(p link.Plugin) bool {
		return p.ID == call.pluginID && p.Enabled && p.Protocol == "jsonrpc"
	}) {
		return nil, errors.New("仅已启用的 JSON-RPC 插件可调用内置方法")
	}
	if caller, nested := call.ctx.Value(tabCallerKey{}).(string); nested && (w == nil || !w.currentUISource(call.ctx, caller) || call.method == "apla.plugins.registerTab") {
		return nil, errors.New("不允许递归注册标签或使用失效的调用方")
	}
	if call.editor != nil {
		return d.showEditor(w, call)
	}
	if call.ui != nil || call.folder != nil {
		// UI registrations must never follow the foreground across a session switch.
		if w == nil || d.sessionChanging(w) || !w.currentUISource(call.ctx, call.pluginID) {
			return nil, errors.New("界面操作需要稳定的工作区会话")
		}
		if call.folder != nil {
			if call.method == "apla.workspace.refreshItems" && call.ctx.Value(sidebarListKey{}) != nil {
				return nil, errors.New("不能在 sidebar.items 中刷新自身列表")
			}
			return d.handleFolder(w, call.pluginID, call.method, call.folder)
		}
		result, err := d.handleUI(w, call.pluginID, call.method, call.ui)
		if err == nil && call.ui.page != nil && call.ui.page.Open {
			if target, _ := call.ctx.Value(sidebarTargetKey{}).(*sidebarTarget); target != nil {
				target.opened = true
			}
		}
		return result, err
	}
	switch call.method {
	case "apla.workspace.current":
		return json.Marshal(map[string]string{"path": path})
	case "apla.layout.get":
		layout := map[string]any{
			"leftVisible": !d.prefs.HideLeft, "centerVisible": !d.prefs.HideCenter, "rightVisible": !d.prefs.HideRight && len(d.uiItems(UIRight)) != 0,
			"leftWidth": d.prefs.LeftWidth, "rightWidth": d.prefs.RightWidth, "pairRatio": d.prefs.PairRatio,
		}
		if nativePagesEnabled() {
			layout["goPage"] = true
			layout["cellGrid"] = true
		}
		return json.Marshal(layout)
	case "apla.settings.get":
		return json.Marshal(map[string]bool{"mute": d.prefs.Mute, "startOnDesktop": d.prefs.StartOnDesktop})
	case "apla.plugins.list":
		type plugin struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Version string   `json:"version"`
			Enabled bool     `json:"enabled"`
			Methods []string `json:"methods,omitempty"`
		}
		plugins := make([]plugin, 0, len(d.pages)+len(external))
		for _, p := range d.pages {
			plugins = append(plugins, plugin{ID: p.ID, Name: p.Title, Enabled: true, Methods: publicMethods(p.ID)})
		}
		plugins = append(plugins, plugin{ID: "apla.storage", Name: "插件存储", Enabled: true, Methods: publicMethods("apla.storage")})
		for _, p := range external {
			plugins = append(plugins, plugin{ID: p.ID, Name: p.Name, Version: p.Version, Enabled: p.Enabled})
		}
		return json.Marshal(map[string][]plugin{"plugins": plugins})
	case "apla.plugins.registerTab":
		if w == nil || w.path == "" || call.tab == nil || d.sessionChanging(w) || !w.currentUISource(call.ctx, call.pluginID) {
			return nil, errors.New("标签注册需要稳定的工作区会话")
		}
		target := call.tab.Plugin
		key := uiKey(w, target, target)
		if target == call.pluginID || target != call.tab.ID || !w.currentUISource(call.ctx, target) ||
			(findUI(d.eventsFor(w).tabs, key) == nil && !findUI(w.ui, key).pinnedEditor()) {
			return nil, errors.New("目标必须是其他已启用插件声明的同名固定标签")
		}
		return nil, nil // callHost invokes the authorized target off the window thread.
	case "apla.connection.sshInfo":
		return d.sshInfo(call, w)
	case "apla.connection.channel":
		return d.sshChannel(call, w)
	case "apla.connection.status":
		return json.Marshal(map[string]bool{"connected": true, "remote": strings.HasPrefix(endpoint, sshPrefix)})
	case "apla.notification.show":
		d.notify("插件「"+call.pluginID+"」 · "+call.message, false)
		return json.RawMessage(`{"ok":true}`), nil
	default:
		return nil, errors.New("未公开的内置方法")
	}
}

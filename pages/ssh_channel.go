package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk/nativeprompt"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

// Never serialize a profile. A connection ID expires when its client is replaced.
type sshInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	User      string `json:"user"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Connected bool   `json:"connected"`
}

func (d *Desktop) connectedSSH(e *desktopEndpoint) (sshInfo, bool) {
	if e.sshID == "" || e.fingerprint == "" || !strings.HasPrefix(e.name, sshPrefix) || d.endpointClient(e.name) != e.client || e.client == d.reconnecting {
		return sshInfo{}, false
	}
	addr := strings.TrimPrefix(e.name, sshPrefix)
	user, hostport, ok := strings.Cut(addr, "@")
	if !ok || user == "" {
		return sshInfo{}, false
	}
	host, text, explicit := strings.Cut(hostport, ":")
	port := 22
	if explicit {
		port, _ = strconv.Atoi(text)
	}
	if host == "" || port < 1 || port > 65535 {
		return sshInfo{}, false
	}
	name := addr
	for _, p := range d.prefs.Servers {
		if p.address() == addr && p.Fingerprint == e.fingerprint && p.Name != "" {
			name = p.Name
			break
		}
	}
	return sshInfo{e.sshID, name, user, host, port, true}, true
}

func (d *Desktop) sshInfo(call hostCall, w *workspaceSession) (json.RawMessage, error) {
	if w == nil || d.sessionChanging(w) || !w.currentUISource(call.ctx, call.pluginID) {
		return nil, net.ErrClosed
	}
	remote := w.endpoint != "本机"
	list := []sshInfo{}
	for _, e := range d.endpoints {
		if remote && e.client != w.client {
			continue
		}
		if info, ok := d.connectedSSH(e); ok {
			list = append(list, info)
		}
	}
	return json.Marshal(map[string]any{"remote": remote, "connections": list})
}

type sshGrantKey struct{}

type sshRequest = sshchannel.Request

type sshGrant struct {
	page     *pluginPage
	binding  *pageBinding
	mount    context.Context
	method   string
	request  sshRequest
	peer     *link.Client
	version  string
	approved bool
	used     bool // only accessed on the window thread
}

var confirmSSH = nativeprompt.Confirm

func decodeSSHRequest(raw json.RawMessage) (sshRequest, error) {
	var q sshRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > 2048 || !json.Valid(raw) || dec.Decode(&q) != nil || q.ID == "" || !q.Local.Valid() || !q.Remote.Valid() {
		return sshRequest{}, errors.New("无效的对等通道请求")
	}
	return q, nil
}

func describeEndpoint(e sshchannel.Endpoint) string {
	if e.Port == 0 {
		return fmt.Sprintf("监听 %s，优先使用端口 %d，不可用时自动分配", e.Host, e.Preferred)
	}
	action := "监听"
	if e.Operation == "dial" {
		action = "连接"
	}
	return action + " " + net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}

// Run the native prompt outside both the UI event loop and the plugin RPC.
// Only the exact page call can subsequently redeem the approved request.
func (d *Desktop) authorizeSSH(ctx context.Context, w *workspaceSession, grant *sshGrant, params json.RawMessage) (context.Context, error) {
	var envelope struct{ SSH json.RawMessage }
	if json.Unmarshal(params, &envelope) != nil || envelope.SSH == nil {
		return ctx, nil
	}
	q, err := decodeSSHRequest(envelope.SSH)
	if err != nil {
		return nil, err
	}
	grant.request = q
	ctx = context.WithValue(ctx, sshGrantKey{}, grant)
	raw, err := d.callHost(ctx, w.client, grant.page.owner, "apla.connection.channel", nil)
	if err != nil {
		return nil, err
	}
	var message string
	if err := json.Unmarshal(raw, &message); err != nil {
		return nil, err
	}
	if err := confirmSSH(ctx, message); err != nil {
		return nil, err
	}
	grant.approved = true
	return ctx, nil
}

// The UI thread validates the live binding before the prompt and again when
// the owner asks for its one-use IPC handle. A connection ID alone grants nothing.
func (d *Desktop) sshChannel(call hostCall, w *workspaceSession) (json.RawMessage, error) {
	denied := errors.New("需要在可见的工作区页面授权对等通道")
	grant, _ := call.ctx.Value(sshGrantKey{}).(*sshGrant)
	if grant == nil || grant.used || grant.mount.Err() != nil || w == nil || d.sessionChanging(w) || !w.currentUISource(call.ctx, call.pluginID) || call.ctx.Value(tabCallerKey{}) != nil {
		return nil, denied
	}
	if grant.approved {
		grant.used = true
		q, err := decodeSSHRequest(call.channel)
		if err != nil || q != grant.request {
			return nil, denied
		}
	} else if call.channel != nil {
		return nil, denied
	}
	p := grant.page
	entry := findUI(w.ui, uiKey(w, call.pluginID, p.registration.ID))
	if entry == nil || entry.region != UITab || entry.page != p || p.owner != call.pluginID || p.session != w ||
		p.registration.SSHMethod != grant.method || !strings.HasPrefix(grant.method, p.owner+".") ||
		p.binding.Load() != grant.binding || !d.pageVisible(entry) || p.closing || p.server == nil || !p.server.KeepingAlive() {
		return nil, denied
	}
	q := grant.request
	for _, e := range d.endpoints {
		if e.sshID != q.ID {
			continue
		}
		info, ok := d.connectedSSH(e)
		if !ok || q.Server != info.User+"@"+info.Host || q.ServerPort != info.Port {
			break
		}
		peer := e.client
		if w.endpoint != "本机" {
			if w.client != e.client {
				return nil, denied
			}
			peer = d.endpointClient("本机")
			if peer == nil {
				return nil, errors.New("请先在此窗口连接本机内核")
			}
		}
		version := (*w.uiSources.Load())[call.pluginID].Version
		if !grant.approved {
			grant.peer, grant.version = peer, version
			return json.Marshal(fmt.Sprintf("允许两端的插件 %q（%s）通过已登录的会话通信？\n服务器 %s:%d\n本机%s\n服务器%s\n工作区 %q\n授权仅在本次连接和页面有效期间生效。", call.pluginID, version, q.Server, q.ServerPort, describeEndpoint(q.Local), describeEndpoint(q.Remote), w.path))
		}
		if grant.peer != peer || grant.version != version || version == "" {
			return nil, denied
		}
		return nil, nil
	}
	return nil, errors.New("SSH 连接已失效，请刷新后重新选择")
}

// Both sides are pinned by their cores. Keep blocking IPC off the window
// thread and end the pair as soon as either stream or the page goes away.
func (grant *sshGrant) openPeer(call hostCall) (json.RawMessage, error) {
	w := sessionFromContext(call.ctx)
	remote := w.endpoint != "本机"
	endpoint := grant.request.Remote
	if remote {
		endpoint = grant.request.Local
	}
	params, _ := json.Marshal(endpoint)
	ctx, cancel := context.WithCancel(grant.mount)
	detach := context.AfterFunc(w.ctx, cancel)
	stop := context.AfterFunc(call.ctx, cancel)
	release := func() { stop(); detach(); cancel() }
	peer, err := grant.peer.OpenPeer(ctx, call.pluginID, grant.version, params)
	if err != nil {
		release()
		return nil, fmt.Errorf("无法连接对端插件，请确认两端内核已更新并启用同版本插件 %q（%s）", call.pluginID, grant.version)
	}
	conn, ticket, err := call.client.AttachPeer(link.WithWorkspace(ctx, w.path), call.pluginID, grant.version)
	if err != nil || !stop() || ctx.Err() != nil || grant.page.binding.Load() != grant.binding {
		release()
		peer.Close()
		if conn != nil {
			conn.Close()
		}
		return nil, errors.New("当前插件通道不可用，请检查内核版本和页面连接")
	}
	go func() {
		defer release()
		done := make(chan struct{})
		go func() { defer close(done); io.Copy(peer, conn); cancel() }()
		io.Copy(conn, peer)
		cancel()
		peer.Close()
		conn.Close()
		<-done
	}()
	return json.Marshal(struct {
		sshchannel.Ticket
		Remote bool `json:"remote"`
	}{ticket, remote})
}

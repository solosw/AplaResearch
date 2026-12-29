package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

const loopback = "127.0.0.1"

var sshDestination = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*@[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

type forwardSpec struct {
	ConnectionID string `json:"connectionId,omitempty"`
	Target       string `json:"target"`
	SSHPort      int    `json:"sshPort"`
	LocalPort    int    `json:"localPort"`
	RemotePort   int    `json:"remotePort"`
	Reverse      bool   `json:"reverse"`
}

type channelGrant struct {
	sshchannel.Ticket
	Remote *bool `json:"remote"`
}

func (s forwardSpec) validate(draft bool) error {
	if s.LocalPort < 0 || s.LocalPort > 65535 || s.RemotePort < 0 || s.RemotePort > 65535 || (s.Reverse && s.LocalPort == 0) || (!s.Reverse && s.RemotePort == 0) {
		return errors.New("服务端口必须为 1–65535，监听端口可留空")
	}
	if draft && s.Target == "" && s.SSHPort == 0 {
		return nil
	}
	if len(s.Target) > 320 || !sshDestination.MatchString(s.Target) || s.SSHPort < 1 || s.SSHPort > 65535 || (!draft && !sessionID.MatchString(s.ConnectionID)) {
		return errors.New("请选择已登录的服务器")
	}
	return nil
}

type forwardStatus struct {
	Status  string `json:"status"`
	Error   string `json:"error"`
	Traffic string `json:"traffic"`
}

type forwardUpdate struct {
	forwardStatus
	port int // Actual listener port, on either end.
}

type portForward struct {
	spec       forwardSpec
	id         string
	remote     bool
	state      atomic.Pointer[forwardUpdate]
	remembered bool
	cancel     context.CancelFunc
	done       chan struct{}
}

func (f *portForward) stop() {
	f.cancel()
	<-f.done
}

type portForwards struct {
	mu       sync.Mutex
	items    []*portForward
	closed   bool
	savedDir string
}

func newPortForwards() *portForwards { return &portForwards{} }

func (p *portForwards) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, f := range p.items {
		p.remember(f)
		f.stop()
	}
	p.items = nil
}

func (p *portForwards) Call(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.closed {
		return nil, errors.New("端口映射会话已关闭")
	}
	switch method {
	case "ports.saved", "ports.forget":
		return p.saved(method, raw)
	case "ports.list":
	case "ports.start":
		var input struct {
			forwardSpec
			Channel channelGrant `json:"channel"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || !input.Channel.Valid() || input.Channel.Remote == nil {
			return nil, errors.New("端口映射授权无效")
		}
		if err := input.validate(false); err != nil {
			return nil, err
		}
		if err := p.ensure(ctx, input.forwardSpec, input.Channel); err != nil {
			return nil, err
		}
	case "ports.stop", "ports.browse":
		var req struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &req) != nil || req.ID == "" {
			return nil, errors.New("缺少端口映射 ID")
		}
		for i, f := range p.items {
			if f.id == req.ID {
				if method == "ports.browse" {
					return f.browse()
				}
				f.stop()
				p.items = slices.Delete(p.items, i, i+1)
				if p.savedDir != "" {
					if err := p.forget(f.spec.mappingKey()); err != nil {
						return nil, err
					}
				}
				break
			}
		}
		if method == "ports.browse" {
			return nil, errors.New("端口映射不存在")
		}
	default:
		return nil, errors.New("未知的端口映射操作")
	}
	type item struct {
		ID   string `json:"id"`
		Auto bool   `json:"auto"`
		forwardSpec
		forwardStatus
	}
	items := make([]item, 0, len(p.items))
	for _, f := range p.items {
		p.remember(f)
		update := f.state.Load()
		spec := f.spec
		auto := spec.LocalPort == 0 || spec.RemotePort == 0
		if spec.Reverse {
			spec.RemotePort = update.port
		} else {
			spec.LocalPort = update.port
		}
		items = append(items, item{f.id, auto, spec, update.forwardStatus})
	}
	return json.Marshal(map[string]any{"available": true, "items": items})
}

func (f *portForward) browse() (json.RawMessage, error) {
	update := f.state.Load()
	if f.remote || f.spec.Reverse || update.Status != "running" || update.port < 1 || update.port > 65535 {
		return nil, errors.New("仅可打开本机工作区运行中的正向映射")
	}
	if err := openBrowser("http://localhost:" + strconv.Itoa(update.port)); err != nil {
		return nil, errors.New("无法打开系统浏览器")
	}
	return json.RawMessage(`{"ok":true}`), nil
}

var openBrowser = func(address string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", address)
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func (p *portForwards) ensure(parent context.Context, s forwardSpec, grant channelGrant) error {
	for i, f := range p.items {
		if f.spec.mappingKey() != s.mappingKey() {
			continue
		}
		if f.state.Load().Status != "failed" {
			if f.spec != s {
				return errors.New("该服务已有映射，请先停止原映射再更换连接或监听端口")
			}
			return nil
		}
		f.stop()
		p.items = slices.Delete(p.items, i, i+1)
		break
	}
	if len(p.items) >= 16 {
		return errors.New("每个面板最多保留 16 条映射，请先停止不再使用的映射")
	}
	ctx, cancel := context.WithCancel(parent)
	f := &portForward{spec: s, remote: *grant.Remote, id: rand.Text(), cancel: cancel, done: make(chan struct{})}
	port := s.LocalPort
	if s.Reverse {
		port = s.RemotePort
	}
	report := func(status forwardStatus) { f.state.Store(&forwardUpdate{status, port}) }
	report(forwardStatus{Status: "starting"})
	p.items = append(p.items, f)
	go func() {
		defer close(f.done)
		defer cancel()
		err := bridgeRelayTCP(ctx, grant, s, func(actual int) {
			port = actual
			report(forwardStatus{Status: "running"})
		}, tcpDialReporter(s, report))
		if ctx.Err() == nil {
			report(forwardStatus{Status: "failed", Error: err.Error()})
		}
	}()
	return nil
}

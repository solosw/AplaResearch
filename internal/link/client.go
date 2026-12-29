package link

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

const maxHostCalls = 16

type workspaceKey struct{}

// WithWorkspace binds plugin calls and streams to a workspace on the core host.
// An empty path explicitly requests no workspace.
func WithWorkspace(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, workspaceKey{}, path)
}

// WorkspaceFromContext reports the explicit binding, if any.
func WorkspaceFromContext(ctx context.Context) (string, bool) {
	path, ok := ctx.Value(workspaceKey{}).(string)
	return path, ok
}

type hostHandler = func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

type Client struct {
	session *yamux.Session
	mu      sync.Mutex
	handler hostHandler
}

func New(conn io.ReadWriteCloser) (*Client, error) {
	session, err := yamux.Client(conn, nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Client{session: session}, nil
}

// SetHostHandler configures callbacks for subsequent calls. A nil handler disables them.
func (c *Client) SetHostHandler(fn func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)) {
	c.mu.Lock()
	c.handler = fn
	c.mu.Unlock()
}

func (c *Client) Close() error          { return c.session.Close() }
func (c *Client) Done() <-chan struct{} { return c.session.CloseChan() }

// Yamux Close only sends FIN. Also interrupt reads and release the context hook.
type channel struct {
	net.Conn
	stop func()
}

func (s *channel) Close() error { s.stop(); s.SetDeadline(time.Now()); return s.Conn.Close() }

func (c *Client) exchange(ctx context.Context, req Request) (Reply, net.Conn, error) {
	var rep Reply
	if err := ctx.Err(); err != nil {
		return rep, nil, err
	}
	stream, err := c.session.OpenStream()
	if err != nil {
		return rep, nil, err
	}
	deadline := time.Now().Add(15 * time.Second)
	stream.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { stream.SetDeadline(time.Now()); stream.Close() })
	ch := &channel{stream, func() { stop() }}
	c.mu.Lock()
	handler := c.handler
	c.mu.Unlock()
	req.Version = Version
	if req.Op == "call" || req.Op == "stream" || req.Op == "pin" {
		if path, ok := WorkspaceFromContext(ctx); ok {
			req.Workspace = &path
		}
	}
	req.HostCalls = req.Op == "call" && handler != nil
	err = Write(ch, req)
	for n := 0; err == nil; n++ {
		var next Reply
		if err = Read(ch, &next); err != nil {
			break
		}
		cb := next.Callback
		if cb == nil {
			rep = next
			break
		}
		if !req.HostCalls || cb.Version != Version || cb.Op != "host.call" ||
			req.ID == "" || cb.ID != req.ID || cb.Method == "" || next.Error != "" || next.Snapshot != nil {
			err = errors.New("无效的插件宿主回调")
			break
		}
		if n >= maxHostCalls {
			err = errors.New("插件宿主回调次数超过限制")
			break
		}
		var answer Reply
		answer, err = c.hostCall(ctx, deadline, handler, req.ID, cb)
		if err == nil {
			err = Write(ch, answer)
		}
	}
	if err == nil && rep.Error != "" {
		err = errors.New(rep.Error)
	}
	// Asset bytes follow the reply on the same stream, under its original deadline.
	if err == nil && req.Op == PageAssetOp && ctx.Err() == nil {
		return rep, ch, nil
	}
	if err == nil && longLived(req.Op) {
		if req.Op == "peer.open" || req.Op == "peer.attach" {
			stop()
			ch.stop = c.watchPeer(ctx, stream)
		}
		ch.SetDeadline(time.Time{})
		if ctx.Err() == nil {
			return rep, ch, nil
		}
	}
	ch.Close()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return rep, nil, err
}

// Wait for one handler at a time, without keeping the exchange blocked on a
// handler that is still unwinding after cancellation or session shutdown.
func (c *Client) hostCall(parent context.Context, deadline time.Time, handler hostHandler, id string, cb *Request) (Reply, error) {
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Reply{}, err
	}
	if c.session.IsClosed() {
		return Reply{}, yamux.ErrSessionShutdown
	}
	done := make(chan Reply, 1)
	go func() {
		result, err := handler(ctx, id, cb.Method, cb.Params)
		if err != nil {
			done <- Reply{Error: err.Error()}
		} else {
			done <- Reply{Result: result}
		}
	}()
	select {
	case <-ctx.Done():
		return Reply{}, ctx.Err()
	case <-c.Done():
		return Reply{}, yamux.ErrSessionShutdown
	case rep := <-done:
		return rep, ctx.Err()
	}
}

func (c *Client) Update(ctx context.Context, req Request) (*Snapshot, error) {
	if req.ArchiveVersion != "" || req.ArchiveSize != 0 || req.Op == ArchiveOp || req.Op == "install" || req.Op == "update" {
		return nil, errors.New("请通过 UpdateArchive 上传 ZIP 插件包")
	}
	if longLived(req.Op) || req.Op == PageAssetOp {
		return nil, errors.New("流式操作不能通过 Update 请求")
	}
	rep, _, err := c.exchange(ctx, req)
	if err == nil && rep.Snapshot == nil {
		err = errors.New("内核未返回插件列表")
	}
	return rep.Snapshot, err
}
func (c *Client) Call(ctx context.Context, id, method string, params, result any) error {
	return c.CallVersion(ctx, id, "", method, params, result)
}

// CallVersion prevents a mounted page from calling a replacement installation.
func (c *Client) CallVersion(ctx context.Context, id, version, method string, params, result any) error {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = data
	}
	rep, _, err := c.exchange(ctx, Request{Op: "call", ID: id, PluginVersion: version, Method: method, Params: raw})
	if err != nil || result == nil {
		return err
	}
	return json.Unmarshal(rep.Result, result)
}

// PinPlugin holds the installed version between short-lived worker RPCs.
func (c *Client) PinPlugin(ctx context.Context, id, version string) (io.Closer, error) {
	_, conn, err := c.exchange(ctx, Request{Op: "pin", ID: id, Path: version})
	return conn, err
}

// OpenStream yields the plugin's raw stdin/stdout until ctx ends or the caller closes it.
func (c *Client) OpenStream(ctx context.Context, id string) (net.Conn, error) {
	_, conn, err := c.exchange(ctx, Request{Op: "stream", ID: id})
	return conn, err
}

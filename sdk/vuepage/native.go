package vuepage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode/utf8"
)

// VueSource returns the same global Vue build and license used by Open.
func VueSource() string { return "/*\n" + license + "*/\n" + vue }

// OpenNative binds a Vue component without a listener, browser URL or editor
// endpoint. The host runs the component and exposes only CallNative and
// KeepNative to it, never the Page itself.
func OpenNative(source string, methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (*Page, error) {
	if err := Validate(source, methods); err != nil {
		return nil, err
	}
	return openControls(methods, call)
}

// OpenControls gives native Go controls the page bridge and lease lifecycle
// without a script, web server or browser API.
func OpenControls(methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (*Page, error) {
	if err := ValidateMethods(methods); err != nil {
		return nil, err
	}
	return openControls(methods, call)
}

func openControls(methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (*Page, error) {
	h, cancel, err := newBridge(methods, call)
	if err != nil {
		return nil, err
	}
	// Guard direct calls, heartbeats and close callbacks on their own goroutines.
	h.call = func(ctx context.Context, method string, params json.RawMessage) (result json.RawMessage, err error) {
		defer func() {
			if recover() != nil {
				err = errors.New("页面调用异常")
			}
		}()
		return call(ctx, method, params)
	}
	return &Page{
		native: h, theme: &h.theme, drag: &h.drag, leases: &h.leases,
		close: sync.OnceFunc(func() {
			cancel()
			h.drag.disconnect(nil)
		}),
	}, nil
}

// NativeTheme returns the CSS theme class, stylesheet and notification for the
// next change. Read the snapshot again after the notification channel closes.
func (p *Page) NativeTheme() (kind, css string, changed <-chan struct{}) {
	t, changed := p.theme.snapshot()
	return t.kind, t.css, changed
}

// NativeDrag replaces the embedded drag subscriber. Stop reading when the
// host's mount ends and invoke the returned function to unsubscribe.
func (p *Page) NativeDrag() (<-chan []byte, func()) {
	if p.native == nil {
		return nil, func() {}
	}
	events := p.drag.connect(p.leases.ctx)
	return events, func() { p.drag.disconnect(events) }
}

// Native calls account for the same JSON envelope as the browser transport.
func (p *Page) beginNative(ctx context.Context, method string, params json.RawMessage, cleanup string, lease bool) (json.RawMessage, error) {
	h := p.native
	if h == nil {
		return nil, errors.New("页面未启用原生调用")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := h.leases.ctx.Err(); err != nil {
		return nil, err
	}
	if !h.allowed[method] || lease && !h.allowed[cleanup] {
		return nil, errors.New("页面未注册此方法")
	}
	limit := maxBytes
	if lease {
		limit = 8192
	} else if params == nil {
		params = json.RawMessage("{}")
	}
	if len(params)+len(method)+len(cleanup) > limit {
		return nil, errors.New("页面请求超过大小限制")
	}
	name, _ := json.Marshal(method)
	size := len(`{"method":,"params":}`) + len(name) + len(params)
	if lease {
		end, _ := json.Marshal(cleanup)
		size += len(`,"close":`) + len(end)
	}
	if size > limit {
		return nil, errors.New("页面请求超过大小限制")
	}
	params = bytes.Trim(params, " \t\r\n")
	if !utf8.Valid(params) || !json.Valid(params) || params[0] != '{' && params[0] != '[' {
		return nil, errors.New("参数必须为对象或数组")
	}
	select {
	case h.slots <- struct{}{}:
		// The callback or heartbeat may outlive the caller's buffer.
		return bytes.Clone(params), nil
	default:
		return nil, errors.New("页面并发调用过多")
	}
}

// CallNative invokes an allowed method with Open's timeout and concurrency
// budget. A callback still unwinding after cancellation retains its slot.
func (p *Page) CallNative(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
	params, err := p.beginNative(ctx, method, params, "", false)
	if err != nil {
		return nil, err
	}
	h := p.native
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	detach := context.AfterFunc(h.leases.ctx, cancel)
	defer detach()
	done := make(chan struct{})
	var result json.RawMessage
	go func() {
		defer close(done)
		defer func() { <-h.slots }()
		if ctx.Err() == nil && h.leases.ctx.Err() == nil {
			result, err = h.call(ctx, method, params)
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-done:
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if h.leases.ctx.Err() != nil {
		return nil, h.leases.ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if !validResult(result) {
		return nil, errResult
	}
	return result, nil
}

// KeepNative registers a page-scoped heartbeat. The returned function retires
// the lease without cleanup, just like the release function from apla.keepAlive.
func (p *Page) KeepNative(ctx context.Context, method string, params json.RawMessage, cleanup string) (func(), error) {
	params, err := p.beginNative(ctx, method, params, cleanup, true)
	if err != nil {
		return nil, err
	}
	defer func() { <-p.native.slots }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	id, _, err := p.native.registerLease(ctx, method, params, cleanup)
	if err != nil {
		return nil, err
	}
	return func() { p.leases.release(id) }, nil
}

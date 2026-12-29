package vuepage

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// JavaScript timers can stop when the application is hidden. The page server
// lives until the workbench closes the tab, independently of its native view.
type pageLeases struct {
	ctx     context.Context
	mu      sync.Mutex
	active  map[string]context.CancelFunc
	pin     func(context.Context) (io.Closer, error)
	renew   chan struct{}
	workers sync.WaitGroup
}

type cleanupKey struct{}

// IsCleanup identifies the final callback while its workspace is closing.
func IsCleanup(ctx context.Context) bool { return ctx.Value(cleanupKey{}) == true }

// SetPin attaches the owning core. Replacing it wakes every active lease
// to pin the new connection and ping immediately, even with hidden webviews.
func (p *Page) SetPin(pin func(context.Context) (io.Closer, error)) {
	p.leases.mu.Lock()
	p.leases.pin = pin
	if p.leases.renew != nil {
		close(p.leases.renew)
	}
	p.leases.renew = make(chan struct{})
	p.leases.mu.Unlock()
}

// WaitForWorkers is called only after Close, before dropping the core connection.
func (p *Page) WaitForWorkers() {
	p.leases.mu.Lock()
	p.leases.mu.Unlock() // synchronize with the last registration before cancellation
	p.leases.workers.Wait()
}

// KeepingAlive reports whether closing the page could interrupt a worker.
func (p *Page) KeepingAlive() bool {
	p.leases.mu.Lock()
	defer p.leases.mu.Unlock()
	return len(p.leases.active) != 0
}

func (h *handler) lease(w http.ResponseWriter, body []byte) {
	var req struct {
		Method, Close, Release string
		Params                 json.RawMessage
	}
	if json.Unmarshal(body, &req) != nil {
		fail(w, http.StatusBadRequest, "无效的保活请求")
		return
	}
	l := &h.leases
	if req.Release != "" {
		l.mu.Lock()
		if stop := l.active[req.Release]; stop != nil {
			delete(l.active, req.Release)
			stop()
		}
		l.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]bool{"result": true})
		return
	}
	if !h.allowed[req.Method] || !h.allowed[req.Close] {
		fail(w, http.StatusForbidden, "页面未注册保活或关闭方法")
		return
	}
	if len(req.Params) == 0 || req.Params[0] != '{' {
		fail(w, http.StatusBadRequest, "保活参数必须为对象")
		return
	}
	l.mu.Lock()
	if len(l.active) >= cap(h.slots) || l.ctx.Err() != nil {
		l.mu.Unlock()
		fail(w, http.StatusTooManyRequests, "页面保活任务过多或已关闭")
		return
	}
	id := rand.Text()
	ctx, stop := context.WithCancel(l.ctx)
	l.active[id] = stop
	pin, renew := l.pin, l.renew
	l.workers.Add(1)
	l.mu.Unlock()
	var hold io.Closer
	if pin != nil {
		var err error
		hold, err = pin(ctx)
		if err != nil {
			stop()
			l.mu.Lock()
			delete(l.active, id)
			l.mu.Unlock()
			l.workers.Done()
			fail(w, http.StatusConflict, err.Error())
			return
		}
	}
	go func() {
		defer l.workers.Done()
		h.keepAlive(ctx, id, req.Method, req.Close, req.Params, hold, renew)
	}()
	json.NewEncoder(w).Encode(map[string]string{"result": id})
}

func (h *handler) keepAlive(ctx context.Context, id, method, closeMethod string, params json.RawMessage, hold io.Closer, renew <-chan struct{}) {
	l := &h.leases
	defer func() {
		if hold != nil {
			hold.Close()
		}
	}()
	defer func() {
		l.mu.Lock()
		stop := l.active[id]
		delete(l.active, id)
		l.mu.Unlock()
		if stop == nil { // Explicit release: the caller handles shutdown.
			return
		}
		stop()
		if l.ctx.Err() != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = h.call(context.WithValue(cleanup, cleanupKey{}, true), closeMethod, params)
		}
	}()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-renew:
			if hold != nil {
				hold.Close()
				hold = nil
			}
		case <-ticker.C:
		}
		if hold == nil && renew != nil {
			l.mu.Lock()
			pin := l.pin
			renew = l.renew
			l.mu.Unlock()
			if pin != nil {
				var err error
				hold, err = pin(ctx)
				if err != nil {
					continue
				}
			}
		}
		select {
		case h.slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		ping, cancel := context.WithTimeout(ctx, 10*time.Second)
		result, err := h.call(ping, method, params)
		cancel()
		<-h.slots
		// Only a definitive negative reply retires a worker. Lost replies
		// must not reset it or trigger a repeat of the user's last action.
		if err == nil && string(result) == "false" {
			return
		}
	}
}

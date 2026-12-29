package core

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
	"github.com/solosw/AplaResearch/sdk/rpc"
	"github.com/solosw/AplaResearch/sdk/workerlock"
)

const idleLimit = 90 * time.Second

// Entries are private to one core connection. The server mutex covers metadata,
// never process startup, callbacks, or waiting for a process to exit.
type resident struct {
	info        pluginworker.Info
	proc        *rpc.Process
	ready, done chan struct{}
	cancel      context.CancelFunc
	users       int
	closing     bool
}

// Separate long reads from input, cancellation and permission replies. A small
// bounded pool lets independent documents make progress during concurrent polls.
func (srv *server) borrow(ctx context.Context, p store.Plugin, workspace, method string, release *func()) (*rpc.Process, func(), error) {
	kind := "rpc"
	if strings.HasSuffix(method, ".poll") {
		kind = "poll"
	}
	srv.mu.Lock()
	if err := ctx.Err(); err != nil {
		srv.mu.Unlock()
		return nil, nil, err
	}
	if !srv.store.Enabled(p.ID) {
		srv.mu.Unlock()
		return nil, nil, errors.New("插件已停用")
	}
	var chosen *resident
	count := 0
	for r := range srv.pool {
		if r.closing || r.info.Plugin != p.ID || r.info.Workspace != workspace || r.info.Kind != kind {
			continue
		}
		if r.proc != nil {
			select {
			case <-r.proc.Done():
				continue
			default:
			}
		}
		count++
		if chosen == nil || r.users < chosen.users {
			chosen = r
		}
	}
	if chosen == nil || (chosen.users > 0 && count < 4) {
		start, cancel := context.WithCancel(ctx)
		now := time.Now()
		chosen = &resident{
			info:  pluginworker.Info{Plugin: p.ID, ID: rand.Text(), Workspace: workspace, Kind: kind, StartedAt: now, LastActive: now, State: "starting"},
			ready: make(chan struct{}), done: make(chan struct{}), cancel: cancel,
		}
		srv.pool[chosen] = struct{}{}
		pin := *release
		*release = nil
		r := chosen
		srv.monitors.Go(func() { srv.monitor(start, r, p, pin) })
	}
	r := chosen
	r.users++
	srv.mu.Unlock()
	done := func() { srv.mu.Lock(); r.users--; r.info.LastActive = time.Now(); srv.mu.Unlock() }
	select {
	case <-ctx.Done():
		done()
		return nil, nil, ctx.Err()
	case <-r.ready:
	}
	if r.proc == nil {
		done()
		return nil, nil, errors.New(r.info.ExitError)
	}
	return r.proc, done, nil
}

func (srv *server) monitor(ctx context.Context, r *resident, p store.Plugin, release func()) {
	defer close(r.done)
	defer release()
	proc, err := rpc.Start(ctx, p.Executable, p.DataPath, p.LogPath, r.info.Workspace, srv.owner)
	r.cancel()
	srv.mu.Lock()
	if err == nil {
		r.proc = proc
		r.info.PID = proc.PID()
		r.info.State = "running"
		close(r.ready)
		srv.mu.Unlock()
		err = proc.Wait()
		srv.mu.Lock()
	}
	delete(srv.pool, r)
	r.info.State = "exited"
	r.info.ExitedAt = time.Now()
	if err != nil {
		r.info.State = "failed"
		r.info.ExitError = err.Error()
	}
	if proc == nil {
		close(r.ready)
	}
	srv.exits = append(srv.exits, link.ProcessInfo{Info: r.info})
	if len(srv.exits) > 32 {
		srv.exits = srv.exits[1:]
	}
	srv.mu.Unlock()
}

// Mark first, under srv.mu, so a concurrent reopen cannot reuse a dying process.
func (srv *server) retire(match func(*resident) bool) []*resident {
	var out []*resident
	for r := range srv.pool {
		if match(r) {
			r.closing = true
			r.cancel()
			out = append(out, r)
		}
	}
	return out
}

func closeResidents(entries []*resident) {
	var group sync.WaitGroup
	for _, r := range entries {
		group.Go(func() {
			<-r.ready
			if r.proc != nil {
				_ = r.proc.Close()
			}
			<-r.done
		})
	}
	group.Wait()
}

func (srv *server) reap(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			srv.mu.Lock()
			enabled := make(map[string]bool)
			disabled := func(id string) bool {
				if _, ok := enabled[id]; !ok {
					enabled[id] = srv.store.Enabled(id)
				}
				return !enabled[id]
			}
			for task := range srv.tasks {
				if disabled(task.plugin) {
					task.cancel()
				}
			}
			old := srv.retire(func(r *resident) bool {
				return r.users == 0 && now.Sub(r.info.LastActive) >= idleLimit || disabled(r.info.Plugin)
			})
			srv.mu.Unlock()
			closeResidents(old)
		}
	}
}

func (srv *server) shutdown() {
	srv.mu.Lock()
	old := srv.retire(func(*resident) bool { return true })
	srv.mu.Unlock()
	var windows sync.WaitGroup
	windows.Go(func() { srv.stopWorkers("") })
	closeResidents(old)
	srv.monitors.Wait()
	windows.Wait()
}

func (srv *server) stopWorkers(workspace string) {
	var workers sync.WaitGroup
	plugins, _ := srv.store.Plugins()
	for _, p := range plugins {
		if p.Persistent {
			workers.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if workspace == "" {
					_ = pluginworker.StopOwner(ctx, p.DataPath, srv.owner)
				} else {
					_ = pluginworker.StopWorkspace(ctx, p.DataPath, srv.owner, workspace)
				}
			})
		}
	}
	workers.Wait()
}

func (srv *server) toggle(ctx context.Context, req link.Request) error {
	id, enabled := req.ID, req.Enabled
	srv.mu.Lock()
	p, err := srv.find(id)
	if err == nil {
		err = srv.store.SetEnabledConfirmed(id, enabled, req.Activation)
	}
	if err != nil || enabled {
		srv.mu.Unlock()
		return err
	}
	for task := range srv.tasks {
		if task.plugin == id {
			task.cancel()
		}
	}
	old := srv.retire(func(r *resident) bool { return r.info.Plugin == id })
	srv.mu.Unlock()
	closeResidents(old)
	stop, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Other cores revoke their own tasks in reap. Do not acknowledge disable
	// while an old stream, page or RPC still owns the shared installation lock.
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := srv.store.CheckUpdate(id); !errors.Is(err, store.ErrRunning) {
			return err
		}
		// A retiring RPC in another core may still be registering a worker.
		// Pin before rechecking: re-enable requires an exclusive run lock, so
		// StopAll cannot accidentally terminate a new generation's workers.
		if p.Persistent {
			pin, err := workerlock.HoldWorker(p.DataPath, id)
			if err != nil {
				return err
			}
			enabled := srv.store.Enabled(id)
			if !enabled {
				err = pluginworker.StopAll(stop, p.DataPath)
			}
			pin.Close()
			if enabled || err != nil {
				return err
			}
		} else if srv.store.Enabled(id) {
			return nil
		}
		select {
		case <-stop.Done():
			return store.ErrRunning
		case <-tick.C:
		}
	}
}

func (srv *server) processRequest(ctx context.Context, stream net.Conn, req link.Request) error {
	p, err := srv.find(req.ID)
	if err != nil {
		return err
	}
	if !p.Persistent {
		return errors.New("插件未声明常驻进程")
	}
	workers, err := pluginworker.List(p.DataPath)
	if err != nil {
		return err
	}
	var out []link.ProcessInfo
	for _, w := range workers {
		if w.Plugin != p.ID {
			continue
		}
		canStop := w.Owner == srv.owner && w.Owner != "" && w.ExitedAt.IsZero() && w.State != "stopping"
		if req.Op == "process.stop" && w.ID == req.Path && canStop {
			stop, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := pluginworker.StopOwned(stop, p.DataPath, w.ID, srv.owner); err != nil {
				return err
			}
			return link.Write(stream, link.Reply{})
		}
		w.Owner = ""
		out = append(out, link.ProcessInfo{Info: w, CanStop: canStop})
	}
	if req.Op == "process.stop" {
		return errors.New("该进程已结束或不属于当前连接")
	}
	srv.mu.Lock()
	for r := range srv.pool {
		if r.info.Plugin != p.ID {
			continue
		}
		info := r.info
		if r.closing {
			info.State = "stopping"
		} else if r.users > 0 && r.proc != nil {
			info.State = "busy"
		}
		out = append(out, link.ProcessInfo{Info: info})
	}
	for _, e := range srv.exits {
		if e.Plugin == p.ID {
			out = append(out, e)
		}
	}
	srv.mu.Unlock()
	for i, w := range out {
		if w.PID > 0 && w.ExitedAt.IsZero() && (w.Kind == "rpc" || w.Kind == "poll") {
			out[i].RSSBytes = pluginworker.RSSBytes(w.PID)
		}
	}
	slices.SortFunc(out, func(a, b link.ProcessInfo) int {
		if a.ExitedAt.IsZero() != b.ExitedAt.IsZero() {
			if a.ExitedAt.IsZero() {
				return -1
			}
			return 1
		}
		return b.StartedAt.Compare(a.StartedAt)
	})
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return link.Write(stream, link.Reply{Result: data})
}

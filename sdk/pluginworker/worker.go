package pluginworker

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/solosw/AplaResearch/sdk/workerlock"
)

// Lease applies only to sessions renewed by authenticated page traffic. Native
// windows live until the user closes them or their owning desktop disconnects.
type Lease struct {
	Idle, MaxBusy time.Duration
	Busy          func() bool
}

func (l Lease) next(elapsed time.Duration) time.Duration {
	if elapsed < l.Idle {
		return l.Idle - elapsed
	}
	if elapsed < l.MaxBusy && l.Busy != nil && l.Busy() {
		return min(l.Idle, l.MaxBusy-elapsed)
	}
	return 0
}

type Worker struct {
	ctx       context.Context
	stop      context.CancelFunc
	lease     Lease
	mu        sync.Mutex
	active    time.Time
	owner     string
	retired   map[string]bool
	stopping  bool
	pid       int
	childExit string
}

func (w *Worker) Context() context.Context { return w.ctx }
func (w *Worker) SetChild(pid int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pid, w.childExit = pid, ""
}

// Only publish OS exit status. Diagnostics may contain private command data.
func (w *Worker) ChildDone(pid int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pid != pid {
		return
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		w.childExit = "exit status 0"
	case errors.As(err, &exit):
		w.childExit = exit.ProcessState.String()
	default:
		w.childExit = "unknown"
	}
}

// Accept is called only after the private page credential and request fields
// have been checked. The first call on a replacement core can be a poll or a
// close, before its first heartbeat. Legacy requests do not carry an owner.
func (w *Worker) Accept(owner string, closing bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopping || w.ctx.Err() != nil || w.retired[owner] {
		return false
	}
	if owner != "" && owner != w.owner {
		if w.owner != "" {
			w.retired[w.owner] = true
		}
		w.owner = owner
	}
	w.active = time.Now()
	w.stopping = closing
	return true
}

// Check ownership and reserve a stop under the same lock as a handoff.
func (w *Worker) status(cmd command, info Info) (Info, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	stop := cmd.Stop && (cmd.Owner == "" || cmd.Owner == w.owner)
	if stop {
		w.stopping = true
	}
	info.LastActive, info.Owner = w.active, w.owner
	info.ChildPID, info.ChildExit = w.pid, w.childExit
	if w.stopping || w.ctx.Err() != nil {
		info.State = "stopping"
	}
	return info, stop
}

func (w *Worker) lastActive() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.active }

func (w *Worker) expire() {
	timer := time.NewTimer(w.lease.Idle)
	defer timer.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-timer.C:
			last := w.lastActive()
			delay := w.lease.next(time.Since(last))
			if delay == 0 && last == w.lastActive() {
				w.stop()
				return
			}
			timer.Reset(delay)
		}
	}
}

// Run holds the installed version for the full lifetime of the plugin and its
// children, including cleanup after a stop, terminal signal or startup error.
func Run(plugin, kind string, lease Lease, serve func(*Worker) error) (err error) {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	hold, err := workerlock.HoldWorker(dir, plugin)
	if err != nil {
		return err
	}
	defer hold.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	now := time.Now()
	w := &Worker{ctx: ctx, stop: stop, lease: lease, active: now, owner: os.Getenv("APLA_OWNER"), retired: make(map[string]bool)}
	id := os.Getenv("APLA_WORKER_ID")
	if id == "" {
		id = rand.Text()
	}
	r := record{
		Info: Info{
			ID: id, Plugin: plugin, Kind: kind, Owner: w.owner,
			Workspace: os.Getenv("APLA_WORKSPACE"), PID: os.Getpid(),
			StartedAt: now, LastActive: now, State: "running",
		},
		Port: listener.Addr().(*net.TCPAddr).Port, Secret: rand.Text(),
	}
	if err = r.write(dir); err != nil {
		return err
	}
	defer func() {
		stop()
		r.Info, _ = w.status(command{}, r.Info)
		failure := recover()
		if failure != nil {
			err = errors.New("插件会话异常退出")
		}
		err = errors.Join(err, r.finish(dir, err))
		if failure != nil {
			panic(failure)
		}
	}()
	go w.control(listener, r)
	if lease.Idle > 0 {
		go w.expire()
	}
	return serve(w)
}

// Exchange owns a private plugin connection for one request. A lost reply
// must never cause an input, prompt or approval to be sent a second time.
func Exchange(conn net.Conn, req, reply any, limit int64) error {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(conn, limit)).Decode(reply)
}

// The control channel is separate from plugin traffic. A long poll or blocked
// PTY must never prevent a stop. Probes do not renew the session lease.
func (w *Worker) control(listener net.Listener, r record) {
	slots := make(chan struct{}, 8)
	for {
		c, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer c.Close()
			c.SetDeadline(time.Now().Add(time.Second))
			var cmd command
			if json.NewDecoder(io.LimitReader(c, 512)).Decode(&cmd) != nil || cmd.Secret != r.Secret || cmd.ID != r.ID {
				return
			}
			info, shouldStop := w.status(cmd, r.Info)
			if shouldStop {
				// Send the acknowledgement before a fast shutdown can exit main.
				defer w.stop()
			}
			if info.State != "stopping" && w.lease.Busy != nil && w.lease.Busy() {
				info.State = "busy"
			}
			json.NewEncoder(c).Encode(info)
		}()
	}
}

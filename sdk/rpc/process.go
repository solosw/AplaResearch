package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

// Process serializes calls to an initialized plugin in a single workspace.
// A broken exchange is never retried: the plugin may already have acted.
type Process struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stdout       *os.File
	in           *bufio.Scanner
	gate         chan struct{}
	id           int
	registration json.RawMessage
	methods      []string

	life      context.Context
	stop      context.CancelFunc
	done      chan struct{}
	waitErr   error
	closeOnce sync.Once
}

// Start initializes the plugin once. ctx governs startup only; the owner must
// Close the process when its workspace or installed version is retired.
func Start(ctx context.Context, executable, dataPath, logPath, workspace, owner string) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	cmd := exec.Command(executable)
	configure(cmd, dataPath, workspace, log)
	if owner != "" {
		cmd.Env = append(cmd.Env, "APLA_OWNER="+owner)
	}
	// Wait runs even while idle. Own the read end so a quick process exit
	// cannot make Cmd.Wait close StdoutPipe before we read the final reply.
	stdout, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = writer
	stdin, err := cmd.StdinPipe()
	if err != nil {
		writer.Close()
		stdout.Close()
		return nil, err
	}
	err = cmd.Start()
	writer.Close()
	if err != nil {
		stdout.Close()
		stdin.Close()
		return nil, err
	}
	p := &Process{
		cmd: cmd, stdin: stdin, stdout: stdout, in: bufio.NewScanner(stdout),
		gate: make(chan struct{}, 1), done: make(chan struct{}),
	}
	p.in.Buffer(nil, maxMessageSize)
	p.life, p.stop = context.WithCancel(context.Background())
	p.gate <- struct{}{}
	defer func() { <-p.gate }()
	go func() {
		p.waitErr = cmd.Wait()
		p.stop()
		close(p.done)
		p.gate <- struct{}{}
		stdout.Close()
		<-p.gate
	}()
	p.registration, err = p.request(ctx, "plugin.initialize", nil, nil)
	if err == nil {
		p.methods, err = registeredMethods(p.registration)
	}
	if err != nil {
		p.abort()
		return nil, err
	}
	return p, nil
}

func (p *Process) PID() int              { return p.cmd.Process.Pid }
func (p *Process) Done() <-chan struct{} { return p.done }

// Wait reports the actual exit status, including an unexpected idle exit.
func (p *Process) Wait() error {
	<-p.done
	return p.waitErr
}

func (p *Process) abort() {
	p.stop()
	_ = p.cmd.Process.Kill()
	// A descendant may have inherited the pipe even after the plugin exits.
	p.stdout.Close()
	p.stdin.Close()
	p.Wait()
}

// Close sends EOF when idle. Interrupt an active exchange or a plugin that
// ignores EOF so teardown does not depend on a cooperative plugin.
func (p *Process) Close() error {
	p.closeOnce.Do(func() {
		p.stop()
		select {
		case p.gate <- struct{}{}:
			p.stdin.Close()
			<-p.gate
			select {
			case <-p.done:
				return
			case <-time.After(2 * time.Second):
			}
		default:
		}
		p.abort()
	})
	return p.Wait()
}

// Call invokes one advertised method or returns the cached registration for
// an empty method. Only the active request can cancel the process. As with
// CallWithHost, a host callback must respect its context.
func (p *Process) Call(ctx context.Context, method string, params, result any, host hostFunc) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.life.Done():
		return os.ErrClosed
	case p.gate <- struct{}{}:
	}
	defer func() { <-p.gate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.life.Err() != nil {
		return os.ErrClosed
	}
	raw := p.registration
	if method != "" {
		if !slices.Contains(p.methods, method) || method == "plugin.initialize" {
			return fmt.Errorf("unregistered plugin method %q", method)
		}
		var err error
		raw, err = p.request(ctx, method, params, host)
		if err != nil {
			return err
		}
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(raw, result)
}

func (p *Process) request(ctx context.Context, method string, params any, host hostFunc) (json.RawMessage, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	if host != nil {
		callback := host
		host = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(p.life, cancel)
			defer stop()
			return callback(ctx, name, args)
		}
	}
	stop := context.AfterFunc(ctx, p.abort)
	p.id++
	raw, err := exchange(ctx, p.stdin, p.in, p.id, method, params, host)
	if !stop() {
		p.Wait()
		return nil, ctx.Err()
	}
	var remote *RemoteError
	if err != nil && !errors.As(err, &remote) {
		p.abort()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return raw, err
}

//go:build darwin || linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	clientTerminalSupported = true
	terminalLimit           = 4
	terminalOutputLimit     = 64 << 10
)

type clientTerminals struct {
	mu        sync.Mutex
	closed    bool
	terminals map[string]*clientTerminal
}

type clientTerminal struct {
	session   string
	cancel    context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	limit     int
	output    []byte
	truncated bool
	status    map[string]any
}

type terminalRequest struct {
	SessionID, TerminalID, Command, Cwd string
	Args                                []string
	Env                                 []json.RawMessage
	OutputByteLimit                     *int
}

func (h *clientTerminals) prepare(ctx context.Context, workspace, method string, raw json.RawMessage) (title, detail string, run func() (any, error), err error) {
	var p terminalRequest
	if len(raw) > 32<<10 || !utf8.Valid(raw) || json.Unmarshal(raw, &p) != nil || p.SessionID == "" || len(p.SessionID) > 4096 || len(p.Env) > 0 {
		return "", "", nil, errors.New("终端请求无效，不允许自定义环境变量")
	}
	switch method {
	case "terminal/create":
		spec, err := validateTerminal(workspace, p)
		if err != nil {
			return "", "", nil, err
		}
		var used atomic.Bool
		return "运行本机命令 · " + filepath.Base(spec.command), spec.detail, func() (any, error) {
			if !used.CompareAndSwap(false, true) {
				return nil, errors.New("终端授权已使用")
			}
			return h.start(ctx, p, spec)
		}, nil
	case "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
		if p.TerminalID == "" {
			return "", "", nil, errors.New("缺少 terminalId")
		}
		return "", "", func() (any, error) { return h.action(ctx, method, p) }, nil
	default:
		return "", "", nil, errors.New("未知的终端操作")
	}
}

func (h *clientTerminals) start(ctx context.Context, p terminalRequest, spec terminalSpec) (any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || ctx.Err() != nil {
		return nil, errors.New("本轮终端已关闭")
	}
	if len(h.terminals) >= terminalLimit {
		return nil, errors.New("本轮最多可同时保留 4 个终端，请先释放")
	}
	input, err := spec.input()
	if err != nil {
		return nil, err
	}
	limit := terminalOutputLimit
	if p.OutputByteLimit != nil {
		limit = min(limit, *p.OutputByteLimit)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	t := &clientTerminal{session: p.SessionID, cancel: cancel, done: make(chan struct{}), limit: limit}
	cmd := exec.CommandContext(ctx, spec.command, spec.args...)
	cmd.Dir = spec.dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.Stdin = input
	cmd.Stdout, cmd.Stderr = t, t
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		if errors.Is(err, unix.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
		cancel()
		state := cmd.ProcessState.Sys().(syscall.WaitStatus)
		status := map[string]any{"exitCode": state.ExitStatus(), "signal": nil}
		if state.Signaled() {
			status["exitCode"], status["signal"] = nil, unix.SignalName(state.Signal())
		}
		t.mu.Lock()
		t.status = status
		t.mu.Unlock()
		close(t.done)
	}()
	if h.terminals == nil {
		h.terminals = make(map[string]*clientTerminal)
	}
	id := rand.Text()
	h.terminals[id] = t
	return map[string]string{"terminalId": id}, nil
}

func (h *clientTerminals) action(ctx context.Context, method string, p terminalRequest) (any, error) {
	h.mu.Lock()
	t := h.terminals[p.TerminalID]
	closed := h.closed
	h.mu.Unlock()
	if closed || t == nil || t.session != p.SessionID {
		return nil, errors.New("当前会话找不到该终端")
	}
	switch method {
	case "terminal/output":
		t.mu.Lock()
		defer t.mu.Unlock()
		data := t.output
		for len(data) > 0 && !utf8.RuneStart(data[0]) {
			data = data[1:]
		}
		text := strings.Map(func(r rune) rune {
			if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == utf8.RuneError) {
				return -1
			}
			return r
		}, string(data))
		text = archiveText(text)
		truncated := t.truncated || len(text) > t.limit
		if len(text) > t.limit {
			text = ""
		}
		result := map[string]any{"output": text, "truncated": truncated}
		if t.status != nil {
			result["exitStatus"] = t.status
		}
		return result, nil
	case "terminal/wait_for_exit":
		select {
		case <-t.done:
			return t.status, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	default:
		t.cancel()
		<-t.done
		if method == "terminal/release" {
			h.mu.Lock()
			delete(h.terminals, p.TerminalID)
			h.mu.Unlock()
		}
		return struct{}{}, nil
	}
}

func (t *clientTerminal) Write(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(data)
	if extra := len(t.output) + n - t.limit; extra > 0 {
		t.truncated = true
		if n >= t.limit {
			t.output = t.output[:0]
			data = data[n-t.limit:]
		} else {
			t.output = t.output[:copy(t.output, t.output[extra:])]
		}
	}
	t.output = append(t.output, data...)
	return n, nil
}

func (h *clientTerminals) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, t := range h.terminals {
		t.cancel()
	}
	for _, t := range h.terminals {
		<-t.done
	}
	h.terminals = nil
}

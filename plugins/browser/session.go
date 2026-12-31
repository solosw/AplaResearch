package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

type startup struct {
	Session string `json:"session"`
	Command string `json:"command"`
	Binding string `json:"binding"`
}
type action struct {
	Session, Folder, Action, URL, Key, Text, Mode string
	Width, Height, X, Y, DX, DY                   int
}
type request struct {
	Token, Owner, Workspace, Method string
	Params                          action
}
type result struct {
	OK     bool   `json:"ok"`
	Status string `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
	Frame  string `json:"frame,omitempty"`
	URL    string `json:"url,omitempty"`
	Title  string `json:"title,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Text   string `json:"text,omitempty"`
}

func exchange(endpoint string, q request) (result, error) {
	port, token, ok := strings.Cut(endpoint, ".")
	n, err := strconv.Atoi(port)
	if !ok || err != nil || n < 1 || n > 65535 || len(token) < 24 {
		return result{}, errors.New("浏览器会话标识无效")
	}
	conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", n), time.Second)
	if err != nil {
		return result{}, errors.New("浏览器标签已关闭，请重新连接")
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(12 * time.Second))
	q.Token = token
	var r result
	if err = json.NewEncoder(conn).Encode(q); err == nil {
		err = json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&r)
	}
	if err != nil {
		return result{}, errors.New("浏览器会话连接中断")
	}
	if !r.OK {
		return result{}, errors.New(r.Error)
	}
	return r, nil
}

// The page and MCP have separate capabilities. Only the page can renew the
// worker lease or change access. No session credential is put on the CLI.
type tab struct {
	worker                  *pluginworker.Worker
	ui, ai, workspace       string
	cancel                  context.CancelFunc
	mu                      sync.Mutex
	progress, failure, mode string
	page                    *browserPage
}

func serveTab(w *pluginworker.Worker) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(w.Context())
	defer cancel()
	t := &tab{worker: w, workspace: os.Getenv("APLA_WORKSPACE"), cancel: cancel, ui: rand.Text(), ai: rand.Text(), mode: "off", progress: "正在检查浏览器内核…"}
	command, err := os.Executable()
	if err != nil {
		return err
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) + "."
	dir, err := os.MkdirTemp(".", "tab-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	binding, err := filepath.Abs(filepath.Join(dir, "mcp.json"))
	if err != nil {
		return err
	}
	data, err := json.Marshal(connection{Endpoint: port + t.ai, Workspace: t.workspace})
	if err != nil {
		return err
	}
	if err = os.WriteFile(binding, data, 0600); err != nil {
		return err
	}
	if err = pluginworker.Ready(startup{port + t.ui, command, binding}); err != nil {
		return err
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		report := func(s string) { t.mu.Lock(); t.progress = s; t.mu.Unlock() }
		exe, err := ensureRuntime(ctx, report)
		if err == nil {
			report("正在启动浏览器…")
			err = t.runBrowser(ctx, exe)
		}
		if err != nil {
			t.mu.Lock()
			t.failure = err.Error()
			t.mode = "off"
			t.page = nil
			t.mu.Unlock()
		}
	})
	context.AfterFunc(ctx, func() { listener.Close() })
	slots := make(chan struct{}, 16)
	for {
		conn, err := listener.Accept()
		if err != nil {
			break
		}
		select {
		case slots <- struct{}{}:
			wg.Go(func() { defer func() { <-slots }(); defer conn.Close(); t.handle(conn) })
		default:
			conn.Close()
		}
	}
	cancel()
	wg.Wait()
	return nil
}

func (t *tab) handle(conn net.Conn) {
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var q request
	if json.NewDecoder(io.LimitReader(conn, 128<<10)).Decode(&q) != nil || q.Workspace != t.workspace {
		return
	}
	ai := q.Token == t.ai
	if !ai && (q.Token != t.ui || !t.worker.Accept(q.Owner, q.Method == "browser.close")) {
		return
	}
	r, err := t.dispatch(q, ai)
	if err != nil {
		r = result{Error: err.Error()}
	} else {
		r.OK = true
	}
	conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	json.NewEncoder(conn).Encode(r)
}

func (t *tab) dispatch(q request, ai bool) (result, error) {
	p := q.Params
	if !ai {
		switch q.Method {
		case "browser.ping":
			return result{}, nil
		case "browser.close":
			t.cancel()
			return result{}, nil
		case "browser.action":
		case "browser.poll":
			p.Action = "poll"
		default:
			return result{}, errors.New("无效的浏览器请求")
		}
	}
	if !ai && p.Action == "poll" {
		// Don't queue screen captures behind a navigation or a slow command.
		if !t.mu.TryLock() {
			return result{Status: "正在等待页面响应…"}, nil
		}
	} else {
		t.mu.Lock()
	}
	defer t.mu.Unlock()
	if ai && (q.Method != "mcp" || !allowed(t.mode, p.Action)) {
		return result{}, errors.New("该标签未授予此 MCP 操作权限")
	}
	if !ai && p.Action == "access" {
		if p.Mode != "read" && p.Mode != "control" && p.Mode != "off" {
			return result{}, errors.New("无效的访问权限")
		}
		t.mode = p.Mode
		return result{}, nil
	}
	if t.page == nil {
		if p.Action == "poll" {
			return result{Status: t.progress, Error: t.failure, Mode: t.mode}, nil
		}
		return result{}, errors.New("浏览器尚未就绪")
	}
	if t.page.conn == nil {
		if ai || p.Action != "poll" {
			return result{}, errors.New("浏览器连接中断，请等待画面恢复")
		}
		if err := t.page.connect(t.page.ctx); err != nil {
			return result{}, err
		}
	}
	r, err := t.page.do(p)
	r.Mode = t.mode
	return r, err
}

func allowed(mode, op string) bool {
	switch op {
	case "snapshot", "screenshot":
		return mode == "read" || mode == "control"
	case "navigate", "back", "forward", "reload", "click", "scroll", "key", "insert":
		return mode == "control"
	}
	return false
}

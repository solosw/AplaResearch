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
	Args                                          fields
	TabID                                         int
	Session, Folder, Action, URL, Key, Text, Mode string
	Width, Height, X, Y, DX, DY                   int
	FrameID                                       string
}
type request struct {
	Token, Owner, Workspace, Method string
	Params                          action
}
type result struct {
	Tabs        []pageInfo `json:"tabs,omitempty"`
	ViewWidth   int        `json:"viewWidth,omitempty"`
	ViewHeight  int        `json:"viewHeight,omitempty"`
	OK          bool       `json:"ok"`
	Status      string     `json:"status,omitempty"`
	Error       string     `json:"error,omitempty"`
	Frame       string     `json:"frame,omitempty"`
	FrameID     string     `json:"frameID,omitempty"`
	ProfileSlot int        `json:"profileSlot,omitempty"`
	Ready       bool       `json:"ready,omitempty"`
	URL         string     `json:"url,omitempty"`
	Title       string     `json:"title,omitempty"`
	Mode        string     `json:"mode,omitempty"`
	Text        string     `json:"text,omitempty"`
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
	timeout := 12 * time.Second
	if q.Method == "mcp" {
		timeout = 32 * time.Second
	}
	conn.SetDeadline(time.Now().Add(timeout))
	q.Token = token
	var r result
	if err = json.NewEncoder(conn).Encode(q); err == nil {
		err = json.NewDecoder(io.LimitReader(conn, 4<<20)).Decode(&r)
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
	pages                   []*browserPage
	next                    int
	discovered              time.Time
	worker                  *pluginworker.Worker
	ui, ai, workspace       string
	cancel                  context.CancelFunc
	mu                      sync.Mutex
	progress, failure, mode string
	page                    *browserPage
	profile                 *browserProfile
	closed                  chan struct{}
}

func serveTab(w *pluginworker.Worker) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(w.Context())
	defer cancel()
	t := &tab{worker: w, workspace: os.Getenv("APLA_WORKSPACE"), cancel: cancel, ui: rand.Text(), ai: rand.Text(), mode: "control", closed: make(chan struct{}), progress: "正在检查浏览器内核…"}
	command, err := os.Executable()
	if err != nil {
		return err
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) + "."
	t.profile, err = acquireProfile(ctx, t.workspace)
	if err != nil {
		return err
	}
	binding, cleanup, err := registerMCP(t.workspace, port+t.ai, t.profile.slot)
	if err != nil {
		t.profile.lock.Close()
		return err
	}
	if err = pluginworker.Ready(startup{port + t.ui, command, binding}); err != nil {
		cleanup()
		t.profile.lock.Close()
		return err
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(t.closed)
		defer t.profile.lock.Close()
		defer cleanup()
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
			<-t.closed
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
	if ai && (q.Method != "mcp" || t.mode != "control") {
		return result{}, errors.New("该标签未授予此 MCP 操作权限")
	}
	if !ai && p.Action == "access" {
		if p.Mode != "control" && p.Mode != "off" {
			return result{}, errors.New("无效的访问权限")
		}
		if p.Mode == "off" && t.mode != "off" {
			// Detaching the CDP client stops debugger, interception and recording
			// sessions as well. The panel reconnects on its next poll.
			for _, page := range t.pages {
				page.disconnect()
			}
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
	if !ai && (p.Action == "switch_tab" || p.Action == "close_tab") {
		p.Action = strings.TrimSuffix(p.Action, "_tab")
		return t.manage(p)
	}
	if ai {
		return t.dispatchTool(p)
	}
	if p.Action == "poll" && t.page.conn != nil && len(t.pages) > 0 && time.Since(t.discovered) > time.Second {
		if err := t.discover(); err != nil {
			return result{}, err
		}
	}
	if t.page.conn == nil {
		if p.Action != "poll" {
			return result{}, errors.New("浏览器连接中断，请等待画面恢复")
		}
		if err := t.page.connect(t.page.ctx); err != nil {
			return result{}, err
		}
	}
	if p.Action != "poll" && p.TabID != 0 && p.TabID != t.page.number {
		return result{}, errors.New("页面已切换，请重试")
	}
	r, err := t.page.do(p)
	if p.Action == "poll" {
		if r.URL != "" {
			t.page.title = r.Title
			t.page.address = r.URL
		}
		r.Tabs = t.listPages()
		r.ViewWidth, r.ViewHeight = t.page.width, t.page.height
	}
	r.Mode = t.mode
	r.Ready, r.ProfileSlot = true, t.page.profileSlot
	return r, err
}

func (t *tab) dispatchTool(a action) (result, error) {
	switch a.Action {
	case "tabs", "open", "close", "switch":
		return t.manage(a)
	}
	p := t.lookup(a.TabID)
	if p == nil {
		return result{}, errors.New("找不到该页面，请重新读取 browser_tabs")
	}
	if p.conn == nil {
		if p == t.page {
			return result{}, errors.New("浏览器连接中断，请等待画面恢复")
		}
		if err := p.connect(p.ctx); err != nil {
			return result{}, err
		}
	}
	if p.dev.paused != nil && a.Action != "debugger" && a.Action != "breakpoints" && a.Action != "sources" {
		return result{}, errors.New("页面已暂停，请用 browser_debugger 恢复")
	}
	p.until = time.Now().Add(25 * time.Second)
	defer func() { p.until = time.Time{} }()
	switch a.Action {
	case "screenshot", "back", "forward", "reload":
		return p.do(action{Action: a.Action})
	case "navigate":
		switch op := argString(a.Args, "action"); op {
		case "back", "forward", "reload":
			return p.do(action{Action: op})
		case "":
			return p.do(action{Action: "navigate", URL: argString(a.Args, "url")})
		}
	case "act", "click", "type", "press", "press_key", "scroll", "hover", "drag", "wait", "inspect", "upload", "snapshot":
		return p.interact(a.Action, a.Args, t.workspace)
	case "console", "network", "request", "history", "dialog", "intercept", "watch":
		return p.observe(a.Action, a.Args)
	case "sources", "breakpoints", "debugger", "coverage", "performance", "memory", "emulate":
		return p.devTool(a.Action, a.Args)
	case "storage", "evaluate":
		return p.script(a.Action, a.Args)
	}
	return result{}, errors.New("无效的浏览器 MCP 操作")
}

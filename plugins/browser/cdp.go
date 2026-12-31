package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type browserPage struct {
	number         int
	title, address string
	conn           *websocket.Conn
	endpoint       string
	ctx            context.Context
	id             int
	profileSlot    int
	refs           int
	obs            observation
	dev            devState
	until          time.Time
	lastResponse   time.Time
	width, height  int
}

type fields map[string]any

func (t *tab) runBrowser(ctx context.Context, exe string) error {
	profile := t.profile
	child, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(child, exe, "--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--remote-debugging-address=127.0.0.1", "--remote-debugging-port=0", "--user-data-dir="+profile.dir, "about:blank")
	// Use a separate CDP connection even if a page command holds tab.mu.
	// WaitDelay bounds shutdown when Chrome is unresponsive or still starting.
	cmd.Cancel = func() error { return closeChrome(profile.dir) }
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法启动专用浏览器：%w", err)
	}
	pid := cmd.Process.Pid
	t.worker.SetChild(pid)
	done := make(chan struct{})
	go func() {
		err := cmd.Wait()
		if cmd.ProcessState.Success() {
			// CommandContext reports cancellation even on a clean Browser.close.
			err = nil
		}
		t.worker.ChildDone(pid, err)
		stop()
		close(done)
	}()
	defer func() { stop(); <-done }()
	page, err := connectPage(child, profile.dir)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	page.profileSlot = profile.slot
	// Send after the download policy, before publishing the page. User input
	// always follows this write. Never wait for or retry the startup navigation.
	if child.Err() == nil {
		_ = page.send("Page.navigate", fields{"url": "https://www.baidu.com/"}, time.Now().Add(time.Second))
		t.mu.Lock()
		t.page = page
		t.addPage(page)
		t.progress = ""
		t.mu.Unlock()
		t.servicePages(child)
	}
	t.mu.Lock()
	for _, p := range t.pages {
		p.disconnect()
	}
	t.pages = nil
	t.page = nil
	t.mu.Unlock()
	if ctx.Err() == nil {
		return errors.New("浏览器已退出，请重试")
	}
	return nil
}

func devToolsAddress(profile string) (host, browserPath string) {
	b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return "", ""
	}
	line, path, _ := strings.Cut(string(b), "\n")
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || port <= 0 || port > 65535 {
		return "", ""
	}
	return "127.0.0.1:" + strconv.Itoa(port), strings.TrimSpace(path)
}

func closeChrome(profile string) error {
	// Cancellation may arrive before Chrome has published the port.
	host, path := devToolsAddress(profile)
	for until := time.Now().Add(400 * time.Millisecond); path == "" && time.Now().Before(until); {
		time.Sleep(25 * time.Millisecond)
		host, path = devToolsAddress(profile)
	}
	id, ok := strings.CutPrefix(path, "/devtools/browser/")
	if !ok || id == "" || strings.ContainsAny(id, "/?#") {
		return errors.New("浏览器调试地址无效")
	}
	dialer := websocket.Dialer{HandshakeTimeout: 500 * time.Millisecond}
	conn, _, err := dialer.Dial("ws://"+host+path, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
	return conn.WriteJSON(fields{"id": 1, "method": "Browser.close"})
}

func connectPage(parent context.Context, profile string) (*browserPage, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.Canceled {
				return nil, errors.New("专用浏览器启动后退出，请检查系统依赖和沙箱支持")
			}
			return nil, errors.New("等待专用浏览器调试端口或页面连接超时，请重试")
		case <-tick.C:
		}
		host, _ := devToolsAddress(profile)
		if host == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+host+"/json/list", nil)
		if err != nil {
			return nil, err
		}
		client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		var pages []struct{ Type, WebSocketDebuggerURL string }
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&pages)
		resp.Body.Close()
		if err != nil {
			continue
		}
		for _, p := range pages {
			u, e := url.Parse(p.WebSocketDebuggerURL)
			if e != nil || p.Type != "page" || u.Scheme != "ws" || u.Host != host || u.User != nil || !strings.HasPrefix(u.Path, "/devtools/page/") {
				continue
			}
			page := &browserPage{endpoint: u.String(), ctx: parent}
			if err := page.connect(ctx); err == nil {
				return page, nil
			}
		}
	}
}

// Reconnect to this exact target. Chrome resets emulation on disconnect.
func (p *browserPage) connect(ctx context.Context) error {
	dialer := websocket.Dialer{HandshakeTimeout: time.Second}
	conn, _, err := dialer.DialContext(ctx, p.endpoint, nil)
	if err != nil {
		return errors.New("无法重新连接原浏览器页面，请重试")
	}
	conn.SetReadLimit(8 << 20)
	p.conn = conn
	p.width, p.height = 0, 0
	if err := p.call("Browser.setDownloadBehavior", fields{"behavior": "deny"}, nil); err != nil {
		p.disconnect()
		return err
	}
	if err := p.startObserving(); err != nil {
		p.disconnect()
		return err
	}
	return nil
}

func (p *browserPage) disconnect() {
	p.dev = devState{}
	p.obs = observation{}
	if p.conn != nil {
		p.conn.Close()
		p.conn = nil
	}
}

func (p *browserPage) send(name string, args fields, deadline time.Time) error {
	if p.conn == nil {
		return errors.New("页面连接已断开")
	}
	p.id++
	p.conn.SetWriteDeadline(deadline)
	if err := p.conn.WriteJSON(fields{"id": p.id, "method": name, "params": args}); err != nil {
		p.disconnect()
		return errors.New("浏览器连接已断开，操作结果未知，请核对页面")
	}
	return nil
}

// tab.mu serializes commands. Event handlers may send asynchronous replies.
// Never replay an input whose reply was lost.
func (p *browserPage) call(name string, args fields, out any) error {
	timeout := 3 * time.Second
	switch name {
	case "Page.navigate", "Page.reload", "Page.navigateToHistoryEntry":
		// Wait for slow response headers within the desktop's 10 s RPC deadline.
		timeout = 7 * time.Second
	}
	deadline := time.Now().Add(timeout)
	if !p.until.IsZero() && p.until.Before(deadline) {
		deadline = p.until
	}
	if time.Now().After(deadline) {
		return errors.New("操作超时")
	}
	if err := p.send(name, args, deadline); err != nil {
		return err
	}
	expected := p.id
	p.conn.SetReadDeadline(deadline)
	for {
		var reply struct {
			ID     int
			Method string
			Params json.RawMessage
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err := p.conn.ReadJSON(&reply); err != nil {
			// Gorilla cannot resume reading after a timeout. The next poll
			// opens a new socket and never repeats the interrupted command.
			p.disconnect()
			return errors.New("浏览器未响应，操作结果未知，请核对页面")
		}
		if reply.Method != "" {
			p.observeEvent(reply.Method, reply.Params)
			p.devEvent(reply.Method, reply.Params)
			if p.conn == nil {
				return errors.New("处理浏览器事件时连接中断")
			}
			if reply.Method == "Debugger.paused" && (strings.HasPrefix(name, "Input.") || strings.HasPrefix(name, "Page.navigate") || name == "Page.reload" || name == "Runtime.evaluate" || name == "Runtime.callFunctionOn") {
				return errors.New("页面已暂停，请使用 browser_debugger 查看或继续")
			}
			continue
		}
		if reply.ID != expected {
			continue
		}
		p.lastResponse = time.Now()
		if reply.Error != nil {
			return errors.New(reply.Error.Message)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(reply.Result, out)
	}
}

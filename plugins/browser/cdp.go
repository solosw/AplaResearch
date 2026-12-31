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
	conn          *websocket.Conn
	endpoint      string
	ctx           context.Context
	id            int
	width, height int
}

type fields map[string]any

func (t *tab) runBrowser(ctx context.Context, exe string) error {
	dir, err := os.MkdirTemp(".", "profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	profile, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	child, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(child, exe, "--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--remote-debugging-address=127.0.0.1", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("无法启动专用浏览器：%w", err)
	}
	pid := cmd.Process.Pid
	t.worker.SetChild(pid)
	done := make(chan struct{})
	go func() { err := cmd.Wait(); t.worker.ChildDone(pid, err); stop(); close(done) }()
	defer func() { stop(); <-done }()
	page, err := connectPage(child, profile)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.page = page
	t.progress = ""
	t.mu.Unlock()
	<-child.Done()
	t.mu.Lock()
	page.disconnect()
	t.page = nil
	t.mu.Unlock()
	if ctx.Err() == nil {
		return errors.New("浏览器已退出，请重试")
	}
	return nil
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
		b, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
		if err != nil {
			continue
		}
		line, _, _ := strings.Cut(string(b), "\n")
		port, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		host := "127.0.0.1:" + strconv.Itoa(port)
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

// Reattach only to the original target. A popup must never inherit this tab's
// MCP permissions. Chrome discards emulation settings when CDP disconnects.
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
	return nil
}

func (p *browserPage) disconnect() {
	if p.conn != nil {
		p.conn.Close()
		p.conn = nil
	}
}

// tab.mu serializes commands. Each command consumes its own reply, ignoring
// asynchronous CDP events. Never replay an input whose reply was lost.
func (p *browserPage) call(name string, args fields, out any) error {
	p.id++
	timeout := 3 * time.Second
	switch name {
	case "Page.navigate", "Page.reload", "Page.navigateToHistoryEntry":
		// Wait for slow response headers within the desktop's 10 s RPC deadline.
		timeout = 7 * time.Second
	}
	deadline := time.Now().Add(timeout)
	p.conn.SetWriteDeadline(deadline)
	if err := p.conn.WriteJSON(fields{"id": p.id, "method": name, "params": args}); err != nil {
		p.disconnect()
		return errors.New("浏览器连接已断开，操作结果未知，请核对页面")
	}
	p.conn.SetReadDeadline(deadline)
	for {
		var reply struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if err := p.conn.ReadJSON(&reply); err != nil {
			// Gorilla cannot resume reading after a timeout. The next poll
			// opens a new socket and never repeats the interrupted command.
			p.disconnect()
			return errors.New("浏览器未响应，操作结果未知，请核对页面")
		}
		if reply.ID != p.id {
			continue
		}
		if reply.Error != nil {
			return errors.New(reply.Error.Message)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(reply.Result, out)
	}
}

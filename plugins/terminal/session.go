package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/solosw/AplaResearch/sdk/gopage"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

var errSessionGone = errors.New("终端已关闭")

var sessionID = regexp.MustCompile("^[A-Z2-7]{26}$")

func validParams(method string, p params) bool {
	if method != "terminal.start" && !sessionID.MatchString(p.Session) {
		return false
	}
	switch method {
	case "terminal.start", "terminal.resize":
		return p.Cols > 0 && p.Rows > 0 && p.Cols <= 1000 && p.Rows <= 500
	case "terminal.input":
		return len(p.Data) > 0 && len(p.Data) <= 32<<10
	case "terminal.poll":
		return p.After >= 0
	case "terminal.panel", "terminal.panel.poll":
		return p.Panel != nil && p.Panel.Session == p.Session && validPanelEvent(method, *p.Panel)
	case "terminal.ping", "terminal.close":
		return true
	}
	return false
}

type response struct {
	Panel   *gopage.Frame `json:"panel,omitempty"`
	Session string        `json:"session,omitempty"`
	Name    string        `json:"name,omitempty"`
	Host    string        `json:"host,omitempty"`
	Data    []byte        `json:"data,omitempty"`
	Done    bool          `json:"done,omitempty"`
	Status  string        `json:"status,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// Only the random session ID travels through the page. Resolve the private
// loopback endpoint in the plugin data directory, never from caller parameters.
type endpoint struct {
	Port      int
	Workspace string
	Secret    string
}

type request struct {
	Method, Secret, Owner string
	Params                params
}

func launch(p params) (response, error) {
	var reply response
	raw, _ := json.Marshal(params{Cols: p.Cols, Rows: p.Rows, Panel: p.Panel})
	if err := pluginworker.Start(nil, raw, &reply, "--shell"); err != nil {
		return reply, err
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

func forward(workspace, method string, p params) (response, error) {
	var reply response
	var addr endpoint
	raw, err := os.ReadFile(p.Session + ".json")
	if errors.Is(err, os.ErrNotExist) {
		return reply, errSessionGone
	}
	if err != nil || json.Unmarshal(raw, &addr) != nil || addr.Workspace != workspace || addr.Secret == "" {
		return reply, errors.New("终端已关闭或不属于当前工作区")
	}
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(addr.Port), time.Second)
	if err != nil {
		return reply, errors.New("终端进程已断开")
	}
	req := request{method, addr.Secret, os.Getenv("APLA_OWNER"), p}
	limit := int64(256 << 10)
	if p.Panel != nil {
		limit = 768 << 10
	}
	if err = pluginworker.Exchange(conn, req, &reply, limit); err != nil {
		return reply, err
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

// A bounded queue applies backpressure to fast producers. Retain one batch
// until the next poll acknowledges it, so interrupted responses can be retried.
type output struct {
	chunks chan []byte
	mu     sync.Mutex
	cursor int64
	last   []byte
	status string
}

func (o *output) poll(after int64) response {
	o.mu.Lock()
	defer o.mu.Unlock()
	if after == o.cursor+int64(len(o.last)) {
		o.cursor, o.last = after, nil
	}
	if after != o.cursor {
		return response{Error: "终端输出位置无效"}
	}
	if len(o.last) != 0 {
		return response{Data: o.last}
	}
	select {
	case data, ok := <-o.chunks:
		if !ok {
			return response{Done: true, Status: o.status}
		}
		o.last = data
	case <-time.After(2 * time.Second):
		return response{}
	}
	for len(o.last) < 96<<10 && len(o.chunks) > 0 {
		o.last = append(o.last, <-o.chunks...)
	}
	return response{Data: o.last}
}

func (o *output) pump(sh *shell, stop <-chan struct{}) {
	read := make(chan struct{})
	go func() {
		defer close(read)
		buf := make([]byte, 16<<10)
		for {
			n, err := sh.Read(buf)
			if n != 0 {
				select {
				case o.chunks <- append([]byte(nil), buf[:n]...):
				case <-stop:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	if err := sh.Wait(); err != nil {
		o.status = err.Error()
	}
	defer close(o.chunks)
	defer sh.Close()
	// A descendant may hold the slave open after shell exit. Allow pending
	// bytes to drain, including time spent waiting for the page to catch up.
	for {
		select {
		case <-read:
			return
		case <-time.After(300 * time.Millisecond):
			if len(o.chunks) == cap(o.chunks) {
				continue
			}
			sh.Close()
			<-read
			return
		}
	}
}

// Allow a full five-minute reconnect window plus one missed host heartbeat.
const terminalIdle = 6 * time.Minute

func runSession(workspace string) error {
	return pluginworker.Run("terminal", "terminal", pluginworker.Lease{Idle: terminalIdle}, func(w *pluginworker.Worker) error {
		return serveShell(w, workspace)
	})
}

func serveShell(w *pluginworker.Worker, workspace string) error {
	fail := func(err error) error { _ = pluginworker.Ready(response{Error: err.Error()}); return err }
	var p params
	if json.NewDecoder(os.Stdin).Decode(&p) != nil || !validParams("terminal.start", p) {
		return fail(errors.New("终端尺寸无效"))
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	defer listener.Close()
	sh, err := startShell(workspace, p.Cols, p.Rows)
	if err != nil {
		return fail(err)
	}
	w.SetChild(sh.process.Pid)
	stop := make(chan struct{})
	defer func() {
		close(stop)
		sh.Close()
		w.ChildDone(sh.process.Pid, sh.Wait())
	}()
	o := &output{chunks: make(chan []byte, 32)}
	go func() { o.pump(sh, stop); w.ChildDone(sh.process.Pid, sh.Wait()) }()
	id, secret := rand.Text(), rand.Text()
	addr := endpoint{listener.Addr().(*net.TCPAddr).Port, workspace, secret}
	file, err := os.OpenFile(id+".json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fail(err)
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(addr)
	file.Close()
	if err != nil {
		return fail(err)
	}
	host, _ := os.Hostname()
	ready := response{Session: id, Name: sh.Name(), Host: host}
	var native *panel
	if p.Panel != nil {
		native = newPanel(ready, sh)
		defer native.v.Close()
		ready.Panel = native.frame()
		ready.Panel.Badge = &gopage.Badge{State: "running", Reset: true}
	}
	if err = pluginworker.Ready(ready); err != nil {
		return err
	}
	defer context.AfterFunc(w.Context(), func() { listener.Close() })()
	var retire sync.Once
	slots := make(chan struct{}, 8)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(4 * time.Second))
			var req request
			if json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&req) != nil || req.Secret != secret ||
				req.Params.Session != id || !validParams(req.Method, req.Params) {
				return
			}
			isPanel := req.Method == panelConfig.Method || req.Method == panelConfig.Poll
			if req.Method != "terminal.close" && req.Method != "terminal.ping" && (native != nil) != isPanel {
				json.NewEncoder(conn).Encode(response{Error: "终端会话类型不匹配"})
				return
			}
			if !w.Accept(req.Owner, req.Method == "terminal.close") {
				json.NewEncoder(conn).Encode(response{Error: "终端已由其他连接接管或正在关闭"})
				return
			}
			var reply response
			p := req.Params
			switch req.Method {
			case "terminal.panel.poll":
				reply = native.poll(o, p.Panel.After)
			case "terminal.panel":
				reply = native.action(*p.Panel)
			case "terminal.poll":
				reply = o.poll(p.After)
			case "terminal.input":
				if _, err := sh.Write(p.Data); err != nil {
					reply.Error = err.Error()
				}
			case "terminal.resize":
				if err := sh.Resize(p.Cols, p.Rows); err != nil {
					reply.Error = err.Error()
				}
			case "terminal.ping":
				// The desktop renews the lease even when the page is hidden.
			case "terminal.close":
				reply.Done = true
			default:
				return
			}
			err := json.NewEncoder(conn).Encode(reply)
			if req.Method == "terminal.close" || err == nil && reply.Done || req.Method == panelConfig.Method && p.Panel.ID == stopID {
				listener.Close()
			} else if reply.Panel != nil && reply.Panel.Done {
				// Allow a dropped final poll to be repeated after the PTY exits.
				retire.Do(func() { time.AfterFunc(10*time.Second, func() { listener.Close() }) })
			}
		}()
	}
}

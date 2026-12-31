package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
	"github.com/solosw/AplaResearch/sdk/rpc"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// Use both legacy RPC and a resident process. The shell must survive the
// replacement of its launcher without replaying input or losing output.
func TestIndependentShells(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a local PTY and the Go toolchain")
	}
	bin := filepath.Join(t.TempDir(), "terminal.exe")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if raw, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	data, log, workspace := t.TempDir(), filepath.Join(t.TempDir(), "log"), t.TempDir()
	call := func(action string, p params) response {
		t.Helper()
		var r response
		if err := rpc.Call(t.Context(), bin, data, log, workspace, "terminal."+action, p, &r); err != nil {
			t.Fatal(action, err)
		}
		return r
	}
	start := func() string {
		s := call("start", params{Cols: 80, Rows: 24})
		if !sessionID.MatchString(s.Session) || s.Name != filepath.Base(shellExecutable()) {
			t.Fatal("missing shell identity")
		}
		t.Cleanup(func() {
			_ = rpc.Call(context.Background(), bin, data, log, workspace, "terminal.close", params{Session: s.Session}, nil)
		})
		return s.Session
	}
	one, two := start(), start()
	probe := func(owner string) {
		t.Helper()
		process, err := rpc.Start(t.Context(), bin, data, log, workspace, owner)
		if err != nil {
			t.Fatal(err)
		}
		defer process.Close()
		var alive bool
		if err = process.Call(t.Context(), "terminal.ping", params{Session: two}, &alive, nil); err != nil || !alive {
			t.Fatal("worker did not survive reconnection", err)
		}
		if err = process.Call(t.Context(), "terminal.ping", params{}, &alive, nil); err == nil {
			t.Fatal("session ID leaked into another request")
		}
		if err = process.Call(t.Context(), "terminal.ping", params{Session: one}, &alive, nil); err != nil || !alive {
			t.Fatal("first shell not available", err)
		}
	}
	probe("first")
	probe("next")
	stale, err := rpc.Start(t.Context(), bin, data, log, workspace, "first")
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Close()
	for _, action := range []string{"terminal.ping", "terminal.input", "terminal.close"} {
		if err := stale.Call(t.Context(), action, params{Session: two, Data: []byte("x")}, nil, nil); err == nil {
			t.Fatal("retired owner accepted", action)
		}
	}
	live, err := pluginworker.List(data)
	if err != nil || len(live) != 2 {
		t.Fatal(live, err)
	}
	for _, worker := range live {
		if worker.Owner != "next" || worker.Plugin != "terminal" || worker.Kind != "terminal" || worker.Workspace != workspace || worker.PID <= 0 || worker.ChildPID <= 0 || worker.State != "running" {
			t.Fatal(worker)
		}
		if err := pluginworker.StopOwned(t.Context(), data, worker.ID, "first"); err == nil {
			t.Fatal("former owner retained stop access")
		}
	}
	if one == two {
		t.Fatal("shared terminal")
	}
	if err := rpc.Call(t.Context(), bin, data, log, t.TempDir(), "terminal.input", params{Session: one, Data: []byte("x")}, nil); err == nil {
		t.Fatal("forwarded input across workspaces")
	}
	if runtime.GOOS != "windows" {
		// Exercise the foreground job and controlling TTY. The split literals
		// ensure that terminal echo cannot satisfy the output assertions.
		var stream bytes.Buffer
		until := func(marker string) {
			t.Helper()
			deadline := time.Now().Add(6 * time.Second)
			for !strings.Contains(stream.String(), marker) {
				r := call("poll", params{Session: one, After: int64(stream.Len())})
				if r.Done || time.Now().After(deadline) {
					t.Fatalf("missing interactive output %q", marker)
				}
				stream.Write(r.Data)
			}
		}
		job := `/bin/sh -c 'trap "echo did-\"interrupt\"; exit 0" INT; echo ready-"now"; read answer'` + "\r"
		call("input", params{Session: one, Data: []byte(job)})
		until("ready-now")
		call("input", params{Session: one, Data: []byte{3}})
		until("did-interrupt")
	}
	var background *vuepage.Page
	if os.Getenv("APLA_TERMINAL_BACKGROUND") == "1" {
		page, err := vuepage.Open("export default {}", []string{"terminal.ping", "terminal.close"}, func(ctx context.Context, method string, args json.RawMessage) (json.RawMessage, error) {
			var result json.RawMessage
			err := rpc.Call(ctx, bin, data, log, workspace, method, args, &result)
			return result, err
		})
		if err != nil {
			t.Fatal(err)
		}
		background = page
		defer page.Close()
		for _, id := range []string{one, two} {
			body, _ := json.Marshal(map[string]any{"method": "terminal.ping", "close": "terminal.close", "params": params{Session: id}})
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, page.URL()+"lease", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", "http://"+req.Host)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatal(resp.Status)
			}
		}
		// Leave both sessions entirely to the host past the worker idle timeout.
		time.Sleep(terminalIdle + 10*time.Second)
		call("resize", params{Session: one, Cols: 90, Rows: 25})
	} else if !call("close", params{Session: one}).Done {
		t.Fatal("close not acknowledged")
	}
	call("resize", params{Session: two, Cols: 93, Rows: 29})
	var alive bool
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "terminal.ping", params{Session: two}, &alive); err != nil || !alive {
		t.Fatal("live terminal lost its lease", err)
	}
	command := "stty size; printf '\\033[31m%s\\033[0m\\n' 中文; exit 0\r"
	want := "\x1b[31m中文\x1b[0m"
	if runtime.GOOS == "windows" {
		command, want = "echo apla-^ok & exit 0\r", "apla-ok"
	}
	call("input", params{Session: two, Data: []byte(command)})
	var output bytes.Buffer
	deadline := time.Now().Add(10 * time.Second)
	for {
		r := call("poll", params{Session: two, After: int64(output.Len())})
		output.Write(r.Data)
		if r.Done {
			if r.Status != "" || !strings.Contains(output.String(), want) || runtime.GOOS != "windows" && !strings.Contains(output.String(), "29 93") {
				t.Fatalf("unexpected PTY exit %q or missing output, received %d bytes", r.Status, output.Len())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("shell did not exit")
		}
	}
	if background != nil {
		background.Close()
	}
	for {
		if files, err := os.ReadDir(data); err == nil && len(files) == 1 && files[0].Name() == ".workers" {
			workers, err := pluginworker.List(data)
			if err != nil {
				t.Fatal(err)
			}
			if len(workers) != 2 || workers[0].State != "exited" || workers[1].State != "exited" {
				if time.Now().After(deadline) {
					t.Fatal(workers)
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stale session metadata")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "terminal.ping", params{Session: two}, &alive); err != nil || alive {
		t.Fatal("closed terminal retained a lease", err)
	}
	// A host stop must also reap a shell that has no current page or RPC process.
	orphan := start()
	if err := stale.Call(t.Context(), "terminal.ping", params{Session: orphan}, &alive, nil); err != nil || !alive {
		t.Fatal(err)
	}
	workers, err := pluginworker.List(data)
	if err != nil || len(workers) != 3 || workers[0].Owner != "first" {
		t.Fatal(workers, err)
	}
	if err := pluginworker.StopOwned(t.Context(), data, workers[0].ID, "first"); err != nil {
		t.Fatal(err)
	}
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "terminal.ping", params{Session: orphan}, &alive); err != nil || alive {
		t.Fatal("host stop left a detached shell", err)
	}
}

func TestPackagedTerminalBrowser(t *testing.T) {
	browser, dir := os.Getenv("APLA_VUE_BROWSER"), os.Getenv("APLA_TERMINAL_DIR")
	if browser == "" || dir == "" {
		t.Skip("set APLA_VUE_BROWSER and APLA_TERMINAL_DIR to exercise the packaged terminal")
	}
	bin := filepath.Join(dir, "bin", runtime.GOOS+"-"+runtime.GOARCH, "terminal")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	data, log, workspace := t.TempDir(), filepath.Join(t.TempDir(), "log"), t.TempDir()
	var page struct {
		ID, Title, Source, Region string
		Open                      bool
		Methods                   []string
	}
	host := func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == "apla.layout.get" {
			return json.RawMessage(`{"goPage":false}`), nil
		}
		if method != "apla.layout.registerPage" {
			t.Errorf("unexpected callback %q", method)
		}
		return json.RawMessage(`{"ok":true}`), json.Unmarshal(raw, &page)
	}
	var previous string
	for range 2 {
		if err := rpc.CallWithHost(t.Context(), bin, data, log, workspace, "terminal.open", nil, nil, host); err != nil {
			t.Fatal(err)
		}
		if previous == page.ID || page.Region != "tab" || !page.Open || page.Title != filepath.Base(shellExecutable()) {
			t.Fatal("expected a new center tab on each click")
		}
		previous = page.ID
	}
	// Split a UTF-8 character and an escape sequence across RPC boundaries.
	chunks := [][]byte{[]byte("\x1b[3"), []byte("1m\xe4"), []byte("\xb8\xad文\x1b[0m\r\n")}
	const exercise = `
const bridge = globalThis.apla
let released = false, cols, disconnected = false, exiting = false, lines = 0, resets = 0, finished = 0
// Check lease parameters and pass through to the host when supported.
globalThis.apla = {...bridge, call(method, params) {
  if (method === 'terminal.badge') {
    if (params.reset && params.state === 'running') resets++
    if (params.state === 'done') finished++
    lines += params.increment || 0
    return Promise.resolve(true)
  }
  if (method === 'terminal.start' || method === 'terminal.resize') cols = params.cols
  if (method === 'terminal.poll') {
    if (exiting) return Promise.resolve({done:true})
    if (!disconnected && params.after > 0) {
      disconnected = true
      return Promise.reject(Error('connection interrupted'))
    }
  }
  return bridge.call(method, params)
}, async keepAlive(method, params, close) {
  if (method !== 'terminal.ping' || params.session !== 'browser' || close !== 'terminal.close') throw Error('invalid terminal lease')
  const release = await bridge.keepAlive?.(method, params, close)
  return async () => { await release?.(); released = true }
}}
;(async () => {
  const el = selector => document.querySelector(selector)
  const until = async check => {
    for(let i=0;i<200;i++){if(check())return;await new Promise(r=>setTimeout(r,20))}
    throw Error(String(check)+' '+document.body.innerText)
  }
  await until(() => el('[role="status"]')?.textContent.includes('等待工作区连接'))
  await until(() => el('.xterm-rows')?.textContent.includes('中文'))
  if(!el('.xterm-fg-1')) throw Error('missing ANSI red')
  await until(() => lines === 1 && resets === 1)
  const box = el('.xterm-helper-textarea')
  if (el('.toolbar, .actions, .panel button') || el('.status').offsetHeight || el('.screen').offsetHeight < innerHeight - 12) throw Error('unexpected terminal chrome')
  const initialCols = cols
  await apla.call('test.font')
  await until(() => getComputedStyle(el('.xterm-rows')).fontSize === '22px' && cols < initialCols)
  const style = getComputedStyle(el('.xterm-rows'))
  if (!style.fontFamily.includes('Go Mono') || style.fontWeight !== '700' || style.fontStyle !== 'italic' ||
      box !== el('.xterm-helper-textarea') || !el('.xterm-rows').textContent.includes('中文')) {
    throw Error('terminal font or session changed unexpectedly: ' + style.font)
  }
  const clipboardData = new DataTransfer()
  clipboardData.setData('text/plain','终端输入')
  box.dispatchEvent(new ClipboardEvent('paste',{clipboardData,bubbles:true,cancelable:true}))
  el('.screen').style.width = '260px'
  await until(() => el('.xterm-rows')?.textContent.includes('RESIZED'))
  const key = (key, shiftKey = false) => document.activeElement.dispatchEvent(new KeyboardEvent('keydown', {key, shiftKey, bubbles:true, cancelable:true}))
  const menu = () => el('[role="menu"]')
  const context = () => box.dispatchEvent(new MouseEvent('contextmenu', {clientX:innerWidth-1, clientY:innerHeight-1, bubbles:true, cancelable:true}))
  context()
  await until(() => menu() && document.activeElement.textContent === '清屏')
  const bounds = menu().getBoundingClientRect()
  if (bounds.bottom > innerHeight || bounds.right > innerWidth || !menu().textContent.includes('test-host')) throw Error('misplaced or incomplete menu ' + JSON.stringify({bounds, innerWidth, innerHeight, text:menu().textContent}))
  key('Escape')
  await until(() => !menu() && document.activeElement === box)
  context()
  await until(() => menu() && document.activeElement.textContent === '清屏')
  document.activeElement.click()
  await until(() => !menu() && document.activeElement === box && !el('.xterm-rows').textContent.includes('中文'))
  key('F10', true)
  await until(() => menu() && document.activeElement.textContent === '清屏')
  key('ArrowDown')
  if (document.activeElement.textContent !== '结束') throw Error('keyboard menu navigation failed')
  document.activeElement.click()
  await until(() => released && el('.status')?.textContent.includes('已关闭'))
  exiting = true
  released = false
  el('.status button').click()
  await until(() => released && el('[role="status"]')?.textContent.includes('已退出'))
  await until(() => resets === 2 && finished === 2)
  await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	done := make(chan string, 1)
	input, resized, closed := make(chan string, 4), make(chan bool, 1), make(chan bool, 1)
	id := "browser"
	changeFont := make(chan struct{}, 1)
	pageServer, err := vuepage.Open(page.Source+exercise, append(page.Methods, "test.done", "test.font"), func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		var r response
		switch method {
		case "terminal.start":
			r.Session = id
			r.Name = "shell"
			r.Host = "test-host"
		case "terminal.poll":
			for _, chunk := range chunks {
				if p.After == 0 {
					r.Data = chunk
					break
				}
				p.After -= int64(len(chunk))
			}
			if r.Data == nil && p.After == 0 {
				select {
				case <-resized:
					r.Data = []byte("RESIZED")
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			} else if r.Data == nil {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		case "terminal.input":
			input <- string(p.Data)
		case "terminal.resize":
			if p.Cols < 40 {
				select {
				case resized <- true:
				default:
				}
			}
		case "terminal.ping":
			return json.RawMessage("true"), nil
		case "terminal.close":
			closed <- true
		case "test.font":
			changeFont <- struct{}{}
		case "test.done":
			done <- string(raw)
		}
		return json.Marshal(r)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer pageServer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(), "--window-size=720,290", "--no-first-run", "--disable-background-networking", "--disable-component-update", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--app="+pageServer.URL())
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process.Signal(os.Interrupt) != nil {
			cancel()
		}
		cmd.Wait()
	}()
	select {
	case <-changeFont:
		pageServer.SetTheme(vuepage.NewTheme("vs", nil).WithFont(vuepage.Font{Family: "Go Mono", Size: 22, Style: "bold-italic"}))
	case result := <-done:
		t.Fatal(result)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case result := <-done:
		if !strings.Contains(result, `"ok":true`) {
			t.Fatal(result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case text := <-input:
		if text != "终端输入" {
			t.Fatalf("wrong input %q", text)
		}
	case <-ctx.Done():
		t.Fatal("no input")
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("no close")
	}
}

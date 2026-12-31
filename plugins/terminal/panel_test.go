package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/solosw/AplaResearch/sdk/gopage"
	"github.com/solosw/AplaResearch/sdk/rpc"
)

func nodeText(n *gopage.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(n.Text)
	if n.Grid != nil {
		for _, row := range n.Grid.Lines {
			for _, r := range row {
				b.WriteString(r.Text)
			}
			b.WriteByte('\n')
		}
		return strings.TrimRight(b.String(), "\n")
	}
	for _, c := range n.Children {
		b.WriteString(nodeText(c))
	}
	return b.String()
}

func testPanel(t *testing.T) (*panel, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := newPanel(response{Session: rand.Text(), Name: "sh", Host: "localhost"}, &shell{input: w, resize: func(cols, rows int) error { return nil }})
	t.Cleanup(func() { p.v.Close(); w.Close(); r.Close() })
	return p, r
}

func TestPanelGrid(t *testing.T) {
	p, input := testPanel(t)
	initial := p.frame()
	if len(initial.Root.Children) != 2 || initial.Root.Children[1].Tag != "grid" || strings.Contains(nodeText(initial.Root), "发送") {
		t.Fatal("expected header and grid only")
	}
	for _, b := range []byte("\x1b[31;1m中e\u0301文\x1b[0m!\r\n\x1b[6n") {
		p.write([]byte{b})
	}
	if text := nodeText(p.frame().Root.Children[1]); text != "中e\u0301文!" {
		t.Fatalf("split input %q", text)
	}
	p.action(gopage.Request{ID: outputID, Type: "text", Value: "cmd"})
	p.action(gopage.Request{ID: outputID, Type: "key", Key: "⏎"})
	p.action(gopage.Request{ID: interruptID, Type: "click"})
	want := "\x1b[2;1Rcmd\r\x03"
	_ = input.SetReadDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, len(want))
	if _, err := io.ReadFull(input, b); err != nil || string(b) != want {
		t.Fatalf("%q %v", b, err)
	}
	p.v.WriteString("\x1b[?1049h\x1b[?1002h\x1b[Halt")
	g := p.frame().Root.Children[1]
	if !g.Grid.Mouse || nodeText(g) != "alt" {
		t.Fatal(g.Grid.Mouse, nodeText(g))
	}
	p.v.WriteString("\x1b[?1002l\x1b[?1049l")
	g = p.frame().Root.Children[1]
	if g.Grid.Mouse || !strings.HasPrefix(nodeText(g), "中") {
		t.Fatal(g.Grid.Mouse, nodeText(g))
	}
	p.action(gopage.Request{ID: outputID, Type: "resize", X: 40, Y: 3})
	p.v.WriteString("one\r\ntwo\r\nthree\r\nfour")
	f := p.action(gopage.Request{ID: outputID, Type: "scroll", Y: -1}).Panel
	if f.Root == nil || !strings.Contains(nodeText(f.Root), "one") || p.v.ScrollOffset() != 1 {
		t.Fatal(f, p.v.ScrollOffset())
	}
	p.action(gopage.Request{ID: outputID, Type: "text", Value: "a"})
	if p.v.ScrollOffset() != 0 {
		t.Fatal("input did not restore live view")
	}
}

func TestPanelBudget(t *testing.T) {
	p, _ := testPanel(t)
	p.v.Resize(320, 140)
	row := strings.Repeat("\x1b[1;95;105m<\u0301\x1b[96;106m&\u0301", 159)
	p.v.WriteString(strings.Repeat(row+"\r\n", 140) + "end")
	b, err := json.Marshal(response{Panel: p.frame()})
	if err != nil || len(b) > 768<<10 || !strings.Contains(string(b), "end") {
		t.Fatal(len(b), err)
	}
}

func TestPanelPollAndActions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := testPanel(t)
		o := output{chunks: make(chan []byte, 1)}

		result := make(chan response, 1)
		go func() { result <- p.poll(&o, 0) }()
		synctest.Wait()
		start := time.Now()
		p.action(gopage.Request{ID: outputID, Type: "text", Value: "cmd"})
		if time.Since(start) > 0 {
			t.Fatal("input waited for output")
		}
		idle := <-result
		if idle.Panel == nil || idle.Panel.Root != nil || idle.Panel.After != 0 || time.Since(start) > 2*time.Second {
			t.Fatal(idle)
		}
		o.chunks <- []byte("abc\r\n")
		first := p.poll(&o, 0).Panel
		if first.After != 5 || first.Badge.Increment != 1 || !strings.Contains(nodeText(first.Root), "abc") {
			t.Fatal(first)
		}
		clearFrame := p.action(gopage.Request{ID: clearID}).Panel
		if clearFrame.Revision <= first.Revision || strings.Contains(nodeText(clearFrame.Root), "abc") {
			t.Fatal(clearFrame)
		}
		if retry := p.poll(&o, 0).Panel; retry != first {
			t.Fatal("retry mutated terminal state")
		}
		if p.poll(&o, first.After).Panel.Root != nil || p.poll(&o, 0).Error == "" {
			t.Fatal("acknowledged poll replayed after idle read")
		}
		if p.poll(&o, 1).Error == "" {
			t.Fatal("accepted partial cursor")
		}
		o.chunks <- []byte("next")
		second := p.poll(&o, first.After).Panel
		if second.Revision <= clearFrame.Revision || nodeText(second.Root.Children[1]) != "next" {
			t.Fatal(second)
		}
		close(o.chunks)
		done := p.poll(&o, second.After).Panel
		if !done.Done || done.Badge.State != "done" || !strings.Contains(nodeText(done.Root), "新建终端") || p.poll(&o, second.After).Panel != done {
			t.Fatal(done)
		}
	})
}

func TestPanelFailedExit(t *testing.T) {
	p, _ := testPanel(t)
	o := output{chunks: make(chan []byte), status: "exit status 1"}
	close(o.chunks)
	f := p.poll(&o, 0).Panel
	if !f.Done || f.Badge.State != "failed" || !strings.Contains(nodeText(f.Root), o.status) {
		t.Fatal(f)
	}
}

func TestPanelRejectEvents(t *testing.T) {
	id := rand.Text()
	for _, e := range []gopage.Request{{Type: "click", ID: restartID, Session: id}, {Type: "click", ID: 4, Session: "../bad"}, {Type: "keydown", Key: "ArrowLeft", ID: 5, Session: id}, {Type: "open", Session: id}, {Type: "poll", Session: id}} {
		if validPanelEvent(panelConfig.Method, e) {
			t.Fatal(e)
		}
	}
	if validPanelEvent(panelConfig.Poll, gopage.Request{Type: "poll", Session: id, After: -1}) {
		t.Fatal("negative cursor")
	}
	if validPanelEvent(panelConfig.Method, gopage.Request{Type: "click", Session: id, ID: clearID, Fields: map[int]string{5: "old command"}}) {
		t.Fatal("unexpected draft")
	}
}

func TestNativeTerminal(t *testing.T) {
	if testing.Short() || runtime.GOOS == "windows" {
		t.Skip("requires POSIX PTY")
	}
	bin := filepath.Join(t.TempDir(), "terminal")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	data, log, work := t.TempDir(), filepath.Join(t.TempDir(), "log"), t.TempDir()
	// This executable is installed on its own. Opening a Go tab must not even
	// attempt to validate the absent xterm files.
	var registered bool
	host := func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		switch method {
		case "apla.layout.get":
			return json.RawMessage(`{"goPage":true,"cellGrid":true}`), nil
		case "apla.layout.registerPage":
			var page struct {
				Kind          string
				GoPage        gopage.Config
				Entry, Source json.RawMessage
			}
			if err := json.Unmarshal(raw, &page); err != nil {
				return nil, err
			}
			registered = page.Kind == "go" && page.GoPage == panelConfig && page.Entry == nil && page.Source == nil
			return json.RawMessage(`{"ok":true}`), nil
		default:
			t.Errorf("unexpected callback %q", method)
			return nil, nil
		}
	}
	if err := rpc.CallWithHost(t.Context(), bin, data, log, work, "terminal.open", nil, nil, host); err != nil || !registered {
		t.Fatal("register without xterm", err)
	}
	call := func(req gopage.Request) *gopage.Frame {
		t.Helper()
		method := panelConfig.Method
		if req.Type == "poll" {
			method = panelConfig.Poll
		}
		var frame gopage.Frame
		if err := rpc.Call(t.Context(), bin, data, log, work, method, req, &frame); err != nil {
			t.Fatal(method, err)
		}
		return &frame
	}
	open := func() string {
		t.Helper()
		f := call(gopage.Request{Type: "open"})
		if f.Root == nil || !sessionID.MatchString(f.Session) || !f.Badge.Reset || f.Badge.State != "running" || f.Revision == 0 {
			t.Fatal(f)
		}
		t.Cleanup(func() {
			_ = rpc.Call(context.Background(), bin, data, log, work, panelConfig.Close, params{Session: f.Session}, nil)
		})
		return f.Session
	}
	id := open()
	if err := rpc.Call(t.Context(), bin, data, log, t.TempDir(), panelConfig.Poll, gopage.Request{Session: id, Type: "poll"}, nil); err == nil {
		t.Fatal("cross-workspace poll")
	}
	if err := rpc.Call(t.Context(), bin, data, log, work, "terminal.poll", params{Session: id}, nil); err == nil {
		t.Fatal("mixed raw and framed polling")
	}
	send := func(session, text string) {
		call(gopage.Request{Session: session, Type: "text", ID: outputID, Value: text})
		call(gopage.Request{Session: session, Type: "key", ID: outputID, Key: "⏎"})
	}
	resized := call(gopage.Request{Session: id, Type: "resize", ID: outputID, X: 87, Y: 28})
	if g := resized.Root.Children[1].Grid; g.Cols != 87 || g.Rows != 28 {
		t.Fatal(g)
	}
	send(id, "stty size; echo $((76543+12345))")
	req := gopage.Request{Type: "poll", Session: id}
	deadline := time.Now().Add(10 * time.Second)
	for {
		f := call(req)
		if time.Now().After(deadline) || f.Done {
			t.Fatal("missing arithmetic result")
		}
		if f.Root == nil {
			continue
		}
		b, _ := json.Marshal(f)
		again, _ := json.Marshal(call(req))
		if !bytes.Equal(b, again) {
			t.Fatal("non-idempotent poll")
		}
		if f.After <= req.After {
			t.Fatal(f.After)
		}
		req.After = f.After
		if strings.Contains(nodeText(f.Root), "88888") && strings.Contains(nodeText(f.Root), "28 87") {
			break
		}
	}
	if f := call(gopage.Request{Session: id, Type: "click", ID: clearID}); strings.Contains(nodeText(f.Root), "88888") {
		t.Fatal("clear")
	}
	if f := call(gopage.Request{Session: id, Type: "click", ID: stopID}); !f.Done || f.Badge.State != "done" {
		t.Fatal(f)
	}
	next := open()
	if id == next {
		t.Fatal("reused session")
	}
	send(next, "exit")
	req = gopage.Request{Type: "poll", Session: next}
	for time.Now().Before(deadline) {
		f := call(req)
		if f.Done {
			if f.Badge.State != "done" || !call(req).Done {
				t.Fatal(f)
			}
			return
		}
		req.After = f.After
	}
	t.Fatalf("shell did not exit (cursor %d)", req.After)
}

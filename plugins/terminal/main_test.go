package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTerminalManifest(t *testing.T) {
	data, err := os.ReadFile("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version, GroupMethod, NameEn string
		Sidebar                      json.RawMessage
	}
	if json.Unmarshal(data, &manifest) != nil || manifest.Version != "1.7.0" || manifest.Sidebar != nil || manifest.GroupMethod != "terminal.open" || manifest.NameEn != "Terminal" {
		t.Fatal("expected grouped terminal 1.7.0 without a sidebar")
	}
}

func TestTerminalAssetValidation(t *testing.T) {
	dir := t.TempDir()
	load := func() (string, error) { return loadModule(dir) }
	checkRejected := func(asset, reason string) {
		t.Helper()
		req := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"terminal.open","params":{}}
{"jsonrpc":"2.0","id":"layout","result":{"goPage":false}}`)
		var out bytes.Buffer
		if err := serve(req, &out, dir, load); err != nil {
			t.Fatal(err)
		}
		var reply struct{ Error struct{ Message string } }
		dec := json.NewDecoder(&out)
		checkLayoutQuery(t, dec)
		if err := dec.Decode(&reply); err != nil {
			t.Fatal(err)
		}
		msg := reply.Error.Message
		if !strings.Contains(msg, asset) || !strings.Contains(msg, reason) || !strings.Contains(msg, "重新安装") {
			t.Fatalf("expected actionable %s error for %s, got %q", reason, asset, msg)
		}
	}
	for _, asset := range []string{"xterm.js", "addon-fit.js", "xterm.css"} {
		checkRejected(asset, "缺失")
		data, err := os.ReadFile(asset)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, asset)
		data[0] ^= 1
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		checkRejected(asset, "SHA-256")
		data[0] ^= 1
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if source, err := load(); err != nil || !strings.HasSuffix(source, pageJS) {
		t.Fatalf("loading verified assets failed: %v", err)
	}
}

func checkLayoutQuery(t *testing.T, dec *json.Decoder) {
	t.Helper()
	var query struct {
		JSONRPC, ID, Method string
		Params              json.RawMessage
	}
	if dec.Decode(&query) != nil || query.JSONRPC != "2.0" || query.ID != "layout" || query.Method != "apla.layout.get" || string(query.Params) != "{}" {
		t.Fatal("expected layout query before registration")
	}
}

func TestTerminalLayoutResponse(t *testing.T) {
	for _, tc := range []struct {
		response string
		web      bool
	}{
		{`{"jsonrpc":"2.0","id":"layout","error":{"code":-32601,"message":"Method not found"}}`, true},
		{`{"jsonrpc":"2.0","id":"another","result":{"goPage":true}}`, false},
		{`{"jsonrpc":"2.0","id":"layout","error":{"code":-32000,"message":"Workspace closed"}}`, false},
	} {
		req := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"terminal.open","params":{}}` + "\n" + tc.response)
		var out bytes.Buffer
		loaded := false
		err := serve(req, &out, t.TempDir(), func() (string, error) { loaded = true; return "", errors.New("web assets missing") })
		if err != nil || loaded != tc.web {
			t.Fatal(tc.response, err)
		}
		dec := json.NewDecoder(&out)
		checkLayoutQuery(t, dec)
		var reply struct{ Error *struct{ Message string } }
		if dec.Decode(&reply) != nil || reply.Error == nil || reply.Error.Message == "" {
			t.Fatal(out.String())
		}
	}
}

func TestTerminalTabs(t *testing.T) {
	workspace := t.TempDir()
	var in, out bytes.Buffer
	enc := json.NewEncoder(&in)
	enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "plugin.initialize"})
	layouts := []map[string]bool{{"goPage": true, "cellGrid": true}, {"goPage": true}, {"cellGrid": true}, {"goPage": true, "cellGrid": true}}
	for i, layout := range layouts {
		enc.Encode(map[string]any{"jsonrpc": "2.0", "id": i + 2, "method": "terminal.open", "params": struct{}{}})
		enc.Encode(map[string]any{"jsonrpc": "2.0", "id": "layout", "result": layout})
		enc.Encode(map[string]any{"jsonrpc": "2.0", "id": "tab", "result": map[string]bool{"ok": true}})
	}
	enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 6, "method": "terminal.open", "params": map[string]string{"folder": t.TempDir()}})
	enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "sidebar.activate"})
	loads := 0
	if err := serve(&in, &out, workspace, func() (string, error) { loads++; return pageJS, nil }); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(&out)
	var registration struct{ Result struct{ Methods []string } }
	if dec.Decode(&registration) != nil || !slices.Equal(registration.Result.Methods, append([]string{"terminal.open"}, methods...)) {
		t.Fatal("invalid methods")
	}
	var previous string
	if loads != 2 {
		t.Fatalf("web assets loaded %d times, want 2", loads)
	}
	for _, layout := range layouts {
		checkLayoutQuery(t, dec)
		var callback struct {
			Method string
			Params json.RawMessage
		}
		var page struct {
			ID, Title, Region           string
			Open, Background            bool
			Methods                     []string
			GoPage, Entry, Source, Kind json.RawMessage
		}
		var result struct{ Result struct{ OK bool } }
		if dec.Decode(&callback) != nil || json.Unmarshal(callback.Params, &page) != nil || dec.Decode(&result) != nil ||
			callback.Method != "apla.layout.registerPage" || page.ID == previous || page.Region != "tab" || !page.Open ||
			!strings.HasPrefix(page.ID, "shell-") || !sessionID.MatchString(strings.TrimPrefix(page.ID, "shell-")) ||
			page.Title != filepath.Base(shellExecutable()) || !page.Background || !result.Result.OK {
			t.Fatal("expected a fresh, selected terminal tab")
		}
		if layout["goPage"] && layout["cellGrid"] {
			want := []string{"terminal.panel", "terminal.panel.poll", "terminal.ping", "terminal.close", "terminal.badge"}
			cfg, _ := json.Marshal(panelConfig)
			if !slices.Equal(page.Methods, want) || string(page.Kind) != `"go"` || !bytes.Equal(page.GoPage, cfg) || page.Entry != nil || page.Source != nil {
				t.Fatal("expected pure Go controls without web assets")
			}
		} else {
			want := []string{"terminal.start", "terminal.poll", "terminal.input", "terminal.resize", "terminal.ping", "terminal.close", "terminal.badge"}
			var source string
			if !slices.Equal(page.Methods, want) || page.Kind != nil || page.GoPage != nil || string(page.Entry) != `"page.js"` || json.Unmarshal(page.Source, &source) != nil || source != pageJS {
				t.Fatal("expected browser page registration")
			}
		}
		previous = page.ID
	}
	var denied struct{ Error *struct{ Code int } }
	if dec.Decode(&denied) != nil || denied.Error == nil || denied.Error.Code != -32602 {
		t.Fatal("opened a terminal for another workspace")
	}
	if dec.Decode(&denied) != nil || denied.Error == nil || denied.Error.Code != -32601 {
		t.Fatal("accepted the removed sidebar method")
	}
}

func TestSessionBounds(t *testing.T) {
	id := rand.Text()
	if !validParams("terminal.input", params{Session: id, Data: []byte{3}}) ||
		validParams("terminal.input", params{Session: id, Data: make([]byte, 32769)}) ||
		validParams("terminal.poll", params{Session: "../session"}) ||
		validParams("terminal.poll", params{Session: id, After: -1}) ||
		validParams("terminal.resize", params{Session: id, Rows: 0, Cols: 80}) ||
		validParams("terminal.start", params{Rows: 24, Cols: 1001}) {
		t.Fatal("invalid terminal request validation")
	}
	t.Chdir(t.TempDir())
	raw, _ := json.Marshal(endpoint{Port: 1, Workspace: "other", Secret: rand.Text()})
	if err := os.WriteFile(id+".json", raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := forward("current", "terminal.poll", params{Session: id}); err == nil || !strings.Contains(err.Error(), "工作区") {
		t.Fatal("did not reject mismatched workspace", err)
	}
}

func TestPollAcknowledgement(t *testing.T) {
	o := output{chunks: make(chan []byte, 2)}
	o.chunks <- []byte{0xff, 0}
	o.chunks <- []byte("文本")
	close(o.chunks)
	want := append([]byte{0xff, 0}, "文本"...)
	for range 2 {
		if r := o.poll(0); r.Done || !bytes.Equal(r.Data, want) {
			t.Fatalf("lost or corrupt output: %+v", r)
		}
	}
	if o.poll(1).Error == "" || !o.poll(int64(len(want))).Done {
		t.Fatal("partial acknowledgement or missing EOF")
	}
}

func TestCloseWithBackpressure(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a local PTY")
	}
	sh, err := startShell(t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	o := output{chunks: make(chan []byte, 1)}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		o.pump(sh, stop)
		close(done)
	}()
	command := "printf '%64000s' hello\r"
	if runtime.GOOS == "windows" {
		command = "for /L %n in (1,1,2000) do @echo hello\r"
	}
	_, err = io.WriteString(sh, command)
	deadline := time.Now().Add(3 * time.Second)
	for len(o.chunks) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || len(o.chunks) == 0 {
		t.Error("expected unread terminal output", err)
	}
	close(stop)
	if err := sh.Close(); err != nil {
		t.Error(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked terminal pump after close")
	}
	if !errors.Is(sh.Resize(40, 16), os.ErrClosed) || sh.Close() != nil {
		t.Error("closed shell accepted resize or failed to close twice")
	}
}

func TestShellLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a local PTY")
	}
	dir := t.TempDir()
	s, err := startShell(dir, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Resize(93, 29); err != nil {
		t.Fatal(err)
	}
	// Wait for the interactive shell to start before submitting the command.
	// Its startup can flush input already queued in the slave's line discipline.
	ready := make(chan struct{})
	out := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		if _, err := io.CopyN(&buf, s, 1); err == nil {
			close(ready)
			_, _ = io.Copy(&buf, io.LimitReader(s, 64<<10))
		}
		out <- buf.String()
	}()
	wait := make(chan error, 1)
	go func() { wait <- s.Wait() }()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("shell did not display a prompt")
	}
	command := "stty size; printf 'apla-%s\\n' ok; exit 0\r"
	if runtime.GOOS == "windows" {
		command = "echo apla-^ok & exit 0\r"
	}
	if _, err = io.WriteString(s, command); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-wait:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("shell did not exit")
	}
	time.AfterFunc(300*time.Millisecond, func() { s.Close() })
	select {
	case text := <-out:
		if !strings.Contains(text, "apla-ok") || runtime.GOOS != "windows" && !strings.Contains(text, "29 93") {
			t.Fatal("missing terminal output or incorrect size")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("close did not interrupt read")
	}
}

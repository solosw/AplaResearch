package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/solosw/AplaResearch/sdk"
)

func TestRegisterPage(t *testing.T) {
	// SDK host calls use their own request id. Respond using the emitted id.
	in, writer := net.Pipe()
	defer writer.Close()
	defer in.Close()
	in.SetDeadline(time.Now().Add(3 * time.Second))
	writer.SetDeadline(time.Now().Add(3 * time.Second))
	go sdk.ServeIO(in, in, methods())
	enc := json.NewEncoder(writer)
	dec := json.NewDecoder(writer)
	if err := enc.Encode(fields{"jsonrpc": "2.0", "id": 0, "method": "plugin.initialize"}); err != nil {
		t.Fatal(err)
	}
	var init json.RawMessage
	if err := dec.Decode(&init); err != nil || !strings.Contains(string(init), "browser.open") {
		t.Fatal(err, string(init))
	}
	if err := enc.Encode(fields{"jsonrpc": "2.0", "id": 1, "method": "browser.open", "params": fields{}}); err != nil {
		t.Fatal(err)
	}
	var call struct {
		ID     any
		Method string
		Params struct {
			Source  string
			Methods []string
		}
	}
	if err := dec.Decode(&call); err != nil {
		t.Fatal(err)
	}
	if call.Method != "apla.layout.registerPage" || call.Params.Source != pageJS || len(call.Params.Methods) != len(pageMethods) {
		t.Fatal("unexpected page registration")
	}
	enc.Encode(fields{"jsonrpc": "2.0", "id": call.ID, "result": fields{"ok": true}})
	var reply struct{ Result struct{ OK bool } }
	if err := dec.Decode(&reply); err != nil || !reply.Result.OK {
		t.Fatalf("page reply %v: %v", reply, err)
	}

}

func TestBrowserMCP(t *testing.T) {
	// A CDP fixture and a real SDK client exercise the two callers sharing one
	// page without launching any installed browser or contacting external sites.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		text := "ready"
		for {
			var cmd struct {
				ID     int
				Method string
				Params fields
			}
			if err := ws.ReadJSON(&cmd); err != nil {
				return
			}
			res := fields{}
			switch cmd.Method {
			case "Page.captureScreenshot":
				res["data"] = "YWJj"
			case "Input.insertText":
				text, _ = cmd.Params["text"].(string)
			case "Page.createIsolatedWorld":
				res["executionContextId"] = 1
			case "Runtime.evaluate":
				res["result"] = fields{"value": fields{"text": text, "last": 1}}
			case "Target.getTargetInfo":
				res["targetInfo"] = fields{"title": text, "url": "about:blank"}
			}
			if err := ws.WriteJSON(fields{"id": cmd.ID, "result": res}); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	tab := &tab{page: &browserPage{conn: ws}, mode: "off", ai: strings.Repeat("a", 32), workspace: t.TempDir()}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			tab.handle(conn)
			conn.Close()
		}
	}()
	c := connection{Endpoint: strings.TrimPrefix(l.Addr().String(), "127.0.0.1:") + "." + tab.ai, Workspace: tab.workspace}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	a, b := mcp.NewInMemoryTransports()
	s, err := browserServer(c).Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	tools, err := client.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != len(browserTools) {
		t.Fatal(err)
	}
	invoke := func(name string, args fields, denied bool) *mcp.CallToolResult {
		t.Helper()
		r, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "browser_" + name, Arguments: args})
		if err != nil || r.IsError != denied {
			t.Fatalf("%s: %#v %v", name, r, err)
		}
		return r
	}
	access := func(mode string) {
		t.Helper()
		if _, err := tab.dispatch(request{Method: "browser.action", Params: action{Action: "access", Mode: mode}}, false); err != nil {
			t.Fatal(err)
		}
	}
	invoke("snapshot", fields{}, true)
	invoke("type", fields{"text": "blocked"}, true)
	invoke("screenshot", fields{}, true)
	if _, err := exchange(c.Endpoint, request{Workspace: c.Workspace + "x", Method: "mcp", Params: action{Action: "snapshot"}}); err == nil {
		t.Fatal("cross-workspace request succeeded")
	}
	access("control")
	if _, err := tab.dispatch(request{Method: "mcp", Params: action{Action: "access", Mode: "off"}}, true); err == nil {
		t.Fatal("agent changed permission")
	}
	invoke("type", fields{"text": "你好"}, false)
	page, err := tab.dispatch(request{Method: "browser.poll", Params: action{Width: 800, Height: 600}}, false)
	if err != nil || page.Title != "你好" || page.Frame == "" {
		t.Fatal(err, page)
	}
	again, err := tab.dispatch(request{Method: "browser.poll", Params: action{Width: 800, Height: 600, FrameID: page.FrameID}}, false)
	if err != nil || again.FrameID == "" || again.Frame != "" || again.Title != "你好" {
		t.Fatal("duplicate frame retransmitted or metadata lost", again, err)
	}
	invoke("screenshot", fields{}, false)
	if r := invoke("snapshot", fields{}, false); r.Content[0].(*mcp.TextContent).Text != "你好" {
		t.Fatal("wrong page")
	}
	access("off")
	invoke("snapshot", fields{}, true)
}

func TestReconnectOriginalPage(t *testing.T) {
	var discoveries, inserts, policies, sizes, shots atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/list" {
			discoveries.Add(1)
			json.NewEncoder(w).Encode([]fields{{"type": "page", "webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/page/original"}})
			return
		}
		if r.URL.Path != "/devtools/page/original" {
			t.Error("unexpected target", r.URL.Path)
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var cmd struct {
				ID     int
				Method string
				Params fields
			}
			if ws.ReadJSON(&cmd) != nil {
				return
			}
			res := fields{}
			switch cmd.Method {
			case "Browser.setDownloadBehavior":
				if cmd.Params["behavior"] != "deny" {
					t.Error("download allowed")
				}
				policies.Add(1)
			case "Emulation.setDeviceMetricsOverride":
				sizes.Add(1)
			case "Page.captureScreenshot":
				if shots.Add(1) == 1 {
					ws.WriteJSON(fields{"id": cmd.ID, "error": fields{"message": "Not attached to an active page"}})
					continue
				}
				res["data"] = "YWJj"
			case "Input.insertText":
				inserts.Add(1)
				return // The browser applied the input but its reply was lost.
			}
			if ws.WriteJSON(fields{"id": cmd.ID, "result": res}) != nil {
				return
			}
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	port := strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
	if err := os.WriteFile(filepath.Join(dir, "DevToolsActivePort"), []byte(port+"\n/devtools/browser/test"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	page, err := connectPage(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer page.disconnect()
	tab := &tab{page: page, mode: "control"}
	poll := request{Method: "browser.poll", Params: action{Width: 800, Height: 600}}
	if result, err := tab.dispatch(poll, false); err != nil || result.Status == "" || result.Frame != "" {
		t.Fatal("temporary renderer transition caused a failure", result, err)
	}
	if result, err := tab.dispatch(poll, false); err != nil || result.Frame == "" {
		t.Fatal(result, err)
	}
	if _, err := tab.dispatch(request{Method: "browser.action", Params: action{Action: "insert", Text: "hello"}}, false); err == nil || page.conn != nil {
		t.Fatal("lost reply left an unusable socket")
	}
	if _, err := tab.dispatch(request{Method: "mcp", Params: action{Action: "insert", Text: "again"}}, true); err == nil {
		t.Fatal("input accepted while disconnected")
	}
	if result, err := tab.dispatch(poll, false); err != nil || result.Frame == "" || result.Mode != "control" {
		t.Fatal(result, err)
	}
	if discoveries.Load() != 1 || inserts.Load() != 1 || policies.Load() != 2 || sizes.Load() != 2 {
		t.Fatal("unexpected reconnect", discoveries.Load(), inserts.Load(), policies.Load(), sizes.Load())
	}
}

func TestBrowserNavigation(t *testing.T) {
	for _, s := range []string{"file:///tmp/file", "http://", "javascript:alert(1)", "chrome://settings", "https://user@example.org"} {
		if validURL(s) {
			t.Errorf("accepted %q", s)
		}
	}
	if !validURL("http://localhost:5173/") {
		t.Error("local dev server rejected")
	}
}

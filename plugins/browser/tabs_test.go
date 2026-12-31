package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the actual MCP schemas, JSON transport, page routing, and panel
// state against a disposable browser. No real account or profile is used.
func TestMCPChromePages(t *testing.T) {
	chrome := os.Getenv("APLA_VUE_BROWSER")
	if chrome == "" {
		t.Skip("requires APLA_VUE_BROWSER")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>second</title><input placeholder="name"><button onclick="document.title='ok';this.innerText=document.querySelector('input').value">Send</button><script>console.log('fixture-ready')</script>`)
	}))
	defer site.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	profile := t.TempDir()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-background-networking", "--no-first-run", "--no-default-browser-check", "--disable-sync", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeChrome(profile) != nil {
			cancel()
		}
		cmd.Wait()
	}()
	first, err := connectPage(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	owner := &tab{page: first, mode: "control", workspace: t.TempDir()}
	owner.addPage(first)
	defer func() {
		for _, p := range owner.pages {
			p.disconnect()
		}
	}()
	a, b := mcp.NewInMemoryTransports()
	server, err := browserServer(testMCPPage{owner}).Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	tools, err := client.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 37 {
		t.Fatalf("tool list: %v %v", tools, err)
	}
	call := func(op string, params fields, want string) {
		t.Helper()
		r, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "browser_" + op, Arguments: params})
		if err != nil {
			t.Fatal(op, err)
		}
		if len(r.Content) == 0 {
			t.Fatal(op, "empty")
		}
		text := r.Content[0].(*mcp.TextContent).Text
		if r.IsError || !strings.Contains(text, want) {
			t.Fatalf("%s → %q, want %q", op, text, want)
		}
	}
	call("tabs", fields{}, `"tabId":1`)
	call("open", fields{"url": site.URL}, `"tabId":2`)
	call("wait", fields{"text": "Send", "timeout": 2500}, "")
	call("snapshot", fields{"tabId": 2}, "Send")
	call("act", fields{"steps": []fields{{"action": "type", "into": "name", "text": "complete"}, {"action": "click", "role": "button"}, {"action": "wait", "text": "complete", "timeout": 1000}}}, `"completed":3`)
	call("evaluate", fields{"expression": "Promise.resolve(document.title)"}, "ok")
	call("storage", fields{"kind": "localStorage", "action": "set", "name": "note", "value": "sample"}, "true")
	call("storage", fields{"kind": "localStorage", "action": "get", "name": "note"}, "sample")
	call("console", fields{}, "fixture-ready")
	call("network", fields{}, "127.0.0.1")
	call("memory", fields{"action": "usage"}, "")
	call("switch", fields{"tabId": 1}, `"tabId":1`)
	call("evaluate", fields{"tabId": 2, "expression": "document.title"}, "ok")
	panel := func(op string, id int) result {
		t.Helper()
		r, e := owner.dispatch(request{Method: "browser.action", Params: action{Action: op, TabID: id, Width: 800, Height: 600}}, false)
		if e != nil {
			t.Fatal(op, e)
		}
		return r
	}
	panel("switch_tab", 2)
	s := panel("poll", 0)
	if len(s.Tabs) != 2 || !s.Tabs[1].Active || s.Title != "ok" || s.Frame == "" {
		t.Fatal(s.Title, s.Tabs)
	}
	call("close", fields{"tabId": 2}, `"tabId":1`)
	if len(owner.pages) != 1 || owner.page != first {
		t.Fatal("wrong remaining page")
	}
	if _, err = owner.dispatch(request{Method: "browser.action", Params: action{Action: "access", Mode: "off"}}, false); err != nil {
		t.Fatal(err)
	}
	for _, tool := range browserTools {
		if _, err = owner.dispatch(request{Method: "mcp", Params: action{Action: tool.name}}, true); err == nil || !strings.Contains(err.Error(), "权限") {
			t.Fatal("tool not blocked", tool.name, err)
		}
	}
}

type testMCPPage struct{ owner *tab }

func (c testMCPPage) call(a action) (result, error) {
	// Exercise the same JSON round trip as a separately started worker.
	data, err := json.Marshal(a)
	if err != nil {
		return result{}, err
	}
	var params action
	if err = json.Unmarshal(data, &params); err != nil {
		return result{}, err
	}
	return c.owner.dispatch(request{Method: "mcp", Params: params}, true)
}

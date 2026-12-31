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
)

func TestDevEvents(t *testing.T) {
	p := &browserPage{}
	p.dev.debugging = true
	p.devEvent("Debugger.scriptParsed", json.RawMessage(`{"scriptId":"7","url":"app.js","length":20}`))
	p.devEvent("Debugger.paused", json.RawMessage(`{"reason":"other","callFrames":[{"callFrameId":"frame-7","location":{"scriptId":"7","lineNumber":4}}]}`))
	if id, err := p.devFrameID(0); err != nil || id != "frame-7" || len(p.dev.scripts) != 1 {
		t.Fatalf("pause or scripts missing %q %v", id, err)
	}
	if _, err := p.devFrameID(-1); err == nil {
		t.Error("negative frame accepted")
	}
	p.devEvent("Debugger.resumed", nil)
	if p.dev.paused != nil {
		t.Fatal("stale pause after resume")
	}
	p.devEvent("Runtime.executionContextsCleared", nil)
	if len(p.dev.scripts) > 0 {
		t.Error("scripts from previous document retained")
	}
	for _, op := range []struct {
		name string
		args fields
	}{
		{"memory", fields{"action": "count", "of": "Ctor()"}},
		{"memory", fields{"action": "count", "of": "Ctor;run"}},
		{"emulate", fields{"device": "phone", "cpu": float64(0)}},
		{"emulate", fields{"viewport": map[string]any{"width": float64(40000), "height": float64(1000)}}},
		{"breakpoints", fields{"action": "add", "dom": "node-removed"}},
		{"coverage", fields{"action": "stop"}},
		{"sources", fields{"action": "search", "query": "[", "regex": true}},
	} {
		if _, err := p.devTool(op.name, op.args); err == nil {
			t.Errorf("accepted %s %v", op.name, op.args)
		}
	}
}

func TestDevCSSRanges(t *testing.T) {
	got := devUsage(devSheet{Length: 30}, []devRule{
		{StartOffset: 5, EndOffset: 12, Used: true},
		{StartOffset: 2, EndOffset: 8, Used: true},
		{StartOffset: 12, EndOffset: 13, Used: true},
		{StartOffset: 14, EndOffset: 18, Used: false},
		{StartOffset: 20, EndOffset: 30, Used: true},
	})
	if got["unused"] != 9 || got["rangeCount"] != 2 {
		t.Fatal(got)
	}
}

// Run only against a fresh Chrome profile and a loopback test page. No
// external navigation, existing browser session or account is used.
func TestDevToolsChrome(t *testing.T) {
	chrome := os.Getenv("APLA_VUE_BROWSER")
	if chrome == "" {
		t.Skip("set APLA_VUE_BROWSER for local CDP tests")
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, "function localExample(value){\n  const doubled=value*2;\n  return doubled;\n}\nwindow.testResult=localExample(4)")
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><style>body{color:black}.unused{color:red}</style><div>ready</div><script src="/app.js"></script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer local.Close()
	profile := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--remote-debugging-address=127.0.0.1", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := closeChrome(profile); err != nil {
			cancel()
		}
		_ = cmd.Wait()
	}()
	p, err := connectPage(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer p.disconnect()
	if err := p.call("Page.enable", fields{}, nil); err != nil {
		t.Fatal(err)
	}
	p.dev.loaded = false
	if err := p.call("Page.navigate", fields{"url": local.URL}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.devWait(3, func() bool { return p.dev.loaded }); err != nil || !p.dev.loaded {
		t.Fatalf("local page did not load: %v", err)
	}
	tool := func(op string, args fields, expect string) {
		t.Helper()
		got, err := p.devTool(op, args)
		if err != nil || !strings.Contains(got.Text, expect) {
			t.Fatalf("%s %v: %v %s", op, args, err, got.Text)
		}
	}
	tool("sources", fields{"action": "list"}, "app.js")
	tool("sources", fields{"action": "read", "url": "app.js"}, "localExample")
	tool("sources", fields{"action": "search", "query": "LOCALEXAMPLE"}, "snippet")
	if p.dev.debugging || p.dev.paused != nil {
		t.Fatal("inspecting source left the debugger active")
	}
	tool("emulate", fields{"device": "phone", "colorScheme": "dark", "reducedMotion": true}, "phone")
	if !p.dev.viewport || p.width != 390 || p.height != 844 {
		t.Fatal("emulation size not pinned")
	}
	tool("emulate", fields{"device": "none", "colorScheme": "none", "reducedMotion": false}, "none")
	if p.dev.viewport {
		t.Fatal("viewport still pinned")
	}
	tool("emulate", fields{"viewport": map[string]any{"width": float64(800), "height": float64(600)}, "media": "print", "vision": "deuteranopia", "network": "fast4g", "cpu": float64(2), "cache": false, "timezone": "Asia/Shanghai", "locale": "zh-CN"}, "fast4g")
	tool("emulate", fields{"device": "none", "media": "none", "vision": "none", "network": "none", "cpu": float64(1), "cache": true, "timezone": "none", "locale": "none"}, "none")
	tool("memory", fields{}, "usedSize")
	tool("memory", fields{"action": "snapshot"}, "documents")
	tool("memory", fields{"action": "snapshot"}, "changeSinceSnapshot")
	tool("memory", fields{"action": "count", "of": "HTMLDivElement"}, "count")
	tool("coverage", fields{}, "unusedRanges")
	tool("performance", fields{}, "cpuSamples")
	for _, op := range []string{"performance", "coverage"} {
		tool(op, fields{"action": "start"}, "recording")
		tool(op, fields{"action": "stop"}, "paused")
	}
	tool("breakpoints", fields{"action": "add", "url": local.URL + "/app.js", "line": float64(3)}, "b1")
	// Runtime.evaluate will not reply until resume. The synchronous call must
	// surface the pause immediately and ignore the delayed reply afterwards.
	if err := p.call("Runtime.evaluate", fields{"expression": "localExample(5)"}, nil); err == nil || p.dev.paused == nil || p.conn == nil {
		t.Fatal("breakpoint was missed or the session was disconnected", err)
	}
	if frame, err := p.do(action{Action: "poll", Width: 900, Height: 500}); err != nil || frame.Status == "" {
		t.Fatal("poll did not show pause", err)
	}
	tool("debugger", fields{"action": "wait", "timeout": float64(2)}, "return doubled")
	tool("debugger", fields{"action": "eval", "expression": "doubled"}, "10")
	tool("debugger", fields{"action": "resume"}, "false")
	tool("breakpoints", fields{"action": "remove", "id": "b1"}, "breakpoints")
	tool("breakpoints", fields{"action": "add", "dom": "attribute-modified", "selector": "div"}, "b2")
	tool("breakpoints", fields{"action": "add", "exceptions": "uncaught"}, "b3")
	tool("breakpoints", fields{"action": "add", "event": "click"}, "b4")
	tool("breakpoints", fields{"action": "add", "xhr": ""}, "b5")
	tool("breakpoints", fields{"action": "clear"}, "breakpoints")
	if len(p.dev.breaks) != 0 {
		t.Fatal("breakpoints not cleared")
	}
	tool("debugger", fields{"action": "pause"}, "true")
	tool("debugger", fields{"action": "resume"}, "false")
	if err := p.call("Target.getTargetInfo", fields{}, nil); err != nil {
		t.Fatal("CDP failed after resume", err)
	}
}

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestObserveBoundedAndFiltered(t *testing.T) {
	var p browserPage
	for range obsMaxEvents + 10 {
		p.observeEvent("Runtime.consoleAPICalled", json.RawMessage(`{"type":"log","args":[{"value":"ok"}]}`))
	}
	p.observeEvent("Runtime.consoleAPICalled", json.RawMessage(`{"type":"warning","args":[{"value":"Authorization: Bearer should-not-leak"}]}`))
	p.observeEvent("Runtime.exceptionThrown", json.RawMessage(`{"exceptionDetails":{"text":"uncaught","url":"https://user:should-not-leak@localhost/test?q=should-not-leak"}}`))
	p.observeEvent("Network.requestWillBeSent", json.RawMessage(`{"requestId":"a","timestamp":3,"request":{"method":"GET","url":"https://localhost/test?q=should-not-leak","headers":{"Cookie":"should-not-leak","X-Api-Key":"should-not-leak","Accept":"text/plain"}}}`))
	p.observeEvent("Network.responseReceived", json.RawMessage(`{"requestId":"a","type":"Fetch","response":{"status":404,"headers":{"Set-Cookie":"should-not-leak","Content-Type":"text/plain"}}}`))
	p.observeEvent("Network.loadingFinished", json.RawMessage(`{"requestId":"a","timestamp":3.5,"encodedDataLength":45}`))
	if len(p.obs.events) != obsMaxEvents {
		t.Fatal(len(p.obs.events))
	}
	r := p.obs.obsLookup("r1", false)
	if r == nil || !r.Finished || r.Millis != 500 || r.Status != 404 || len(r.sent) != 1 || len(r.received) != 1 || r.URL != "https://localhost/test" {
		t.Fatal(r)
	}
	reply, err := p.obs.obsList("history", fields{"since": "1h", "failed": true})
	if err != nil || strings.Contains(reply.Text, "should-not-leak") || !strings.Contains(reply.Text, "uncaught") || !strings.Contains(reply.Text, "404") || !strings.Contains(reply.Text, obsHidden) {
		t.Fatal(reply.Text, err)
	}
	reply, err = p.obs.obsList("console", fields{"level": "error", "clear": true})
	if err != nil || !strings.Contains(reply.Text, "uncaught") || strings.Contains(reply.Text, "warning") || len(p.obs.events) != 1 {
		t.Fatal(reply.Text, err)
	}
	if _, err = p.obs.obsList("history", fields{"since": "???"}); err == nil {
		t.Fatal("invalid time accepted")
	}
	if s := obsBody(`{"data":[{"accessToken":"should-not-leak","api_key":"should-not-leak","name":"user"}]}`, "application/json"); !strings.Contains(s, "user") || strings.Contains(s, "should-not-leak") {
		t.Fatal(s)
	}
}

func TestObserveAsyncReplies(t *testing.T) {
	type cmd struct {
		ID     int
		Method string
		Params fields
	}
	got := make(chan cmd, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var c cmd
			if err := ws.ReadJSON(&c); err != nil {
				return
			}
			if c.Method == "Runtime.evaluate" {
				ws.WriteJSON(fields{"method": "Page.javascriptDialogOpening", "params": fields{"type": "prompt", "message": "prompt"}})
				ws.WriteJSON(fields{"method": "Fetch.requestPaused", "params": fields{"requestId": "x", "resourceType": "Fetch", "request": fields{"url": "http://localhost/test?q=a", "method": "GET"}}})
				for range 3 {
					var async cmd
					if ws.ReadJSON(&async) != nil {
						return
					}
					got <- async
					ws.WriteJSON(fields{"id": async.ID, "result": fields{}})
				}
			}
			if ws.WriteJSON(fields{"id": c.ID, "result": fields{"done": true}}) != nil {
				return
			}
		}
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	p := browserPage{conn: conn}
	if _, err = p.observe("dialog", fields{"accept": true, "text": "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err = p.observe("intercept", fields{"action": "mock", "url": "http://localhost/*", "times": float64(1), "body": "hello"}); err != nil {
		t.Fatal(err)
	}
	var reply struct{ Done bool }
	if err = p.call("Runtime.evaluate", fields{}, &reply); err != nil || !reply.Done {
		t.Fatal(reply, err)
	}
	if len(got) != 3 {
		t.Fatal("missing asynchronous replies", len(got))
	}
	d, f, end := <-got, <-got, <-got
	if d.Method != "Page.handleJavaScriptDialog" || d.Params["promptText"] != "ok" || f.Method != "Fetch.fulfillRequest" || f.Params["body"] != "aGVsbG8=" || end.Method != "Fetch.disable" || len(p.obs.rules) != 0 || p.obs.dialog != nil {
		t.Fatal(d, f, end)
	}
	if _, err := p.observe("intercept", fields{"action": "block", "url": "http://localhost/*", "times": float64(1)}); err != nil {
		t.Fatal(err)
	}
	// A write error during the asynchronous reply clears the observation state.
	conn.Close()
	p.observeEvent("Fetch.requestPaused", json.RawMessage(`{"requestId":"y","request":{"url":"http://localhost/test","method":"GET"}}`))
	if p.conn != nil || len(p.obs.rules) != 0 {
		t.Fatal("failed send left interception active")
	}
}

// Opt-in smoke test using a fresh temporary profile and only a loopback site.
func TestObserveChrome(t *testing.T) {
	exe := os.Getenv("APLA_OBSERVE_CHROME")
	if exe == "" {
		t.Skip("set APLA_OBSERVE_CHROME for the isolated local Chrome test")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"name":"local-test","password":"never-show"}`))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><title>test</title><button style="position:absolute;left:0;top:0;width:100px;height:100px" onclick="console.warn('clicked')">test</button>`))
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	dir := t.TempDir()
	cmd := exec.CommandContext(ctx, exe, "--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--user-data-dir="+dir, "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { closeChrome(dir); cmd.Wait() }()
	p, err := connectPage(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer p.disconnect()
	observe := func(op string, args fields) string {
		t.Helper()
		r, err := p.observe(op, args)
		if err != nil {
			t.Fatal(op, err)
		}
		return r.Text
	}
	eval := func(expression string) string {
		t.Helper()
		var r struct {
			Result           struct{ Value string }
			ExceptionDetails any
		}
		if err := p.call("Runtime.evaluate", fields{"expression": expression, "awaitPromise": true, "returnByValue": true}, &r); err != nil || r.ExceptionDetails != nil {
			t.Fatal(err, r.ExceptionDetails)
		}
		return r.Result.Value
	}
	if err := p.call("Page.navigate", fields{"url": srv.URL}, nil); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); eval("document.title") != "test"; {
		if time.Now().After(until) {
			t.Fatal("local fixture not ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	observe("watch", fields{"action": "start"})
	for _, phase := range []string{"mousePressed", "mouseReleased"} {
		if err := p.call("Input.dispatchMouseEvent", fields{"type": phase, "x": 20, "y": 20, "button": "left", "clickCount": 1}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if s := observe("console", fields{}); !strings.Contains(s, "clicked") {
		t.Fatal(s)
	}
	if s := observe("watch", fields{"action": "stop"}); !strings.Contains(s, "click") {
		t.Fatal(s)
	}
	eval("history.pushState({},'', '/after-stop'); 'ok'")
	if s := observe("watch", fields{"action": "status"}); strings.Contains(s, "after-stop") {
		t.Fatal("recorded navigation after stop", s)
	}
	observe("dialog", fields{"accept": true, "text": "yes"})
	if v := eval("prompt('test')"); v != "yes" {
		t.Fatal(v)
	}
	if v := eval("String(confirm('test'))"); v != "false" {
		t.Fatal("one-shot dialog policy did not expire", v)
	}
	observe("intercept", fields{"action": "block", "url": srv.URL + "/blocked*", "method": "GET"})
	if s := eval("fetch('/blocked').then(r=>'unexpected',()=> 'denied')"); s != "denied" {
		t.Fatal(s)
	}
	if s := observe("network", fields{"failed": true}); !strings.Contains(s, "/blocked") {
		t.Fatal(s)
	}
	if s := observe("intercept", fields{"action": "remove", "id": p.obs.rules[0].ID}); s != "[]" {
		t.Fatal(s)
	}
	if s := eval("fetch('/blocked').then(r=>String(r.status))"); s != "200" {
		t.Fatal(s)
	}
	observe("intercept", fields{"action": "mock", "url": srv.URL + "/api*", "times": float64(1), "body": "mocked"})
	if s := eval("fetch('/api').then(r=>r.text())"); s != "mocked" {
		t.Fatal(s)
	}
	if s := eval("fetch('/api?private=never-show').then(r=>r.text())"); !strings.Contains(s, "local-test") {
		t.Fatal(s)
	}
	if s := observe("network", fields{"url": "/api"}); strings.Contains(s, "never-show") || !strings.Contains(s, "/api") {
		t.Fatal(s)
	}
	for i := len(p.obs.events) - 1; i >= 0; i-- {
		if r := p.obs.events[i].Request; r != nil && strings.HasSuffix(r.URL, "/api") {
			if s := observe("request", fields{"id": r.ID}); strings.Contains(s, "never-show") || !strings.Contains(s, "local-test") {
				t.Fatal(s)
			}
			return
		}
	}
	t.Fatal("local request not found")
}

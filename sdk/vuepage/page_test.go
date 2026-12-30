package vuepage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

const component = `export default {template: '<b>private component</b>'}`

func echo(_ context.Context, _ string, params json.RawMessage) (json.RawMessage, error) {
	return params, nil
}

func TestRegistration(t *testing.T) {
	for _, source := range []string{"", "   ", "\xff", strings.Repeat("x", maxBytes+1)} {
		if p, err := Open(source, nil, nil); err == nil {
			p.Close()
			t.Error("invalid source accepted")
		}
	}
	for _, methods := range [][]string{{""}, {" foo"}, {"foo", "foo"}, {"plugin.initialize"}, {"rpc.ping"}, {"apla.storage.get"}} {
		if p, err := Open(component, methods, echo); err == nil {
			p.Close()
			t.Errorf("accepted methods %q", methods)
		}
	}
	if p, err := Open(component, []string{"hello"}, nil); err == nil {
		p.Close()
		t.Error("accepted methods without a callback")
	}
}

func request(t *testing.T, method, endpoint, body string) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, endpoint, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if method == http.MethodPost {
		r.Header.Set("Origin", "http://"+r.URL.Host)
		r.Header.Set("Content-Type", "application/json; charset=UTF-8")
	}
	return r
}

func check(t *testing.T, req *http.Request, want int) string {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("%s got %d, want %d, read error %v", req.Method, resp.StatusCode, want, err)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Access-Control-Allow-Origin") != "" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("unsafe response headers")
	}
	if want >= 400 {
		var reply struct{ Error string }
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
			json.Unmarshal(body, &reply) != nil || reply.Error == "" || strings.Contains(string(body), "private component") {
			t.Fatalf("invalid error response: %.100s", body)
		}
	}
	if want == 200 && req.Method == http.MethodGet {
		policy := resp.Header.Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'none'", "connect-src 'self'", "frame-ancestors 'none'", "worker-src 'none'", "form-action 'none'"} {
			if !strings.Contains(policy, directive) {
				t.Errorf("CSP missing %q", directive)
			}
		}
	}
	return strings.TrimSpace(string(body))
}

func TestPrivateRoutes(t *testing.T) {
	p, err := Open(component, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open("export default {}", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	u, _ := url.Parse(p.URL())
	v, _ := url.Parse(q.URL())
	if u.Hostname() != "127.0.0.1" || u.Port() == v.Port() || u.Path == v.Path || len(u.Path) < 28 || !strings.HasSuffix(u.Path, "/") {
		t.Fatal("pages must have independent loopback origins and tokens")
	}
	for file, fragment := range map[string]string{"": `id="app"`, "app.js": "Vue.createApp", "vue.js": "vue v3.5.34", "page.js": component} {
		body := check(t, request(t, "GET", p.URL()+file, ""), 200)
		if !strings.Contains(body, fragment) || file == "vue.js" && !strings.Contains(body, "Permission is hereby granted") {
			t.Errorf("bad resource %s", file)
		}
	}
	for _, target := range []string{"/", "/page.js", v.Path + "page.js", u.Path + "../page.js", u.Path + "%70age.js", u.Path + "page.js?extra", u.Path + "page.go"} {
		check(t, request(t, "GET", "http://"+u.Host+target, ""), 404)
	}
	req := request(t, "GET", p.URL()+"page.js", "")
	req.Host = v.Host
	check(t, req, 404)
	req = request(t, "GET", p.URL()+"page.js", "")
	req.Header.Set("Origin", "http://"+v.Host)
	check(t, req, 403)
	req = request(t, "GET", p.URL(), "")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	check(t, req, 403)
	check(t, request(t, "POST", p.URL()+"page.js", ""), 405)
	check(t, request(t, "POST", p.URL()+"call", `{"method":"foo"}`), 403)
	p.Close()
	check(t, request(t, "GET", q.URL(), ""), 200)
}

func TestEditorBridgeScope(t *testing.T) {
	for _, methods := range [][]string{{"workspace.openEditor"}, {"workspace.editorBridge"}, {"workspace.editorBridge", "workspace.openEditor", "other"}} {
		p, err := Open(component, methods, echo)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		addr := p.EditorURL()
		if len(methods) == 1 {
			if addr != "" {
				t.Fatal("editor route requires both methods")
			}
			continue
		}
		if addr == "" || strings.HasPrefix(addr, p.URL()) {
			t.Fatal("expected independent capability")
		}
		body := `{"method":"workspace.openEditor","params":{"path":"demo"}}`
		check(t, request(t, "POST", addr, body), 200)
		check(t, request(t, "GET", addr, ""), 403)
		check(t, request(t, "POST", addr+"/call", body), 404)
		for _, other := range []string{"other", "workspace.editorBridge"} {
			check(t, request(t, "POST", addr, strings.Replace(body, "workspace.openEditor", other, 1)), 403)
		}
	}
}

func TestBridge(t *testing.T) {
	methods := []string{"echo", "timeout", "invalid", "failure", "large"}
	p, err := Open(component, methods, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 10*time.Second {
			t.Error("missing call deadline")
		}
		switch method {
		case "timeout":
			return nil, context.DeadlineExceeded
		case "failure":
			return nil, errors.New("plugin error")
		case "invalid":
			return json.RawMessage("not JSON"), nil
		case "large":
			return json.RawMessage(strings.Repeat(" ", maxBytes) + "true"), nil
		case "echo":
			return params, nil
		default:
			t.Errorf("unexpected callback %q", method)
			return nil, errors.New("denied")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	methods[0] = "renamed"
	for _, tc := range []struct {
		body   string
		status int
		want   string
	}{
		{`{"method":"echo"}`, 200, `{"result":{}}`},
		{`{"method":"echo","params":[1,"A"]}`, 200, `{"result":[1,"A"]}`},
		{`{"method":"echo","params":{"id":9007199254740993}}`, 200, `{"result":{"id":9007199254740993}}`},
		{`{"method":"echo","params":null}`, 400, ""},
		{`{"method":"echo","params":42}`, 400, ""},
		{`{"method":"echo"}[]`, 400, ""},
		{`{"method":"renamed"}`, 403, ""},
		{`{"method":"timeout"}`, 504, ""},
		{`{"method":"invalid"}`, 502, ""},
		{`{"method":"failure"}`, 502, `{"error":"plugin error"}`},
		{`{"method":"large"}`, 502, ""},
		{strings.Repeat(" ", maxBytes) + `{"method":"echo"}`, 413, ""},
	} {
		if got := check(t, request(t, "POST", p.URL()+"call", tc.body), tc.status); tc.want != "" && got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	for _, origin := range []string{"", "null", "http://localhost", "http://127.0.0.1"} {
		r := request(t, "POST", p.URL()+"call", `{"method":"echo"}`)
		r.Header.Del("Origin")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		check(t, r, 403)
	}
	r := request(t, "POST", p.URL()+"call", `{"method":"echo"}`)
	r.Header.Add("Origin", "null")
	check(t, r, 403)
	r = request(t, "POST", p.URL()+"call", `{"method":"echo"}`)
	r.Header.Set("Content-Type", "text/plain")
	check(t, r, 415)
	r = request(t, "POST", p.URL()+"call", "")
	r.Method = "OPTIONS"
	check(t, r, 405)
}

func TestCallDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		h := &handler{
			host: "127.0.0.1", path: "/test/", allowed: map[string]bool{"slow": true}, slots: make(chan struct{}, 1),
			call: func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
				<-ctx.Done()
				<-release
				return nil, ctx.Err()
			},
		}
		r := httptest.NewRequest("POST", "/test/call", strings.NewReader(`{"method":"slow"}`))
		r.Host = h.host
		r.Header.Set("Origin", "http://"+h.host)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(w, r)
		if time.Since(start) != 10*time.Second || w.Code != 503 || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("timeout after %v: %d %s", time.Since(start), w.Code, w.Body)
		}
	})
}

func TestCloseCancelsAndNeverWaitsForCallbacks(t *testing.T) {
	started := make(chan struct{}, 8)
	canceled := make(chan struct{}, 8)
	release := make(chan struct{})
	defer close(release)
	p, err := Open(component, []string{"wait"}, func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		started <- struct{}{}
		<-ctx.Done()
		canceled <- struct{}{}
		<-release
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	post := func() *http.Request { return request(t, "POST", p.URL()+"call", `{"method":"wait"}`) }
	var clients sync.WaitGroup
	for range cap(started) {
		r := post()
		clients.Go(func() {
			if resp, err := http.DefaultClient.Do(r); err == nil {
				resp.Body.Close()
			}
		})
	}
	for range cap(started) {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("call did not start")
		}
	}
	check(t, post(), 429)
	closed := make(chan struct{})
	go func() {
		var closing sync.WaitGroup
		for range 16 {
			closing.Go(p.Close)
		}
		closing.Wait()
		clients.Wait()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close or HTTP clients waited for blocked callbacks")
	}
	for range cap(canceled) {
		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatal("call was not canceled")
		}
	}
	if resp, err := http.DefaultClient.Do(post()); err == nil {
		resp.Body.Close()
		t.Fatal("page still listening after Close")
	}
}

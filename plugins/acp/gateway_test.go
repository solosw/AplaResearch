package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func testGatewayConfig(client, upstream, base, model, key string) gatewayConfig {
	return gatewayConfig{Enabled: true, Chat: gatewayChoice{"one", model}, Providers: []gatewayProvider{{ID: "one", Name: "First", Client: client, Upstream: upstream, BaseURL: base, APIKey: key, Models: []gatewayModel{{ID: model}}}}}
}

func TestGatewayBodyLength(t *testing.T) {
	for _, tc := range []struct {
		length int64
		body   string
		valid  bool
	}{
		{4, "abcd", true}, {-1, "abcd", true}, {0, "", true},
		{3, "abcd", false}, {4, "abc", false}, {5, "abcde", false}, {-1, "abcde", false},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		r.ContentLength = tc.length
		body, err := readGatewayBody(httptest.NewRecorder(), r, 4)
		if (err == nil) != tc.valid || tc.valid && string(body) != tc.body {
			t.Fatalf("length %d, body %q: got %q, %v", tc.length, tc.body, body, err)
		}
	}
}

func BenchmarkGatewayPassThrough(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "{}")
	}))
	defer upstream.Close()
	cfg := testGatewayConfig("openai", "openai", upstream.URL, "selected", "")
	g := modelGateway{cfg: cfg.Providers[0], host: "localhost", key: "local"}
	body := `{"model":"selected","messages":[{"role":"user","content":"` + strings.Repeat("x", 2<<20) + `"}]}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := httptest.NewRequest("POST", "http://localhost/v1/chat/completions", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer local")
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK {
			b.Fatal(rec.Code)
		}
	}
}

func TestGatewaySettings(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace, other := t.TempDir(), t.TempDir()
	cfg := testGatewayConfig("anthropic", "openai", "https://example.invalid/prefix/v1/", "test", "test-secret")
	save := func(folder string, input gatewayConfig) (gatewayConfig, error) {
		data, _ := json.Marshal(input)
		view, err := gatewaySettings(folder, params{Folder: folder, Value: string(data)}, true)
		if err != nil {
			return gatewayConfig{}, err
		}
		encoded, _ := json.Marshal(view)
		if bytes.Contains(encoded, []byte("test-secret")) || bytes.Contains(encoded, []byte("apiKey")) {
			t.Fatal("key leaked in response")
		}
		return view.(gatewayConfig), nil
	}
	first, err := save(workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := save(workspace, cfg); err == nil {
		t.Fatal("stale write accepted")
	}
	saved, err := loadGateway()
	if err != nil || saved.Providers[0].APIKey != "test-secret" || saved.Providers[0].endpoint() != "https://example.invalid/prefix/v1/chat/completions" {
		t.Fatal("settings failed to persist", err)
	}
	if info, err := os.Stat(gatewayFile); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("unexpected file permissions")
	}
	if _, err = gatewaySettings(workspace, params{Folder: other}, false); err == nil {
		t.Fatal("accepted a request bound to another folder")
	}
	view, err := gatewaySettings(other, params{Folder: other}, false)
	if err != nil || !reflect.DeepEqual(first, view) || !first.Providers[0].HasKey {
		t.Fatal("second workspace lacks shared settings", err)
	}
	first.Providers[0].BaseURL = "https://other.invalid"
	if _, err := save(workspace, first); err == nil {
		t.Fatal("saved credential moved to a different upstream")
	}
	first.Providers[0].BaseURL = saved.Providers[0].BaseURL
	first.Providers = append(first.Providers, gatewayProvider{ID: "two", Name: "Second", BaseURL: "https://other.invalid", Client: "openai", Upstream: "openai", APIKey: "test-secret-2", Models: []gatewayModel{{ID: "test"}, {ID: "embed", ServiceOnly: true}}})
	first.Providers[0], first.Providers[1] = first.Providers[1], first.Providers[0]
	first.Embedding = gatewayChoice{"two", "embed"}
	next, err := save(workspace, first)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := loadGateway()
	if err != nil || loaded.Providers[0].APIKey != "test-secret-2" || loaded.Providers[1].APIKey != "test-secret" || next.Revision == first.Revision {
		t.Fatal("key or revision mismatch after reorder", err)
	}
	if _, err := save(other, view.(gatewayConfig)); !errors.Is(err, staleGateway) {
		t.Fatal("stale second window accepted", err)
	}
	next.Enabled = false
	next.Providers[1].ClearKey = true
	if _, err := save(other, next); err != nil {
		t.Fatal(err)
	}
	if current, err := loadGateway(); err != nil || current.Enabled || current.Providers[1].APIKey != "" || current.Providers[0].APIKey != "test-secret-2" {
		t.Fatal("failed to clear one key and disable", err)
	}
	cmd := exec.Command(defaultAgent.Command, defaultAgent.Args...)
	if g, err := startGateway(cmd); err != nil || g != nil || !slices.Equal(cmd.Args[1:], defaultAgent.Args) {
		t.Fatal("disabled gateway changed SolCode startup", err)
	}
	provider := saved.Providers[0]
	for _, bad := range []string{"http://example.invalid:0", "http://example.invalid:65536", "http://u:p@example.invalid", "https://u:p@example.invalid", "https://example.invalid?q=s", "https://example.invalid/path#x", "https://example.invalid/v1/messages", "https://example.invalid/../path", "ftp://example.invalid", "file:///tmp/test"} {
		provider.BaseURL = bad
		if provider.validate() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for base, want := range map[string]string{
		"http://[::1]:11434":                              "http://[::1]:11434/v1/chat/completions",
		"http://[2001:db8::1]:8080/v1":                    "http://[2001:db8::1]:8080/v1/chat/completions",
		"http://192.168.1.20:11434":                       "http://192.168.1.20:11434/v1/chat/completions",
		"http://example.invalid/prefix/v1":                "http://example.invalid/prefix/v1/chat/completions",
		"http://models:8000/v1/chat/completions":          "http://models:8000/v1/chat/completions",
		"https://example.invalid/openai/chat/completions": "https://example.invalid/openai/chat/completions",
	} {
		provider.BaseURL = base
		if provider.validate() != nil || provider.endpoint() != want {
			t.Error(base)
		}
	}
	if !solCodeACP(defaultAgent) || !solCodeACP(profile{Command: "solcode.exe", Args: []string{"acp"}}) || solCodeACP(profile{Command: "other", Args: []string{"--acp"}}) {
		t.Fatal("wrong agent matched")
	}
}

func TestGatewayMigrationAndDiscovery(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/v1/models" || r.Header.Get("Authorization") != "Bearer old-key" {
			t.Error("wrong list route or key")
		}
		io.WriteString(w, `{"data":[{"id":"alpha"},{"id":"beta"}]}`)
	}))
	defer upstream.Close()
	old := `{"enabled":true,"baseURL":"` + upstream.URL + `/prefix/v1/chat/completions","client":"anthropic","upstream":"openai","model":"alpha","apiKey":"old-key","revision":"previous"}`
	if err := writePrivate(gatewayFile, []byte(old)); err != nil {
		t.Fatal(err)
	}
	c := &chat{workspace: workspace}
	view, err := c.call(t.Context(), "chat.gateway", params{Folder: workspace})
	if err != nil {
		t.Fatal(err)
	}
	cfg := view.(gatewayConfig)
	p := cfg.Providers[0]
	if !p.HasKey || p.APIKey != "" || cfg.Chat != (gatewayChoice{p.ID, "alpha"}) {
		t.Fatal("single-provider upgrade failed")
	}
	discover := func() (any, error) {
		data, _ := json.Marshal(map[string]any{"provider": p, "revision": cfg.Revision})
		return c.call(t.Context(), "chat.gatewayModels", params{Folder: workspace, Value: string(data)})
	}
	result, err := discover()
	if err != nil || !reflect.DeepEqual(result, map[string]any{"models": []string{"alpha", "beta"}}) {
		t.Fatal("model list failed", err)
	}
	p.BaseURL = "https://changed.invalid"
	if _, err = discover(); err == nil || !strings.Contains(err.Error(), "上游地址") {
		t.Fatal("discovery moved old key to new URL", err)
	}
	disk, err := os.ReadFile(gatewayFile)
	if err != nil || string(disk) != old {
		t.Fatal("model discovery modified settings")
	}
	data, _ := json.Marshal(cfg)
	if _, err = c.call(t.Context(), "chat.saveGateway", params{Folder: workspace, Value: string(data)}); err != nil {
		t.Fatal(err)
	}
	migrated, err := loadGateway()
	if err != nil || migrated.Providers[0].APIKey != "old-key" {
		t.Fatal("migration lost credentials", err)
	}
	cfg.Providers[0].Models[0].ServiceOnly = true
	if cfg.validate() == nil {
		t.Fatal("service-only default accepted")
	}
	cfg.Providers[0].Models[0].ServiceOnly = false
	cfg.Embedding = gatewayChoice{p.ID, "missing"}
	if cfg.validate() == nil {
		t.Fatal("missing assignment accepted")
	}
}

func TestGatewayServiceRouting(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-key" || !strings.HasPrefix(r.URL.Path, "/service/v1/") {
			t.Error("wrong service route or key")
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	cfg := testGatewayConfig("openai", "openai", upstream.URL, "text", "chat-key")
	p := gatewayProvider{ID: "s", Name: "Services", BaseURL: upstream.URL + "/service", Client: "openai", Upstream: "openai", APIKey: "service-key"}
	paths := map[string]string{"/v1/systemone": "jev-model", "/v1/embeddings": "embed", "/v1/images/generations": "image", "/aux/v1/chat/completions": "fast"}
	for _, id := range paths {
		p.Models = append(p.Models, gatewayModel{ID: id, ServiceOnly: true})
	}
	cfg.Providers = append(cfg.Providers, p)
	cfg.Jev = gatewayChoice{"s", "jev-model"}
	cfg.Embedding = gatewayChoice{"s", "embed"}
	cfg.Image = gatewayChoice{"s", "image"}
	cfg.Fast = gatewayChoice{"s", "fast"}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	settings := cfg.solCodeSettings(mux, "localhost", "private")
	raw, _ := json.Marshal(settings)
	if bytes.Contains(raw, []byte("service-key")) || bytes.Contains(raw, []byte("chat-key")) || bytes.Contains(raw, []byte(upstream.URL)) {
		t.Fatal("upstream data leaked to SolCode")
	}
	for path, model := range paths {
		for _, key := range []string{"bad", "private"} {
			req := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(`{"model":"`+model+`"}`))
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if key == "bad" && rec.Code != 401 || key == "private" && rec.Code != 200 {
				t.Errorf("%s got %d", path, rec.Code)
			}
		}
	}
}

func TestGatewayIsolation(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	const host = "models.example.invalid:8080"
	const payload = `{ "model": "x", "messages": [], "custom": 1 }`
	const answer = "data: {\"custom\":true}\n\ndata: [DONE]\n\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.Header.Get("Authorization") != "Bearer private-upstream" {
			t.Error("wrong upstream host or key")
		}
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"x"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Api-Key") != "" || string(body) != payload {
			t.Error("request was not passed through safely")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, answer)
	}))
	defer upstream.Close()
	cmd := exec.Command("solcode", "--acp")
	if s, err := startGateway(cmd); err != nil || s != nil || len(cmd.Args) != 2 || len(cmd.Env) > 0 {
		t.Fatal("an unconfigured gateway must leave SolCode startup unchanged", err)
	}
	// Exercise a non-loopback HTTP origin without external DNS or network access.
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != host {
			return nil, errors.New("unexpected gateway destination")
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}}
	previous := gatewayClient.Transport
	gatewayClient.Transport = transport
	t.Cleanup(func() {
		transport.CloseIdleConnections()
		gatewayClient.Transport = previous
	})
	cfg := testGatewayConfig("openai", "openai", "http://"+host, "x", "private-upstream")
	discovery, _ := json.Marshal(map[string]any{"provider": cfg.Providers[0]})
	if result, err := gatewayModels(t.Context(), workspace, params{Value: string(discovery)}); err != nil || !reflect.DeepEqual(result, map[string]any{"models": []string{"x"}}) {
		t.Fatal("HTTP model discovery failed", err)
	}
	raw, _ := json.Marshal(cfg)
	if _, err := gatewaySettings(workspace, params{Value: string(raw)}, true); err != nil {
		t.Fatal(err)
	}
	start := func() (*runningGateway, string, string) {
		cmd := exec.Command("solcode", "acp")
		cmd.Dir = t.TempDir()
		s, err := startGateway(cmd)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		var launch struct {
			Providers []struct {
				BaseURL string `json:"base_url"`
				APIKey  string `json:"api_key"`
			}
		}
		data, err := os.ReadFile(cmd.Args[slices.Index(cmd.Args, "--config")+1])
		if err != nil || json.Unmarshal(data, &launch) != nil || len(launch.Providers) != 1 || bytes.Contains(data, []byte(cfg.Providers[0].APIKey)) {
			t.Fatal("unsafe launch file", err)
		}
		addr, key := launch.Providers[0].BaseURL, launch.Providers[0].APIKey
		if len(key) < 20 || !strings.HasPrefix(addr, "http://127.0.0.1:") || !slices.Contains(cmd.Args, "--standalone") || cmd.Args[len(cmd.Args)-1] != "acp" || strings.Contains(strings.Join(cmd.Args, " "), key) || strings.Contains(strings.Join(append(cmd.Env, cmd.Args...), " "), cfg.Providers[0].APIKey) {
			t.Fatal("unsafe launch configuration")
		}
		return s, addr + "/v1/chat/completions", key
	}
	s, first, a := start()
	_, second, b := start()
	if a == b || first == second {
		t.Fatal("shared session")
	}
	call := func(addr, key string, want int) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), "POST", addr, strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Cookie", "do-not-forward")
		req.Header.Set("X-Api-Key", "private")
		resp, err := http.DefaultClient.Do(req)
		if want == 0 && err != nil {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want || want == 200 && string(data) != answer {
			t.Fatal("unexpected gateway response", resp.StatusCode, err)
		}
	}
	call(first, b, 401)
	call(second, a, 401)
	call(second+"/other", b, 404)
	call(first, a, 200)
	s.Close()
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatal("launch file left after close")
	}
	call(first, a, 0)
	call(second, b, 200)
	t.Chdir(t.TempDir())
	if isolated, err := loadGateway(); err != nil || !isolated.Enabled || len(isolated.Providers) != 0 {
		t.Fatal("another core inherited the gateway settings", err)
	}
}

func TestGatewayUpstreamSafety(t *testing.T) {
	for _, mode := range []string{"redirect", "failure", "cancel", "json"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{})
			stopped := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/messages" {
					t.Error("unexpected redirect")
					return
				}
				data, _ := io.ReadAll(r.Body)
				if !bytes.Contains(data, []byte("hello")) || r.Header.Get("X-Api-Key") != "test-secret" || r.Header.Get("Authorization") != "" {
					t.Error("incorrect upstream request")
				}
				switch mode {
				case "redirect":
					http.Redirect(w, r, "/secret", 307)
				case "failure":
					http.Error(w, "test-secret", 429)
				case "cancel":
					close(started)
					select {
					case <-r.Context().Done():
						close(stopped)
					case <-time.After(4 * time.Second):
						t.Error("upstream not cancelled")
					}
				case "json":
					io.WriteString(w, `{"id":"msg","model":"m","content":[{"type":"text","text":"world"}],"stop_reason":"end_turn"}`)
				}
			}))
			defer upstream.Close()
			g := modelGateway{testGatewayConfig("openai", "anthropic", upstream.URL, "m", "test-secret").Providers[0], "localhost", "client"}
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, "POST", "http://localhost/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hello"}]}`))
			req.Header.Set("Authorization", "Bearer client")
			rec := httptest.NewRecorder()
			if mode == "cancel" {
				go func() {
					select {
					case <-started:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			g.ServeHTTP(rec, req)
			if mode == "cancel" {
				select {
				case <-stopped:
				case <-time.After(2 * time.Second):
					t.Fatal("upstream still active")
				}
				return
			}
			expected := map[string]int{"redirect": 502, "failure": 429, "json": 200}
			if rec.Code != expected[mode] || strings.Contains(rec.Body.String(), "test-secret") || mode == "json" && !strings.Contains(rec.Body.String(), "world") {
				t.Fatal("unexpected upstream response", rec.Code)
			}
		})
	}
}

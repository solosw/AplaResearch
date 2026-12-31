package main

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/solosw/AplaResearch/plugins/acp/gatewaywire"
)

func solCodeACP(p profile) bool {
	name := strings.ToLower(filepath.Base(p.Command))
	return (name == "solcode" || name == "solcode.exe") && (slices.Contains(p.Args, "--acp") || slices.Contains(p.Args, "-acp") || slices.Contains(p.Args, "acp"))
}

type runningGateway struct {
	server *http.Server
	path   string
}

func (g *runningGateway) Close() {
	g.server.Close()
	os.Remove(g.path)
}

// CLI provider overrides discard SolCode's entire model catalog. Give each
// standalone ACP process a private catalog with only loopback credentials.
func startGateway(cmd *exec.Cmd) (*runningGateway, error) {
	cfg, err := loadGateway()
	if err != nil || !cfg.Enabled || len(cfg.Providers) == 0 {
		return nil, err
	}
	args := cmd.Args[1:]
	for _, arg := range args {
		flag, _, _ := strings.Cut(arg, "=")
		switch strings.TrimLeft(flag, "-") {
		case "api-key", "base-url", "api-format", "model", "standalone", "config":
			if strings.HasPrefix(flag, "-") {
				return nil, errors.New("请从 SolCode 启动参数中移除 config、模型、上游和 standalone 参数，或关闭模型网关")
			}
		}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("无法在当前内核启动本机模型网关")
	}
	host, key := listener.Addr().String(), rand.Text()
	mux := http.NewServeMux()
	settings := cfg.solCodeSettings(mux, host, key)
	file, err := os.CreateTemp(".", ".solcode-*.json")
	if err != nil {
		listener.Close()
		return nil, err
	}
	path, err := filepath.Abs(file.Name())
	if err == nil {
		err = json.NewEncoder(file).Encode(settings)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		listener.Close()
		os.Remove(file.Name())
		return nil, err
	}
	cmd.Args = append([]string{cmd.Args[0], "--standalone", "--config", path}, args...)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10}
	go server.Serve(listener)
	return &runningGateway{server, path}, nil
}

func (cfg gatewayConfig) solCodeSettings(mux *http.ServeMux, host, key string) map[string]any {
	origin := "http://" + host
	var providers []map[string]any
	settings := map[string]any{"model": cfg.Chat.Model}
	index := map[string]gatewayProvider{}
	for _, p := range cfg.Providers {
		index[p.ID] = p
		var models []map[string]any
		for _, m := range p.Models {
			if m.ServiceOnly {
				continue
			}
			ref := gatewayChoice{p.ID, m.ID}
			models = append(models, map[string]any{"name": m.ID, "id": m.ID, "default": ref == cfg.Chat, "fast": ref == cfg.Fast})
		}
		if len(models) == 0 {
			continue
		}
		if p.ID == cfg.Chat.Provider {
			settings["provider"] = p.Name
		}
		prefix := "/p/" + p.ID
		mux.Handle(prefix+"/", http.StripPrefix(prefix, &modelGateway{p, host, key}))
		providers = append(providers, map[string]any{"name": p.Name, "api_format": p.Client, "base_url": origin + prefix, "api_key": key, "models": models})
	}
	settings["providers"] = providers
	service := func(ref gatewayChoice, suffixes ...string) map[string]any {
		if ref.Provider == "" {
			return map[string]any{"enabled": false}
		}
		p := index[ref.Provider]
		for _, suffix := range suffixes {
			mux.HandleFunc("/v1"+suffix, func(w http.ResponseWriter, r *http.Request) {
				if !authorizeGateway(w, r, host, key, false) {
					return
				}
				serveGatewayService(w, r, p, ref.Model, suffix)
			})
		}
		return map[string]any{"enabled": true, "base_url": origin + "/v1", "api_key": key, "model": ref.Model}
	}
	jev := service(cfg.Jev, "/systemone")
	jev["routing"] = cfg.Jev.Provider != ""
	settings["jev"] = jev
	settings["image"] = service(cfg.Image, "/images/generations", "/images/edits")
	// Otherwise SolCode can send the transcript to an automatically selected
	// provider after the user switches the main chat to a different one.
	memory := map[string]any{"embedding": service(cfg.Embedding, "/embeddings"), "organizer": map[string]any{"enabled": false}}
	if cfg.Fast.Provider != "" {
		p := index[cfg.Fast.Provider]
		p.Models = []gatewayModel{{ID: cfg.Fast.Model}}
		mux.Handle("/aux/", http.StripPrefix("/aux", &modelGateway{p, host, key}))
		memory["organizer"] = map[string]any{"enabled": true, "runtime": "api", "base_url": origin + "/aux", "api_key": key, "api_format": p.Client, "model": cfg.Fast.Model}
	}
	settings["memory"] = memory
	return settings
}

type modelGateway struct {
	cfg       gatewayProvider
	host, key string
}

var gatewayClient = &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type gatewayStream struct{ http.ResponseWriter }

func (s gatewayStream) Write(p []byte) (int, error) {
	n, err := s.ResponseWriter.Write(p)
	if err == nil {
		err = http.NewResponseController(s.ResponseWriter).Flush()
	}
	return n, err
}

func authorizeGateway(w http.ResponseWriter, r *http.Request, host, key string, anthropic bool) bool {
	if r.Host != host || r.Method != "POST" || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return false
	}
	auth := r.Header.Get("Authorization")
	want := "Bearer " + key
	if anthropic {
		auth = r.Header.Get("X-Api-Key")
		want = key
	}
	if subtle.ConstantTimeCompare([]byte(auth), []byte(want)) != 1 {
		http.Error(w, "网关认证失败", 401)
		return false
	}
	return true
}

func (g *modelGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cfg := g.cfg
	if r.URL.Path != "/v1"+gatewayPaths[cfg.Client] {
		http.NotFound(w, r)
		return
	}
	if !authorizeGateway(w, r, g.host, g.key, cfg.Client == "anthropic") {
		return
	}
	body, err := readGatewayBody(w, r, 16<<20)
	if err != nil {
		http.Error(w, "模型请求读取失败或超过 16 MiB", 413)
		return
	}
	model := gatewayJSONModel(body)
	if model == "" || !slices.ContainsFunc(cfg.Models, func(m gatewayModel) bool { return !m.ServiceOnly && m.ID == model }) {
		http.Error(w, "未选择该聊天模型或请求无效", 400)
		return
	}
	convert := cfg.Client != cfg.Upstream
	if convert {
		body, err = gatewaywire.Request(cfg.Client, cfg.Upstream, body)
		if err != nil {
			http.Error(w, "无法转换模型请求，请检查协议或选择直通模式", 400)
			return
		}
	}
	req, err := http.NewRequestWithContext(r.Context(), "POST", cfg.endpoint(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "网关上游地址无效", 502)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", r.Header.Get("Accept"))
	if cfg.Upstream == "anthropic" {
		version := "2023-06-01"
		if !convert {
			if v := r.Header.Get("Anthropic-Version"); v != "" {
				version = v
			}
			if v := r.Header.Get("Anthropic-Beta"); v != "" {
				req.Header.Set("Anthropic-Beta", v)
			}
		}
		req.Header.Set("Anthropic-Version", version)
		if cfg.APIKey != "" {
			req.Header.Set("X-Api-Key", cfg.APIKey)
		}
	} else if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	resp, err := gatewayClient.Do(req)
	if err != nil {
		http.Error(w, "模型网关无法连接上游", 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = 502
		}
		http.Error(w, "上游模型服务请求失败 · "+http.StatusText(status), status)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	contentType := resp.Header.Get("Content-Type")
	if strings.HasPrefix(strings.ToLower(contentType), "text/event-stream") {
		w.Header().Set("Content-Type", "text/event-stream")
		dst := gatewayStream{w}
		if convert {
			err = gatewaywire.Stream(cfg.Upstream, cfg.Client, resp.Body, dst)
		} else {
			_, err = io.Copy(dst, resp.Body)
		}
		// Never report a truncated stream as a completed model reply.
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if !convert {
		w.WriteHeader(resp.StatusCode)
		if _, err = io.Copy(w, resp.Body); err != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err == nil {
		body, err = gatewaywire.Response(cfg.Upstream, cfg.Client, body)
	}
	if err != nil {
		http.Error(w, "无法转换上游模型响应", 502)
		return
	}
	w.WriteHeader(resp.StatusCode)
	w.Write(body)
}

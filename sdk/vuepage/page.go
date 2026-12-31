// Package vuepage binds a plugin's Vue component or HTML page to an RPC bridge.
// Browser pages have a private loopback URL. Do not log or persist it.
package vuepage

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Vue's global build compiles templates using new Function. Inline scripts,
// external dependencies, workers and framing remain disabled.
const policy = "default-src 'none'; script-src 'self' 'unsafe-eval'; connect-src 'self'; " +
	"style-src 'unsafe-inline'; font-src 'self'; img-src data:; worker-src 'none'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'none'; sandbox allow-scripts allow-same-origin"

const maxBytes = 1 << 20

var (
	//go:embed index.html
	index string
	//go:embed app.js
	app string
	//go:embed mount.js
	mount string
	// Vue 3.5.34, MIT. Serve the copyright and permission notice with the code.
	//go:embed vue.LICENSE
	license string
	//go:embed vue.global.prod.js
	vue string
)

// Page owns a bridge and, for browser pages, a private listener until Close.
type Page struct {
	url, editorURL string
	theme          *themeFeed
	drag           *dragFeed
	leases         *pageLeases
	native         *handler
	close          func()
}

// URL returns the private browser URL, or an empty string for a native page.
func (p *Page) URL() string { return p.url }

// EditorURL grants only workspace.openEditor for a local child window.
// Never log or persist it, or share the full page URL with a child.
func (p *Page) EditorURL() string { return p.editorURL }

// Close cancels requests and stops serving without waiting for callbacks.
// It may be called repeatedly, concurrently, or from a callback.
func (p *Page) Close() { p.close() }

// Validate checks a registration without opening a listener for inactive tabs.
func Validate(source string, methods []string) error {
	if len(source) > maxBytes || !utf8.ValidString(source) || strings.TrimSpace(source) == "" {
		return errors.New("页面代码必须是 1 MiB 以内的非空 UTF-8 文本")
	}
	return ValidateMethods(methods)
}

// ValidateMethods checks an RPC allowlist without loading page assets.
func ValidateMethods(methods []string) error {
	allowed := make(map[string]bool, len(methods))
	for _, method := range methods {
		if method == "" || strings.TrimSpace(method) != method || !utf8.ValidString(method) || allowed[method] ||
			method == "plugin.initialize" || strings.HasPrefix(method, "apla.") || strings.HasPrefix(method, "rpc.") {
			return errors.New("页面调用方法无效、重复或属于保留方法")
		}
		allowed[method] = true
	}
	return nil
}

// Open mounts a UTF-8 ES module default-exporting a Vue component. Vue and
// apla.call(method, params) are globals. Only listed plugin methods can be
// invoked. Params are an object (default {}) or array. The source, request and
// result are each limited to 1 MiB. The callback must honor context cancellation
// and its 10-second deadline. It can run concurrently for up to eight requests.
func Open(source string, methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (*Page, error) {
	if err := Validate(source, methods); err != nil {
		return nil, err
	}
	return openPage(source, methods, call, nil)
}

func newBridge(methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (*handler, context.CancelFunc, error) {
	if len(methods) > 0 && call == nil {
		return nil, nil, errors.New("页面未提供插件调用接口")
	}
	allowed := make(map[string]bool, len(methods))
	for _, method := range methods {
		allowed[method] = true
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &handler{
		allowed: allowed, call: call, slots: make(chan struct{}, 8),
		theme:  themeFeed{current: defaultTheme, changed: make(chan struct{})},
		leases: pageLeases{ctx: ctx, active: make(map[string]context.CancelFunc)},
	}, cancel, nil
}

func openPage(source string, methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error), html *htmlPage) (*Page, error) {
	h, cancel, err := newBridge(methods, call)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		cancel()
		return nil, err
	}
	h.host, h.path = listener.Addr().String(), "/"+rand.Text()+"/"
	h.drag.key = rand.Text()
	h.source, h.html = source, html
	var editorURL string
	if h.allowed["workspace.openEditor"] && h.allowed["workspace.editorBridge"] {
		h.editorPath = "/editor-" + rand.Text()
		editorURL = "http://" + h.host + h.editorPath
	}
	srv := &http.Server{
		Handler: h, BaseContext: func(net.Listener) context.Context { return h.leases.ctx },
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	go srv.Serve(listener)
	return &Page{
		url:       "http://" + h.host + h.path,
		editorURL: editorURL,
		theme:     &h.theme,
		drag:      &h.drag,
		leases:    &h.leases,
		close: sync.OnceFunc(func() {
			cancel()
			h.drag.disconnect(nil)
			listener.Close()
			go srv.Close()
		}),
	}, nil
}

type handler struct {
	host, path, source, editorPath string
	html                           *htmlPage
	allowed                        map[string]bool
	call                           func(context.Context, string, json.RawMessage) (json.RawMessage, error)
	slots                          chan struct{}
	theme                          themeFeed
	drag                           dragFeed
	leases                         pageLeases
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headers := w.Header()
	headers.Set("Cache-Control", "no-store")
	headers.Set("Content-Security-Policy", policy)
	headers.Set("Referrer-Policy", "same-origin")
	headers.Set("X-Content-Type-Options", "nosniff")
	headers.Set("Cross-Origin-Resource-Policy", "same-origin")
	headers.Set("Cross-Origin-Opener-Policy", "same-origin")
	headers.Set("X-DNS-Prefetch-Control", "off")
	headers.Set("Content-Type", "application/json; charset=utf-8")

	// Match only the private page prefix or its exact editor-only endpoint.
	// Never clean, decode or redirect either path.
	file, ok := strings.CutPrefix(r.RequestURI, h.path)
	if h.editorPath != "" && r.RequestURI == h.editorPath {
		file, ok = "call", true
	}
	if !ok || r.Host != h.host || r.Context().Err() != nil {
		fail(w, http.StatusNotFound, "页面不存在")
		return
	}
	origins := r.Header.Values("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	validOrigin := len(origins) == 1 && origins[0] == "http://"+h.host
	rpc := file == "call" || file == "lease"
	if (len(origins) != 0 || rpc) && !validOrigin ||
		site != "" && site != "none" && site != "same-origin" {
		fail(w, http.StatusForbidden, "页面来源无效")
		return
	}
	if rpc {
		// Bound the browser's wait even if the plugin is slow to acknowledge
		// cancellation. Its slot stays occupied until the callback returns.
		http.TimeoutHandler(http.HandlerFunc(h.invoke), 10*time.Second, `{"error":"插件调用超时"}`).ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet {
		fail(w, http.StatusMethodNotAllowed, "仅允许 GET 请求")
		return
	}
	switch file {
	case "theme":
		h.theme.stream(w, r, nil)
		return
	case "theme-" + h.drag.key:
		events := h.drag.connect(r.Context())
		defer h.drag.disconnect(events)
		h.theme.stream(w, r, events)
		return
	}
	if h.html != nil {
		h.serveHTML(w, r, file)
		return
	}
	headers.Set("Content-Type", "text/javascript; charset=utf-8")
	switch file {
	case "", "embed-" + h.drag.key:
		headers.Set("Content-Type", "text/html; charset=utf-8")
		theme, _ := h.theme.snapshot()
		region := h.drag.regionName()
		io.WriteString(w, strings.NewReplacer("$themeKind", theme.kind, "$themeCSS", theme.css, "$dragRegion", region).Replace(index))
	case "vue.js":
		io.WriteString(w, "/*\n"+license+"*/\n")
		io.WriteString(w, vue)
	case "app.js":
		io.WriteString(w, app+mount)
	case "page.js":
		io.WriteString(w, h.source)
	default:
		if font, ok := bundledFonts[file]; ok {
			headers.Set("Content-Type", "font/ttf")
			w.Write(font)
			return
		}
		fail(w, http.StatusNotFound, "资源不存在")
	}
}

func (h *handler) invoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, http.StatusMethodNotAllowed, "仅允许 POST 请求")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "请求类型必须为 application/json")
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		fail(w, http.StatusTooManyRequests, "页面并发调用过多")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		fail(w, http.StatusRequestEntityTooLarge, "请求超过 1 MiB")
		return
	}
	if r.RequestURI == h.path+"lease" {
		if err != nil || len(body) > 8192 || !utf8.Valid(body) {
			fail(w, http.StatusBadRequest, "无效的保活请求")
			return
		}
		h.lease(w, body)
		return
	}
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err != nil || !utf8.Valid(body) || json.Unmarshal(body, &req) != nil || req.Method == "" {
		fail(w, http.StatusBadRequest, "无效的页面请求")
		return
	}
	if !h.allowed[req.Method] || r.RequestURI == h.editorPath && req.Method != "workspace.openEditor" {
		fail(w, http.StatusForbidden, "页面未注册此方法")
		return
	}
	if req.Params == nil {
		req.Params = json.RawMessage("{}")
	} else if req.Params[0] != '{' && req.Params[0] != '[' {
		fail(w, http.StatusBadRequest, "参数必须为对象或数组")
		return
	}
	if r.Context().Err() != nil {
		return
	}
	result, err := h.call(r.Context(), req.Method, req.Params)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		fail(w, http.StatusGatewayTimeout, "插件调用超时")
	case err != nil:
		fail(w, http.StatusBadGateway, err.Error())
	case !validResult(result):
		fail(w, http.StatusBadGateway, errResult.Error())
	default:
		json.NewEncoder(w).Encode(map[string]json.RawMessage{"result": result})
	}
}

var errResult = errors.New("插件返回的 JSON 无效或超过 1 MiB")

func validResult(result json.RawMessage) bool {
	return len(result) <= maxBytes && utf8.Valid(result) && json.Valid(result)
}

func fail(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

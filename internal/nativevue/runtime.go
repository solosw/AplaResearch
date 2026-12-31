package nativevue

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"image"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

//go:embed runtime.js
var adapter string

// Programs contain bytecode only. Each page has a private VM and globals.
var programs = sync.OnceValues(func() (*goja.Program, *goja.Program) {
	return goja.MustCompile("vue.js", vuepage.VueSource(), false), goja.MustCompile("native.js", adapter, true)
})

type Frame struct {
	session string
	Tree    *Node
	CSS     string
	Err     error
}
type Engine struct {
	ctx       context.Context
	cancel    context.CancelFunc
	wake      func()
	latest    atomic.Pointer[Frame]
	clipboard atomic.Pointer[string]
	events    chan Event
	sizes     chan image.Point
	visible   chan bool
	done      chan struct{}
}

func Start(parent context.Context, page *vuepage.Page, source string, wake func()) *Engine {
	e := newEngine(parent, wake)
	go e.run(page, source)
	return e
}
func newEngine(parent context.Context, wake func()) *Engine {
	ctx, cancel := context.WithCancel(parent)
	return &Engine{ctx: ctx, cancel: cancel, wake: wake, events: make(chan Event, 128), sizes: make(chan image.Point, 1), visible: make(chan bool, 1), done: make(chan struct{})}
}
func (e *Engine) Frame() *Frame          { return e.latest.Load() }
func (e *Engine) TakeClipboard() *string { return e.clipboard.Swap(nil) }
func (e *Engine) Close()                 { e.cancel() }
func (e *Engine) Send(ev Event)          { e.SendFrame(e.Frame(), ev) }

// Bind events to the displayed session even if the worker has already restarted.
func (e *Engine) SendFrame(frame *Frame, ev Event) {
	if frame != nil {
		ev.session = frame.session
	}
	select {
	case e.events <- ev:
	case <-e.ctx.Done():
	default:
		e.fail(errors.New("输入过快，请重新打开页面"))
	}
}
func (e *Engine) Resize(size image.Point) {
	select {
	case <-e.sizes:
	default:
	}
	select {
	case e.sizes <- size:
	default:
	}
}
func (e *Engine) Visible(visible bool) {
	select {
	case <-e.visible:
	default:
	}
	select {
	case e.visible <- visible:
	default:
	}
}
func (e *Engine) fail(err error) { e.cancel(); e.latest.Store(&Frame{Err: err}); e.wake() }

type task func() error
type worker struct {
	*Engine
	vm            *goja.Runtime
	page          *vuepage.Page
	hooks         *goja.Object
	queue         chan task
	pending       int
	nextID        int
	timers        map[int]*time.Timer
	theme         <-chan struct{}
	themeCSS      string
	drag          <-chan []byte
	disconnect    func()
	width, height int
	stylesheet    *cssSheet
	pageCSS       string
	canCopy       bool
}

func (e *Engine) run(p *vuepage.Page, source string) {
	defer close(e.done)
	defer p.Close()
	defer e.cancel()
	defer func() {
		if recover() != nil {
			e.fail(errors.New("原生 Vue 页面执行异常"))
		}
	}()
	w := &worker{Engine: e, vm: goja.New(), page: p, queue: make(chan task, 64), timers: map[int]*time.Timer{}, width: 800, height: 600}
	w.vm.SetMaxCallStackSize(1024)
	defer func() {
		for _, t := range w.timers {
			t.Stop()
		}
		if w.disconnect != nil {
			w.disconnect()
		}
	}()
	stop := context.AfterFunc(e.ctx, func() { w.vm.Interrupt("page closed") })
	defer stop()
	next := func() error { return w.mount(source) }
	for {
		// Never execute plugin JavaScript on the Gio window thread. A timeout
		// retires this VM rather than resuming it with a partially applied patch.
		budget := time.AfterFunc(4*time.Second, func() { w.vm.Interrupt("JS execution timeout") })
		err := next()
		if err == nil {
			err = w.flush()
		}
		// A JavaScript exception can retain its VM and execute custom toString.
		// Resolve it here, while the execution budget still applies.
		if err != nil && e.ctx.Err() == nil {
			err = errors.New(err.Error())
		}
		if !budget.Stop() && err == nil {
			err = errors.New("页面执行超时")
		}
		if e.ctx.Err() != nil {
			return
		}
		if err != nil {
			e.fail(err)
			return
		}
		select {
		case <-e.ctx.Done():
			return
		case next = <-w.queue:
		case ev := <-e.events:
			next = func() error {
				// Only the immediate user click can write once. Synthetic DOM events
				// and callbacks scheduled by JavaScript cannot mint this permission.
				w.canCopy = ev.Type == "click"
				err := w.call("event", ev)
				w.canCopy = false
				return err
			}
		case pt := <-e.sizes:
			w.width, w.height = pt.X, pt.Y
			next = func() error { return w.call("resize", pt.X, pt.Y) }
		case show := <-e.visible:
			next = func() error { return w.call("visible", show) }
		case <-w.theme:
			next = w.updateTheme
		case data, ok := <-w.drag:
			if !ok {
				w.drag = nil
				next = func() error { return nil }
			} else {
				next = func() error { return w.call("drag", string(data)) }
			}
		}
	}
}
func (w *worker) post(f task) {
	select {
	case w.queue <- f:
	case <-w.ctx.Done():
	}
}
func (w *worker) call(name string, args ...any) error {
	fn, ok := goja.AssertFunction(w.hooks.Get(name))
	if !ok {
		return fmt.Errorf("missing hook %s", name)
	}
	values := make([]goja.Value, len(args))
	for i, a := range args {
		values[i] = w.vm.ToValue(a)
	}
	_, err := fn(goja.Undefined(), values...)
	return err
}
func (w *worker) mount(source string) error {
	vm := w.vm
	vue, bridge := programs()
	if err := vm.Set("__host", w.host()); err != nil {
		return err
	}
	hooks, err := vm.RunProgram(bridge)
	if err != nil {
		return err
	}
	w.hooks = hooks.ToObject(vm)
	if err := vm.GlobalObject().Delete("__host"); err != nil {
		return err
	}
	if _, err = vm.RunProgram(vue); err != nil {
		return err
	}
	if err = w.updateTheme(); err != nil {
		return err
	}
	// The page contract is a single, self-contained default export. Keep
	// declarations after the export (e.g. mixins) in the same lexical scope.
	i := strings.LastIndex(source, "export default")
	if i < 0 {
		return errors.New("原生 Vue 需要 export default 组件")
	}
	module := "(function(){\n'use strict';\n" + source[:i] + "const __component = " + source[i+len("export default"):] + "\n;return __component})()"
	component, err := vm.RunScript("page.js", module)
	if err != nil {
		return err
	}
	return w.call("mount", component)
}

// Mirror the document defaults in sdk/vuepage/index.html. The native root is
// also the body, so the plugin can override its font without changing rem.
const documentStyle = `:root {
 --vscode-font-family: var(--apla-family, system-ui), sans-serif;
 --vscode-font-size: 14px; --vscode-font-weight: 400; --apla-font-style: normal;
 --vscode-editor-font-family: Menlo, Consolas, monospace;
 --vscode-editor-font-size: var(--vscode-font-size);
 --vscode-editor-font-weight: var(--vscode-font-weight);
}
body {
 font-family: var(--vscode-font-family); font-size: var(--vscode-font-size);
 font-weight: var(--vscode-font-weight); font-style: var(--apla-font-style); line-height: 1.5;
 background: var(--vscode-editor-background); color: var(--vscode-editor-foreground);
}
b, strong, h1, h2, h3, h4, h5, h6 { font-weight: bold }
em, i { font-style: italic }
pre, code, kbd, samp { font-family: var(--vscode-editor-font-family); }`

func (w *worker) updateTheme() error {
	kind, css, notify := w.page.NativeTheme()
	w.theme = notify
	w.themeCSS = documentStyle + css
	w.stylesheet = nil
	colors := map[string]string{}
	for _, pair := range strings.Split(strings.TrimSuffix(css, "}"), ";") {
		k, v, _ := strings.Cut(pair, ":")
		if strings.HasPrefix(k, "--vscode-") && strings.HasPrefix(v, "#") {
			colors[k[9:]] = v
		}
	}
	scheme := map[string]string{"vscode-light": "vs", "vscode-dark": "vs-dark", "vscode-high-contrast": "hc-black", "vscode-high-contrast-light": "hc-light"}[kind]
	return w.call("theme", map[string]any{"class": kind, "kind": scheme, "colors": colors})
}
func (w *worker) flush() error {
	fn, _ := goja.AssertFunction(w.hooks.Get("flush"))
	val, err := fn(goja.Undefined())
	if err != nil {
		return err
	}
	raw := val.String()
	if raw == "" {
		return nil
	}
	if len(raw) > 12<<20 {
		return errors.New("原生页面内容过大")
	}
	var frame Frame
	if err = json.Unmarshal([]byte(raw), &frame); err != nil {
		return err
	}
	if frame.CSS != "" {
		w.pageCSS = frame.CSS
		w.stylesheet = nil
	}
	if w.stylesheet == nil || w.stylesheet.width != w.width || w.stylesheet.height != w.height {
		w.stylesheet = parseStyles(w.themeCSS+w.pageCSS, w.width, w.height)
	}
	sheet := *w.stylesheet
	sheet.apply(frame.Tree, nil, nil)
	frame.CSS = w.pageCSS
	previous := w.latest.Load()
	if w.ctx.Err() == nil && w.latest.CompareAndSwap(previous, &frame) {
		w.wake()
	}
	return nil
}
func (w *worker) rpc(method, params, cleanup string) *goja.Promise {
	promise, resolve, reject := w.vm.NewPromise()
	if w.pending >= 32 {
		_ = reject(w.vm.NewTypeError("too many pending requests"))
		return promise
	}
	w.pending++
	go func() {
		var value any
		var err error
		if cleanup != "" {
			value, err = w.page.KeepNative(w.ctx, method, json.RawMessage(params), cleanup)
		} else {
			var data json.RawMessage
			data, err = w.page.CallNative(w.ctx, method, json.RawMessage(params))
			value = string(data)
		}
		w.post(func() error {
			w.pending--
			if err != nil {
				return reject(w.vm.NewTypeError("%s", err))
			}
			return resolve(value)
		})
	}()
	return promise
}
func (w *worker) timer(fn goja.Callable, delay int64, repeat bool) int {
	if len(w.timers) >= 256 {
		panic(w.vm.NewTypeError("too many timers"))
	}
	w.nextID++
	id := w.nextID
	d := time.Duration(max(4, min(delay, 1<<31-1))) * time.Millisecond
	w.timers[id] = time.AfterFunc(d, func() {
		w.post(func() error {
			t := w.timers[id]
			if t == nil {
				return nil
			}
			if repeat {
				t.Reset(d)
			} else {
				delete(w.timers, id)
			}
			_, err := fn(goja.Undefined())
			return err
		})
	})
	return id
}
func (w *worker) host() map[string]any {
	vm := w.vm
	return map[string]any{
		"copy": func(text string) {
			if !w.canCopy || len(text) > 1<<20 {
				panic(vm.NewTypeError("copy requires a click and at most 1 MiB"))
			}
			w.canCopy = false
			w.clipboard.Store(&text)
			w.wake()
		},
		"platform": map[string]string{"darwin": "MacIntel", "windows": "Win32"}[runtime.GOOS],
		"call":     w.rpc, "timer": w.timer, "unescape": html.UnescapeString,
		"clear": func(id int) {
			if t := w.timers[id]; t != nil {
				t.Stop()
				delete(w.timers, id)
			}
		},
		"drag": func(on bool) {
			if w.disconnect != nil {
				w.disconnect()
				w.drag, w.disconnect = nil, nil
			}
			if on {
				w.drag, w.disconnect = w.page.NativeDrag()
			}
		},
		"random": func(n int) goja.ArrayBuffer {
			if n < 0 || n > 65536 {
				panic(vm.NewTypeError("invalid length"))
			}
			b := make([]byte, n)
			rand.Read(b)
			return vm.NewArrayBuffer(b)
		},
		"encode": func(s string) goja.ArrayBuffer { return vm.NewArrayBuffer([]byte(s)) },
		"decoder": func() func([]byte, bool) string {
			var rest []byte
			return func(src []byte, stream bool) string {
				data := append(rest, src...)
				rest = nil
				if stream {
					for i := max(0, len(data)-3); i < len(data); i++ {
						if utf8.RuneStart(data[i]) && !utf8.FullRune(data[i:]) {
							rest = append(rest, data[i:]...)
							data = data[:i]
							break
						}
					}
				}
				return strings.ToValidUTF8(string(data), "�")
			}
		},
		"atob": func(s string) string {
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				panic(vm.NewTypeError("invalid base64"))
			}
			var text strings.Builder
			for _, c := range b {
				text.WriteRune(rune(c))
			}
			return text.String()
		},
		"btoa": func(s string) string {
			b := make([]byte, 0, len(s))
			for _, r := range s {
				if r > 255 {
					panic(vm.NewTypeError("invalid byte"))
				}
				b = append(b, byte(r))
			}
			return base64.StdEncoding.EncodeToString(b)
		},
		"url": func(s string) string {
			u, err := url.Parse(s)
			if err != nil || u.Scheme == "" || u.Hostname() == "" {
				panic(vm.NewTypeError("invalid URL"))
			}
			pass, _ := u.User.Password()
			hostname := strings.ToLower(u.Hostname())
			if strings.Contains(hostname, ":") {
				hostname = "[" + hostname + "]"
			}
			path := u.EscapedPath()
			if path == "" {
				path = "/"
			}
			hash := u.EscapedFragment()
			if hash != "" {
				hash = "#" + hash
			}
			b, _ := json.Marshal(map[string]string{
				"href": u.String(), "protocol": u.Scheme + ":", "username": u.User.Username(), "password": pass,
				"hostname": hostname, "pathname": path, "hash": hash,
			})
			return string(b)
		},
	}
}

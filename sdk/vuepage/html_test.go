package vuepage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/webasset"
)

func TestHTMLRoutes(t *testing.T) {
	const start = `<!DOCTYPE html><!-- <head> --><html lang="zh"><HEAD title=">">`
	files := map[string]string{"": start + `<script src="./app.js"></script></HEAD></html>`,
		"app.js": "local", "page.js": "page", "vue.js": "build", "styles/主题 色.css": "style", "icons/b.png": "image", "a.woff2": "font",
	}
	load := func(ctx context.Context, name string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("missing resource deadline")
		}
		if name == "failed.js" {
			return nil, errors.New("private component")
		}
		if name == "large.js" {
			return make([]byte, webasset.MaxSize+1), nil
		}
		s, ok := files[name]
		if !ok {
			t.Errorf("unexpected load %q", name)
		}
		return []byte(s), nil
	}
	for _, spec := range []struct {
		source  string
		methods []string
		empty   bool
	}{
		{"", nil, true}, {" ", nil, false}, {"\xff", nil, false}, {strings.Repeat("X", maxBytes+1), nil, false}, {"", []string{"apla.private"}, false},
	} {
		read := load
		if spec.empty {
			read = nil
		}
		if p, err := OpenHTML(spec.source, spec.methods, echo, read); err == nil {
			p.Close()
			t.Fatal("accepted invalid HTML registration")
		}
	}
	p, err := OpenHTML("", []string{"hello"}, echo, load)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetDragRegion("left")
	for _, endpoint := range []string{p.URL(), p.DragURL()} {
		doc := check(t, request(t, "GET", endpoint, ""), 200)
		if !strings.HasPrefix(doc, start) || !strings.Contains(doc, `content="left"`) || !strings.Contains(doc, `<script src="./bridge"></script><script src="./app.js">`) || strings.Contains(doc, "vue.js") {
			t.Fatalf("bad bootstrap %.160s", doc)
		}
	}
	for name, want := range files {
		if name == "" {
			continue
		}
		target := (&url.URL{Path: name}).EscapedPath()
		if got := check(t, request(t, "GET", p.URL()+target+"?v=123", ""), 200); got != want {
			t.Errorf("%q: %s", name, got)
		}
	}
	for _, name := range []string{"other.html", "../other.js", "/root.js", "a%2fb.js", "a/%2e%2e/b.js", "a%5Cb.js", "%61pp.js", "app.js.map", "config/one.js", "failed.js", "large.js"} {
		check(t, request(t, "GET", p.URL()+name, ""), 404)
	}
	req := request(t, "GET", p.URL()+"app.js", "")
	req.Header.Set("Origin", "null")
	check(t, req, 403)
	check(t, request(t, "POST", p.URL()+"call", `{"method":"hello"}`), 200)
	check(t, request(t, "POST", p.URL()+"call", `{"method":"private"}`), 403)
}

func TestHTMLLoadCancellation(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	p, err := OpenHTML("", nil, nil, func(ctx context.Context, name string) ([]byte, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	req := request(t, "GET", p.URL(), "")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("load did not start")
	}
	p.Close()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("load not cancelled")
	}
	<-done
}

func TestHTMLBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run the headless browser check")
	}
	// Exercise a classic script before <body>, then a compiled render function
	// with its own Vue, a lazy module, stylesheet, image and local font.
	const inline = `<script>
		const base = 'app'
		let blocked = false, dragged = false
		try { new Function('return 0') } catch { blocked = true }
		const off = apla.onDrag(e => { dragged = e.phase === 'drop' && e.region === 'right' })
		window.dispatchEvent(new DragEvent('drop'))
		off()
		if (dragged && blocked && apla.theme().kind === 'vs' && typeof Vue === 'undefined') apla.call('ready')
	</script>`
	files := map[string]string{
		"": `<!doctype html><html><head><link rel="stylesheet" href="./assets/ui.css"><script type="module" crossorigin src="./app.js"></script></head>
		<body class="native"><div id="app"></div><img src="./assets/icon.svg"></body></html>`,
		"assets/ui.css":      `@font-face {font-family: Test;src:url(./regular.ttf)} #app { color:rgb(1, 2, 3) }`,
		"assets/icon.svg":    `<svg xmlns="http://www.w3.org/2000/svg" width="17" height="9"></svg>`,
		"assets/regular.ttf": string(bundledFonts["goregular.ttf"]),
		"assets/chunk.mjs":   `export const title = 'compiled'`,
		"app.js": vue + `
		const {title} = await import('./assets/chunk.mjs')
		Vue.createApp({render(){return Vue.h('p', title)}}).mount('#app')
		const image = document.querySelector('img')
		await image.decode()
		const fonts = await document.fonts.load('14px Test')
		const release = await apla.keepAlive('ping', {}, 'close')
		await release()
		let denied = false
		try { await apla.call('forbidden') } catch { denied = true }
		if (denied && fonts.length && image.naturalWidth === 17 && document.body.classList.contains('native') &&
			document.body.classList.contains('vscode-light') && document.querySelector('#app p').textContent === 'compiled' &&
			getComputedStyle(document.querySelector('#app')).color === 'rgb(1, 2, 3)') {
			window.addEventListener('apla-theme-change', () => {
				if (apla.theme().kind === 'vs-dark' && document.body.classList.contains('vscode-dark')) apla.call('ready')
			})
			apla.call('switch')
		}`,
	}
	for _, name := range []string{"inline", "bundle"} {
		t.Run(name, func(t *testing.T) {
			source := inline
			var read func(context.Context, string) ([]byte, error)
			if name == "bundle" {
				source = ""
				read = func(ctx context.Context, name string) ([]byte, error) {
					data, ok := files[name]
					if !ok {
						return nil, os.ErrNotExist
					}
					return []byte(data), nil
				}
			}
			calls := make(chan string, 4)
			p, err := OpenHTML(source, []string{"ready", "switch", "ping", "close"}, func(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
				if method != "ping" && method != "close" {
					calls <- method
				}
				return json.RawMessage("true"), nil
			}, read)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			p.SetDragRegion("right")
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(), "--disable-background-networking", "--disable-component-update", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", p.DragURL())
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.Process.Signal(os.Interrupt) != nil {
					cancel()
				}
				cmd.Wait()
			}()
			for {
				select {
				case method := <-calls:
					if method == "ready" {
						return
					}
					p.SetTheme(NewTheme("vs-dark", nil))
				case <-ctx.Done():
					t.Fatal("HTML app did not report ready")
				}
			}
		})
	}
}

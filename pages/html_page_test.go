package pages

import (
	"encoding/json"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/core"
	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"golang.org/x/crypto/ssh"
)

func TestHTMLRegistration(t *testing.T) {
	const prefix = `{"id":"panel","title":"Panel",`
	for _, fields := range []string{
		`"kind":"html","entry":"dist/index.html"`,
		`"entry":"static/a/index.html","region":"settings"`,
		`"kind":"html","source":"<div>Inline</div>"`,
		`"entry":"index.html","source":"<main></main>"`,
	} {
		req, err := decodeUIRequest(registerPage, json.RawMessage(prefix+fields+"}"))
		if err != nil || req.page.Kind != "html" {
			t.Error(fields, err)
		}
	}
	for _, fields := range []string{
		`"kind":"html"`, `"kind":"html","entry":"dist/main.js"`,
		`"kind":"html","entry":"index.html"`, `"entry":"static/../dist/index.html"`,
		`"entry":"static/a.html","source":"<div>ambiguous</div>"`,
		`"kind":"vue","entry":"dist/index.html"`, `"entry":"dist/index.html","methods":["apla.private"]`,
		`"kind":"editor","entry":"dist/index.html"`, `"kind":"html","source":" "`,
	} {
		if _, err := decodeUIRequest(registerPage, json.RawMessage(prefix+fields+"}")); err == nil {
			t.Error("accepted", fields)
		}
	}
}

func TestHTMLPageLifecycle(t *testing.T) {
	for _, side := range []string{"local", "ssh"} {
		t.Run(side, func(t *testing.T) { testHTMLPage(t, side == "ssh") })
	}
}

func testHTMLPage(t *testing.T, remote bool) {
	connectionHome(t)
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Root, "Plugins", "demo")
	testplugin.Write(t, filepath.Join(dir, "where.exe"))
	if err := os.MkdirAll(filepath.Join(dir, "dist", "panel", "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"plugin.json":               `{"id":"demo","name":"Demo","version":"1","entry":"where.exe","protocol":"jsonrpc"}`,
		"dist/panel/index.html":     `<!doctype html><script type="module" src="./assets/main.js"></script>`,
		"dist/panel/assets/main.js": `apla.call('where')`,
		"dist/other.js":             "outside the registered page",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	if err := s.Workspace("workspace.open", workspace); err != nil {
		t.Fatal(err)
	}
	var d *Desktop
	if remote {
		// The desktop has a separate home and no local copy of the plugin.
		stopped := make(chan struct{})
		// passwordDesktop registers its shutdown after this cleanup, so the
		// server can finish closing storage before the temporary home goes away.
		t.Cleanup(func() {
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Error("SSH core did not exit")
			}
		})
		profile := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, _ string) {
			defer close(stopped)
			defer ch.Close()
			_ = core.Serve(ch, s)
		})
		var click func(string)
		d, click = passwordDesktop(t, profile)
		click("0.connect")
		if d.ssh.mode == "auth" {
			d.ssh.secret.Insert(fixturePassword)
			click("confirm")
		}
		completeOperation(t, d)
		if d.connectionError != "" || d.workspace != workspace {
			t.Fatal("SSH workspace unavailable", d.connectionError)
		}
	} else {
		d = newDesktop(t.Context(), func() {})
		defer d.Close()
		local := desktopCore(t)
		snap, err := local.Update(t.Context(), link.Request{Op: "list"})
		if err != nil {
			t.Fatal(err)
		}
		d.attach("本机", local, snap)
	}
	w, client := d.active, d.client
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(920, 530))}
		d.Layout(g)
		router.Frame(&ops)
	}
	register := func(raw string) *uiEntry {
		t.Helper()
		req, err := decodeUIRequest(registerPage, json.RawMessage(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.dispatchHost(hostCall{ctx: w.bind(w.ctx), client: client, pluginID: "demo", method: registerPage, ui: req}); err != nil {
			t.Fatal(err)
		}
		return d.uiEntry(uiKey(w, "demo", req.ID))
	}
	code := register(`{"id":"src","title":"Editor","kind":"editor","open":true}`)
	frame()
	if code.page.editor == nil || code.page.native != nil || code.page.server != nil {
		t.Fatal("native editor should have no page server or view")
	}
	panel := register(`{"id":"panel","title":"Panel","kind":"html","entry":"dist/panel/index.html","methods":["where"]}`)
	p := panel.page
	frame()
	if p.server != nil || p.native != nil {
		t.Fatal("registration alone started a server")
	}
	d.openUI(panel)
	frame()
	if p.native != nil || p.server == nil || code.page.native != nil {
		t.Fatal("web resources did not follow the visible page", p.err)
	}
	address := p.server.URL()
	get := func(name string, code int, want string) {
		t.Helper()
		resp, err := http.Get(address + name)
		if err != nil {
			t.Fatal("page unavailable")
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code || !strings.Contains(string(body), want) {
			t.Fatalf("%q returned %d %q, %v", name, resp.StatusCode, body, err)
		}
	}
	get("", 200, "./assets/main.js")
	get("assets/main.js", 200, "apla.call")
	get("other.js", 404, "")
	get("../other.js", 404, "")
	get("plugin.json", 404, "")
	options := register(`{"id":"options","title":"Settings","kind":"html","region":"settings","source":"<p>options</p>","open":true}`)
	frame()
	if options.page.server == nil || options.page.server == p.server || options.page.native != nil {
		t.Fatal("settings did not have a separate page")
	}
	d.openUI(panel)
	frame()
	if p.server.URL() != address {
		t.Fatal("switching panels lost the application")
	}
	binding := p.binding.Swap(nil)
	get("assets/main.js", 404, "")
	p.binding.Store(binding)
	get("assets/main.js", 200, "apla.call")
	d.unregisterUI(w, "demo", "panel")
	if p.native != nil || p.server != nil {
		t.Fatal("unregistered panel kept its server")
	}
}

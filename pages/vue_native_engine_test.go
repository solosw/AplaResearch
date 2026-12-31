package pages

import (
	"encoding/json"
	"image"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Read final clipped rectangles in one pass, after Gio has applied splitter offsets.
func vueBounds(g C) map[UIRegion]image.Rectangle {
	var router input.Router
	router.Frame(g.Ops)
	bounds := make(map[UIRegion]image.Rectangle, 3)
	for _, node := range router.AppendSemantics(nil) {
		if region, ok := strings.CutPrefix(node.Desc.Label, vueLabel); ok && node.Desc.Description != "" {
			bounds[UIRegion(region)] = node.Desc.Bounds
		}
	}
	return bounds
}

func engineDesktop(t *testing.T) *Desktop {
	t.Helper()
	t.Setenv("APLA_NATIVE_VUE", "")
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	t.Cleanup(d.Close)
	d.attach("本机", desktopCore(t), &link.Snapshot{Root: "/root", Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"}, Plugins: []link.Plugin{{ID: "demo", Enabled: true, Protocol: "jsonrpc", Version: "1"}}})
	return d
}

func enginePage(t *testing.T, d *Desktop, reg *pageRegistration) *uiEntry {
	t.Helper()
	reg.Title, reg.Entry, reg.Open = "Example", "page.js", true
	req := &uiRequest{UIItem: UIItem{ID: reg.ID, Title: reg.Title}, page: reg}
	if _, err := d.handleUI(d.active, "demo", registerPage, req); err != nil {
		t.Fatal(err)
	}
	return d.uiEntry(uiKey(d.active, "demo", reg.ID))
}

func engineFrame(d *Desktop) C {
	g := C{Ops: new(op.Ops), Now: time.Now(), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(image.Pt(2000, 1280))}
	d.Layout(g)
	return g
}

// The renderer publishes immutable trees asynchronously, including visibility
// events while the workspace is hidden and the window no longer draws it.
func awaitEngineState(t *testing.T, p *pluginPage, want string) {
	t.Helper()
	got := ""
	for until := time.Now().Add(6 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		if p.err != nil || p.native == nil {
			t.Fatalf("missing native page: %v", p.err)
		}
		if f := p.native.Frame(); f != nil {
			if f.Err != nil {
				t.Fatal(f.Err)
			}
			if len(f.Tree.Children) > 0 {
				got = f.Tree.Children[0].Attr["data-state"]
				if got == want {
					return
				}
			}
		}
	}
	t.Fatalf("native page state %q, want %q", got, want)
}

func TestVueEngineSettings(t *testing.T) {
	d := engineDesktop(t)
	a, b := d.active, d.sessionFor(d.client, "/b")
	const source = `export default {
  data(){ return { count:0, state:'shown', value:'draft' } },
  mounted(){
   window.addEventListener('resize',()=>this.count++)
   document.addEventListener('visibilitychange',()=>this.state=document.hidden?'hidden':'returned')
  },
  template:'<div :data-state="[state, value, count].join()">{{ value }}</div>'
 }`
	e := enginePage(t, d, &pageRegistration{ID: "options", Kind: "vue", Region: UISettings, Source: source, Methods: []string{"demo.load"}})
	p := e.page
	engineFrame(d)
	awaitEngineState(t, p, "shown,draft,1")
	n := p.native
	if p.server.URL() != "" || p.server.EditorURL() != "" || !p.visible {
		t.Fatal("settings used a browser or did not mount")
	}
	if _, err := p.server.CallNative(t.Context(), "other.save", nil); err == nil {
		t.Fatal("unregistered method accepted")
	}
	for range 3 {
		bounds := vueBounds(engineFrame(d))[UISettings]
		if bounds.Empty() || n.size != bounds.Size().Div(2) {
			t.Fatalf("incorrect scaled settings bounds %v, native size %v", bounds, n.size)
		}
	}
	d.display(d.connectionFor(d.client), b)
	awaitEngineState(t, p, "hidden,draft,1")
	if p.visible || !n.hidden.Load() {
		t.Fatal("stale page visible in new workspace")
	}
	d.display(d.connectionFor(d.client), a)
	d.openUI(e)
	engineFrame(d)
	awaitEngineState(t, p, "returned,draft,1")
	if p.native != n {
		t.Fatal("workspace switch recreated the renderer")
	}
	d.search.SetText("options")
	engineFrame(d)
	awaitEngineState(t, p, "hidden,draft,1")
	old := p.server
	d.unregisterUI(a, "demo", e.ID)
	if p.native != nil || p.server != nil || p.visible {
		t.Fatal("unregister retained native resources")
	}
	if _, err := old.CallNative(t.Context(), "demo.load", nil); err == nil {
		t.Fatal("closed bridge still accepted calls")
	}
}

func TestVueEngineBackground(t *testing.T) {
	d := engineDesktop(t)
	e := enginePage(t, d, &pageRegistration{ID: "job", Region: UITab, Background: true, Methods: []string{"demo.ping", "demo.stop", "demo.take"}, Data: json.RawMessage(`{"title":"original"}`), Source: `export default {
   data(){return {state:'starting'}},
   async mounted(){await apla.keepAlive('demo.ping',{},'demo.stop');this.state=(await apla.call('demo.take'))?.title||'leased'},
   template:'<div :data-state="state">{{state}}</div>'
 }`})
	engineFrame(d)
	p := e.page
	awaitEngineState(t, p, "original")
	n, server := p.native, p.server
	d.closeUI(e)
	engineFrame(d)
	if !e.background || p.visible || p.native != n || !server.KeepingAlive() {
		t.Fatal("background task lost its lease or stayed visible")
	}
	d.openUI(e)
	engineFrame(d)
	if e.background || !p.visible || p.native != n {
		t.Fatal("task did not resume with original state")
	}
	d.closeWorkers(func(page *pluginPage) bool { return page == p })()
	if !p.closing || server.KeepingAlive() {
		t.Fatal("management failed to retire native leases")
	}
	engineFrame(d)
	awaitEngineState(t, p, "leased")
	if p.native == n || p.server == server {
		t.Fatal("reused a retired page")
	}
}

func TestVueEngineRetry(t *testing.T) {
	d := engineDesktop(t)
	e := enginePage(t, d, &pageRegistration{ID: "broken", Region: UITab, Source: `throw Error('test failure'+'x'.repeat(1024)); export default {}`})
	p := e.page
	engineFrame(d)
	for until := time.Now().Add(6 * time.Second); p.err == nil && time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		if f := p.native.Frame(); f != nil {
			engineFrame(d)
			break
		}
	}
	retry := d.buttons["vue-retry:"+e.key]
	if p.err == nil || !strings.Contains(p.err.Error(), "test failure") || len(p.err.Error()) > 170 || p.native != nil || p.server != nil || retry == nil {
		t.Fatalf("error not shown or resources retained: %v", p.err)
	}
	p.registration.Source = `export default {template:'<div data-state="ready">OK</div>'}`
	retry.Click()
	engineFrame(d)
	engineFrame(d)
	awaitEngineState(t, p, "ready")
}

func TestGoPageRegistration(t *testing.T) {
	d := engineDesktop(t)
	const spec = `{"id":"preview","title":"Example","background":true,"kind":"go","methods":["demo.panel","demo.panel.poll","demo.ping","demo.close"],"goPage":{"method":"demo.panel","poll":"demo.panel.poll","ping":"demo.ping","close":"demo.close"}}`
	register := func(s string) error {
		req, err := decodeUIRequest(registerPage, json.RawMessage(s))
		if err != nil {
			return err
		}
		_, err = d.handleUI(d.active, "demo", registerPage, req)
		return err
	}
	for _, change := range [][2]string{
		{`"go"`, `"vue"`}, {`"goPage"`, `"unexpected"`}, {"true", "false"},
		{`"kind"`, `"region":"right","kind"`}, {`"kind"`, `"source":"export default {}","kind"`},
		{`"kind"`, `"entry":"demo.js","kind"`}, {`"kind"`, `"data":{},"kind"`},
		{`"kind"`, `"sshMethod":"demo.panel","kind"`}, {"demo.ping", "other.ping"}, {"demo.close", "demo.take"},
		{"demo.ping", "demo.close"}, {"demo.panel.poll", "demo.read"}, {`"demo.close"]`, `"demo.close","demo.extra"]`},
		{`"demo.ping",`, ""}, {`"demo.close"]`, `"demo.close","workspace.openURL"]`},
	} {
		if err := register(strings.ReplaceAll(spec, change[0], change[1])); err == nil {
			t.Errorf("accepted %q", change)
		}
	}
	if err := register(spec); err != nil {
		t.Fatal(err)
	}
	if err := register(strings.Replace(spec, `"demo.close"]`, `"demo.close","demo.badge"]`, 1)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APLA_NATIVE_VUE", "0")
	if err := register(spec); err == nil {
		t.Fatal("accepted Go page while disabled")
	}
}

func TestExternalBrowserPages(t *testing.T) {
	d := engineDesktop(t)
	for _, tc := range []struct{ flag, kind, source string }{
		{"0", "vue", "export default {}"}, {"1", "html", "<!doctype html><html><body>Test</body></html>"},
	} {
		t.Setenv("APLA_NATIVE_VUE", tc.flag)
		p := &pluginPage{session: d.active, owner: "demo", registration: &pageRegistration{Kind: tc.kind, Source: tc.source}}
		p.start(d)
		if p.native != nil || p.err != nil || !localPage(p.server.URL()) {
			t.Errorf("unexpected renderer for flag=%q kind=%q: %v", tc.flag, tc.kind, p.err)
		}
		p.close()
	}
}

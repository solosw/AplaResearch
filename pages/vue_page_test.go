package pages

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"aplaresearch/internal/link"
)

func TestVueNativeAddress(t *testing.T) {
	for _, bad := range []string{"file:///tmp/plugin.js", "http://localhost:4242/page/", "http://127.0.0.1:4242/", "http://127.0.0.1:42@example.org/page/", "http://user@127.0.0.1:42/page/", "http://127.0.0.1/page/", "http://127.0.0.1:42/page/?target=other"} {
		if localPage(bad) {
			t.Errorf("invalid native URL accepted: %q", bad)
		}
	}
}

func TestVueThemeFollowsWindow(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	d.attach("本机", desktopCore(t), &link.Snapshot{OpenWorkspaces: []string{}})
	d.show("apla.appearance")
	d.appearance.preview, d.appearance.key = true, darkKey
	d.appearance.overrides = `{"editor.background":"#242424"}`
	d.syncTheme()
	open := func(id string) *pluginPage {
		t.Helper()
		reg := &pageRegistration{ID: id, Title: id, Entry: "page.js", Source: "export default {template:'<div/>'}"}
		if err := d.registerUI(d.active, "demo", UITab, UIItem{ID: id, Title: id}, reg); err != nil {
			t.Fatal(err)
		}
		p := d.uiEntry(uiKey(d.active, "demo", id)).page
		p.start(d)
		if p.err != nil {
			t.Fatal(p.err)
		}
		return p
	}
	check := func(url, want string, font ...string) {
		t.Helper()
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal("page unavailable")
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || !strings.Contains(string(body), "--vscode-editor-background:"+want+";") {
			t.Fatalf("page did not receive color %q", want)
		}
		for _, value := range font {
			if !strings.Contains(string(body), value) {
				t.Fatalf("page did not receive %q", value)
			}
		}
	}
	a, b := open("a"), open("b")
	first, second := a.server.URL(), b.server.URL()
	if !localPage(first) || !localPage(second) {
		t.Fatal("refused local plugin pages")
	}
	check(first, "#242424", "--vscode-font-size:14px;")
	d.prefs.FontFamily, d.prefs.FontSize, d.prefs.FontStyle = "Go Mono", 22, "bold-italic"
	d.syncTheme()
	for _, url := range []string{first, second, open("with-font").server.URL()} {
		check(url, "#242424", `--apla-family:"Go Mono";`, "--vscode-font-size:22px;", "--vscode-font-weight:700;", "--apla-font-style:italic;")
	}
	d.prefs.textPreferences = textPreferences{}
	d.syncTheme()
	check(first, "#242424", "--vscode-font-size:14px;")
	d.appearance.overrides = `{"editor.background":"#123"}`
	d.syncTheme()
	check(first, "#112233")
	check(second, "#112233")
	d.show("apla.workspace")
	d.syncTheme()
	check(first, "#fbfaf8")
	check(second, "#fbfaf8")
	d.prefs.ThemeOverrides = `{"list.activeSelectionBackground":"#234567","focusBorder":"#e8f9ab"}`
	d.syncTheme()
	if d.color("list.activeSelectionBackground", d.colors.Selection) != rgb(0x234567) || d.colors.Accent != rgb(0xe8f9ab) {
		t.Fatal("custom list colors were replaced by the default workbench palette")
	}
	check(second, "#ffffff")
	a.close()
	d.syncVueTheme("hc-black", map[string]string{"editor.background": "#000000"})
	check(second, "#000000")
	check(open("c").server.URL(), "#000000")
}

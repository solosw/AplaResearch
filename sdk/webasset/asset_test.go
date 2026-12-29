package webasset

import "testing"

func TestPublicAssets(t *testing.T) {
	for _, name := range []string{"dist/index.html", "static/页面/assets/字体 1.woff2", "dist/assets/main-a9b2.mjs", "dist/compass.js"} {
		if !Valid(name) {
			t.Error("rejected", name)
		}
	}
	for _, name := range []string{
		"", "index.html", "/dist/a.js", "dist/", "dist/../a.js", "dist/a//b.js", "dist/.env.js",
		"dist/%2e%2e/a.js", "static/a\\b.css", "static/a.js:foo.js", "static/aux.css", "dist/LPT1.js",
		"dist/com².js", "dist/CONIN$.js", "dist/assets./a.js", "static/logs/a.js", "dist/Src/a.js",
		"dist/node_modules/a.js", "dist/vite.config.js", "dist/plugin.json", "dist/x.js.map", "dist/a.js?x.css", "dist/\x00.js",
	} {
		if Valid(name) {
			t.Error("accepted", name)
		}
	}
}

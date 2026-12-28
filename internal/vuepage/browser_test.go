package vuepage

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Set APLA_VUE_BROWSER to a Chrome or Chromium executable for this optional
// end-to-end check. Every invocation has its own disposable browser profile.
func TestVueBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run the headless browser check")
	}
	for _, tc := range []struct{ name, source, want string }{
		{"click", `export default {
			template: '<button @click="hello">{{ text }}</button>',
			data() { return { text: 'pending' } },
			mounted() { this.$el.click() },
			methods: {
				async hello() {
					const data = await apla.call('hello', { name: 'Apla' })
					try { await apla.call('private') }
					catch (err) {
						if (err instanceof Error) this.text = Vue.version + ':' + data.name
					}
				}
			}
		}`, "<button>3.5.34:Apla</button>"},
		{"theme", `export default {
			template: '<textarea v-model="draft"></textarea><p>{{ text }}</p>',
			data() { return { text: 'pending', draft: '' } },
			mounted() {
				const input = document.querySelector('textarea')
				input.value = 'unsent'
				input.dispatchEvent(new Event('input'))
				input.setSelectionRange(1, 4)
				const body = document.body
				const initial = body.dataset.vscodeThemeKind
				const before = apla.theme()
				body.classList.add('draft')
				window.addEventListener('apla-theme-change', ({ detail }) => {
					if (input !== document.querySelector('textarea') || input.value !== 'unsent' || this.draft !== input.value ||
						input.selectionStart !== 1 || input.selectionEnd !== 4) return
					const color = getComputedStyle(body).getPropertyValue('--vscode-sideBar-background')
					const after = apla.theme()
					if (before.kind !== 'vs' || before.colors['editor-background'] !== '#ffffff' ||
						after.kind !== 'vs-dark' || after.colors['sideBar-background'] !== color || 'editor-background' in after.colors) return
					if (body.classList.contains('draft') && body.classList.contains(detail.kind) && !body.classList.contains(initial)) {
						this.text = initial + ':' + detail.kind + ':' + color
					}
				})
				apla.call('hello')
			}
		}`, "<p>vscode-light:vscode-dark:#123abc</p>"},
		{"module error", `throw new Error('<sample>')`, "插件页面错误：&lt;sample&gt;"},
		{"setup error", `export default {template: '<div />', setup() { throw new Error('setup failed') }}`, "插件页面错误：setup failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Chrome's virtual clock stops while an EventSource is open. Report
			// each render over the real bridge instead of waiting for network idle.
			const observe = `new MutationObserver(() => apla.call('rendered', {html: document.body.innerHTML}))
				.observe(document.body, {attributes: true, childList: true, characterData: true, subtree: true});
			`
			renders := make(chan string)
			switchTheme := make(chan struct{})
			p, err := Open(observe+tc.source, []string{"hello", "rendered"}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
				if method == "rendered" {
					var data struct{ HTML string }
					if err := json.Unmarshal(params, &data); err != nil {
						return nil, err
					}
					select {
					case renders <- data.HTML:
					case <-ctx.Done():
					}
				} else if tc.name == "theme" {
					select {
					case switchTheme <- struct{}{}:
					case <-ctx.Done():
					}
				}
				return params, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(),
				"--disable-background-networking", "--disable-component-update", "--no-first-run",
				"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", p.URL())
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.Process.Signal(os.Interrupt) != nil {
					cancel()
				}
				cmd.Wait()
			}()
			var dom string
			for !strings.Contains(dom, tc.want) {
				select {
				case dom = <-renders:
				case <-switchTheme:
					p.SetTheme(NewTheme("vs-dark", map[string]string{"sideBar.background": "#123abc"}))
				case <-ctx.Done():
					t.Fatalf("expected %q in DOM: %s", tc.want, dom)
				}
			}
		})
	}
}

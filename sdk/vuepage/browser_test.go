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
				window.addEventListener('apla-theme-change', async ({ detail }) => {
					if (input !== document.querySelector('textarea') || input.value !== 'unsent' || this.draft !== input.value ||
						input.selectionStart !== 1 || input.selectionEnd !== 4) return
					const color = getComputedStyle(body).getPropertyValue('--vscode-sideBar-background')
					const after = apla.theme()
					const style = getComputedStyle(input)
					const loaded = await document.fonts.load('italic 700 22px "Go Mono"')
					if (!loaded.length || style.fontSize !== '22px' || style.fontWeight !== '700' || style.fontStyle !== 'italic' ||
						!style.fontFamily.includes('Go Mono') || before.font.size !== 14 || after.font.family !== 'Go Mono' ||
						after.font.style !== 'bold-italic' || 'font-size' in after.colors) return
					if (before.kind !== 'vs' || before.colors['editor-background'] !== '#ffffff' ||
						after.kind !== 'vs-dark' || after.colors['sideBar-background'] !== color || 'editor-background' in after.colors) return
					if (body.classList.contains('draft') && body.classList.contains(detail.kind) && !body.classList.contains(initial)) {
						this.text = initial + ':' + detail.kind + ':' + color
					}
				})
				apla.call('hello')
			}
		}`, "<p>vscode-light:vscode-dark:#123abc</p>"},
		{"drag", `export default {
			template: '<div><i></i><span>{{text}}</span></div>',
			data() { return {text:'pending'} },
			mounted() {
				const node = this.$el, child = node.firstChild
				const fire = (target, type, dataTransfer) => !target.dispatchEvent(new DragEvent(type, {
					bubbles:true, cancelable:true, clientX:19, clientY:37, dataTransfer
				}))
				const file = new DataTransfer(), text = new DataTransfer(), custom = new DataTransfer()
				file.items.add(new File(['abc'], '测试.go'))
				text.setData('text/plain', 'test')
				custom.setData('application/x-example', 'custom')
				if (fire(node, 'dragover', file)) throw Error('unbound')
				const phases = []
				let drops = 0
				const off = apla.onDrag(e => {
					if (e.source !== 'browser' || e.region !== 'right' || e.x !== 19 || e.y !== 37) throw Error('envelope')
					phases.push(e.phase)
					if (e.types.includes('Files') && e.phase === 'drop' && e.files[0]?.name === '测试.go') drops++
					return e.types.includes('Files') || e.dataTransfer.getData('application/x-example') === 'custom'
				})
				const another = apla.onDrag(e => { if (e.phase === 'drop') drops++ })
				fire(node,'dragenter',file)
				fire(child,'dragenter',file)
				fire(node,'dragleave',file)
				if (!fire(child,'dragover',file) || !fire(child,'drop',file) || phases.join() !== 'enter,over,over,drop' || drops !== 2) throw Error('files')
				if (fire(node,'drop',text) || !fire(node,'drop',custom) || drops !== 4) throw Error('types')
				off(); off(); another()
				if (fire(node,'drop',file) || drops !== 4) throw Error('unsubscribe')
				const stop = apla.onDrag(e => {
					if (e.source === 'workspace' && e.phase === 'drop' && e.items[0].path === 'a/b.go') {
						stop()
						this.text = 'received'
					}
				})
				apla.call('hello')
			}
		}`, "<span>received</span>"},
		{"drag rejection", `export default {
			template: '<div></div>',
			mounted() {
				apla.onDrag(async event => { if (event.region === '') throw Error('drag rejected') })
				this.$el.dispatchEvent(new DragEvent('drop', { bubbles:true, dataTransfer:new DataTransfer() }))
			}
		}`, "插件页面错误：drag rejected"},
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
				} else if tc.name == "theme" || tc.name == "drag" {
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
			address := p.URL()
			if tc.name == "drag" {
				p.SetDragRegion("right")
				address = p.DragURL()
			}
			cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(),
				"--disable-background-networking", "--disable-component-update", "--no-first-run",
				"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", address)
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
					if tc.name == "drag" {
						for !p.HasDragHandler() && ctx.Err() == nil {
							time.Sleep(10 * time.Millisecond)
						}
						if !p.SendDrag(json.RawMessage(`{"phase":"drop","source":"workspace","items":[{"path":"a/b.go"}]}`)) {
							t.Fatal("no live drag recipient")
						}
						continue
					}
					p.SetTheme(NewTheme("vs-dark", map[string]string{"sideBar.background": "#123abc"}).WithFont(Font{"Go Mono", 22, "bold-italic"}))
				case <-ctx.Done():
					t.Fatalf("expected %q in DOM: %s", tc.want, dom)
				}
			}
		})
	}
}

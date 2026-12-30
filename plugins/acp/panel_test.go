package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestPreviewFallback(t *testing.T) {
	root, _ := extensionFixture(t)
	t.Setenv("APLA_WORKSPACE", root)
	turn := reviewTurn(t, root, params{}, func() { reviewWrite(t, root, "note.txt", "test") })
	turn.Kind, turn.Action, turn.Window = "conversation", "preview", "acp-workbench-chat-right"
	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "chat.changes", "params": turn})
	var out bytes.Buffer
	if err := serve(strings.NewReader(string(req)+"\n"+`{"jsonrpc":"2.0","id":"preview-change","error":{"code":-32000,"message":"unavailable"}}`), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var reply struct {
		Result struct {
			Detail struct {
				Diff   string
				Opened bool
			}
		}
	}
	if len(lines) != 2 || strings.Contains(lines[0], turn.Thread) || strings.Contains(lines[0], "token") || json.Unmarshal([]byte(lines[1]), &reply) != nil || reply.Result.Detail.Opened || !strings.Contains(reply.Result.Detail.Diff, "+test") {
		t.Fatal("preview did not fall back to the local diff")
	}
}

func TestPanelRegistration(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	t.Setenv("APLA_WORKSPACE", workspace)
	run := func(method string, p params, ack string) string {
		t.Helper()
		req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": method, "params": p})
		var out bytes.Buffer
		if err := serve(strings.NewReader(string(req)+"\n"+ack), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	sidebar := params{Kind: "button", ID: "chat", Folder: workspace}
	var first string
	seen := map[string]bool{}
	for _, region := range []string{"shortcut", "right", "bottom", "tab", "right", "bottom", "tab", "shortcut"} {
		ack := `{"jsonrpc":"2.0","id":"open-page","result":{"ok":true}}`
		method, p := "chat.open", params{Region: region}
		if region == "shortcut" {
			method, p, region = "sidebar.activate", sidebar, "right"
		}
		out := run(method, p, ack)
		var req struct {
			Method string
			Params struct {
				ID, Region, Source, TitleEn string
				Open, Background            bool
				Methods                     []string
			}
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &req) != nil || req.Method != "apla.layout.registerPage" || !strings.Contains(lines[1], `"result"`) {
			t.Fatal("registration failed", region)
		}
		if len(lines[0]) >= 1<<20 {
			t.Fatalf("page registration exceeds RPC limit: %d bytes", len(lines[0]))
		}
		page := req.Params
		window := "acp-workbench-" + page.ID
		if len(page.ID) > 64 || len(window) < 16 || len(window) > 64 || !page.Open || page.Region != region || page.Source != source(window, region) {
			t.Fatal("wrong panel", region)
		}
		if !page.Background || (method == "sidebar.activate") != (page.TitleEn == "AI chat") {
			t.Fatal("missing page capabilities", page.ID)
		}
		if err := vuepage.Validate(page.Source, page.Methods); err != nil {
			t.Fatal(err)
		}
		if method == "chat.open" {
			if seen[page.ID] || !validThread(strings.TrimPrefix(page.ID, "chat-")) {
				t.Fatal("invalid or reused page", page.ID)
			}
			seen[page.ID] = true
		} else {
			if page.ID != "chat-right" || first != "" && first != out {
				t.Fatal("repeat registration changed")
			}
			first = out
		}
	}
	legacy := run("sidebar.activate", sidebar, `{"jsonrpc":"2.0","id":"open-page","error":{"code":-32000,"message":"无效的插件界面参数"}}
{"jsonrpc":"2.0","id":"open-page","result":{"ok":true}}`)
	lines := strings.Split(strings.TrimSpace(legacy), "\n")
	if len(lines) != 3 || strings.Contains(lines[1], `"region":`) || !strings.Contains(lines[1], `"id":"chat-right"`) || !strings.Contains(lines[2], `"result"`) {
		t.Fatal("legacy fallback failed")
	}
	denied := run("sidebar.activate", sidebar, `{"jsonrpc":"2.0","id":"open-page","error":{"code":-32000,"message":"未授权"}}`)
	if strings.Count(denied, "apla.layout.registerPage") != 1 || !strings.Contains(denied, "未授权") {
		t.Fatal("unexpected registration retry")
	}
	if out := run("chat.open", params{Region: "status"}, ""); !strings.Contains(out, "-32602") {
		t.Fatal("invalid position accepted")
	}
	if !nativeWindow {
		// Without an acknowledgement the first output is still the registration.
		// Do not launch a real window on systems with native support.
		newTab := func() string {
			var req struct{ Params struct{ ID, Region string } }
			line, _, _ := strings.Cut(run("chat.open", params{}, ""), "\n")
			if json.Unmarshal([]byte(line), &req) != nil || !strings.HasPrefix(req.Params.ID, "chat-") || req.Params.Region != "tab" {
				t.Fatal("expected standalone tab")
			}
			return req.Params.ID
		}
		if newTab() == newTab() {
			t.Fatal("new windows reused a tab")
		}
	}
}

// Use the real Vue host with a disposable Chromium profile and a local mock.
func TestPanelBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
const observer = new MutationObserver(() => {
 const menu = document.querySelector('select')
 if (!menu || !document.querySelector('.model').title.includes('Demo')) return
 observer.disconnect()
 const input = document.querySelector('.composer textarea')
 input.value = 'draft'
 input.dispatchEvent(new Event('input'))
 menu.value = 'bottom'
 menu.dispatchEvent(new Event('change'))
 const opened = new MutationObserver(() => {
  if (menu.disabled) return
  if (!opened.same) {
   opened.same=true
   menu.value='right';menu.dispatchEvent(new Event('change'));return
  }
  opened.disconnect()
  document.querySelector('[title="新窗口"]').click()
  const visible = el => {const b=el.getBoundingClientRect();return b.width>0 && b.height>0 && b.left>=0 && b.right<=innerWidth && b.top>=0 && b.bottom<=innerHeight}
  const font = getComputedStyle(input)
  const styled = input.clientHeight >= parseFloat(font.lineHeight) - 1 && font.fontFamily.includes('Go Mono') && font.fontSize==='22px' && font.fontWeight==='700' && font.fontStyle==='italic'
  apla.call('test.check',{ok:styled && menu.value==='' && !menu.querySelector('[value=right]').disabled && input.value==='draft' && [menu,input,document.querySelector('.send')].every(visible),width:innerWidth,height:innerHeight})
 })
 opened.observe(menu,{attributes:true})
})
observer.observe(document.body,{childList:true,subtree:true,characterData:true})
`
	for _, size := range []string{"215,510", "720,185"} {
		t.Run(size, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			calls := make(chan string, 8)
			page, err := vuepage.Open(source("acp-workbench-chat-right", "right")+exercise, append(methods, "test.check"), func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
				switch m {
				case "chat.info":
					return json.RawMessage(`{"workspace":"/demo","agents":[{"name":"Demo"}],"native":true}`), nil
				case "workspace.editorBridge":
					return json.RawMessage(`"test-route"`), nil
				case "chat.open":
					var p params
					if err := json.Unmarshal(raw, &p); err != nil {
						return nil, err
					}
					if p.Region == "" {
						if p.EditorBridge != "test-route" {
							t.Error("missing window editor route")
						}
						want := vuepage.NewTheme("vs-dark", map[string]string{"editor.background": "#131415", "editor.foreground": "#abcdef"}).WithFont(vuepage.Font{Family: "Go Mono", Size: 22, Style: "bold-italic"})
						if got := windowTheme(bytes.NewReader(p.Theme)); got != want {
							t.Errorf("window theme: %s", p.Theme)
						}
					} else if p.Theme != nil || p.EditorBridge != "" {
						t.Error("embedded page sent a theme snapshot")
					}
					calls <- "open:" + p.Region
				case "test.check":
					calls <- string(raw)
				}
				return json.RawMessage("true"), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer page.Close()
			page.SetTheme(vuepage.NewTheme("vs-dark", map[string]string{"editor.background": "#131415", "editor.foreground": "#abcdef"}).WithFont(vuepage.Font{Family: "Go Mono", Size: 22, Style: "bold-italic"}))
			cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(), "--window-size="+size, "--no-first-run", "--disable-background-networking", "--disable-component-update", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--app="+page.URL())
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.Process.Signal(os.Interrupt) != nil {
					cancel()
				}
				cmd.Wait()
			}()
			got := map[string]bool{}
			for len(got) < 4 {
				select {
				case s := <-calls:
					t.Log(s)
					if strings.Contains(s, `"ok":true`) {
						s = "ok"
					}
					got[s] = true
				case <-ctx.Done():
					t.Fatal(got)
				}
			}
			if !got["ok"] || !got["open:right"] || !got["open:bottom"] || !got["open:"] {
				t.Fatal(got)
			}
		})
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func settingsRPC(method string, raw json.RawMessage) (json.RawMessage, error) {
	request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "id": 1, "params": raw})
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := serve(bytes.NewReader(request), &out); err != nil {
		return nil, err
	}
	var reply struct {
		Result json.RawMessage
		Error  *struct{ Message string }
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		return nil, err
	}
	if reply.Error != nil {
		return nil, errors.New(reply.Error.Message)
	}
	return reply.Result, nil
}

func TestSettingsPage(t *testing.T) {
	data, err := os.ReadFile("plugin.json")
	var manifest struct {
		SettingsPage   bool
		Usage, UsageEn string
	}
	if err != nil || json.Unmarshal(data, &manifest) != nil || !manifest.SettingsPage {
		t.Fatal("missing settings page", err)
	}
	for _, text := range []string{manifest.Usage, manifest.UsageEn} {
		if n := strings.Count(text, "\n") + 1; n < 3 || n > 6 || !strings.Contains(text, "Shift + Enter") {
			t.Fatalf("invalid usage %q", text)
		}
	}
	t.Chdir(t.TempDir())
	t.Setenv("APLA_WORKSPACE", "")
	if _, err := settingsRPC("settings.page", json.RawMessage(`{"language":"en"}`)); err == nil {
		t.Fatal("settings without workspace")
	}
	workspace := t.TempDir()
	t.Setenv("APLA_WORKSPACE", workspace)
	init, err := settingsRPC("plugin.initialize", nil)
	var advertised struct{ Methods []string }
	if err != nil || json.Unmarshal(init, &advertised) != nil || !slices.Contains(advertised.Methods, "settings.page") || slices.Contains(methods, "settings.page") {
		t.Fatal("settings method must be advertised only by the plugin", err)
	}
	for _, lang := range []string{"zh-CN", "en"} {
		params, _ := json.Marshal(map[string]string{"language": lang})
		raw, err := settingsRPC("settings.page", params)
		var page struct {
			ID, Title, Region, Entry, Source string
			Methods                          []string
			Background                       bool
		}
		if err != nil || json.Unmarshal(raw, &page) != nil || page.ID != "preferences" || page.Background || page.Region != "settings" || page.Entry != "settings.js" || page.Title != map[string]string{"en": "Agent settings", "zh-CN": "Agent 设置"}[lang] || !slices.Equal(page.Methods, []string{"chat.info", "chat.save"}) || !strings.Contains(page.Source, settingsJS) {
			t.Fatal("unexpected page", lang, err)
		}
		if err := vuepage.Validate(page.Source, page.Methods); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`{"language":"fr"}`, `{"language":"en","folder":"elsewhere"}`} {
		if _, err := settingsRPC("settings.page", json.RawMessage(raw)); err == nil {
			t.Fatal("invalid page request accepted", raw)
		}
	}
	if _, err := settingsRPC("chat.save", json.RawMessage(`{"folder":"elsewhere","agent":{"name":"Example","command":"sample"}}`)); err == nil {
		t.Fatal("cross-workspace save")
	}
	if _, err := os.Stat(configFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("loading settings modified profiles", err)
	}
}

func TestSettingsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
;(async()=>{
 const el=s=>document.querySelector(s)
 const wait=async fn=>{for(let i=0;i<350;i++){if(fn())return;await new Promise(r=>setTimeout(r,20))}throw Error(fn.toString()+' '+document.body.innerText)}
 const input=(name,value)=>{const e=el('[name='+name+']');e.value=value;e.dispatchEvent(new Event('input',{bubbles:true}))}
 const check=(ok,msg)=>{if(!ok)throw Error(msg)}
 await wait(()=>el('.profile'))
 const en=language==='en'
 check(el('.add').innerText.trim()===(en?'New':'新建')&&el('.note').innerText.includes(en?'plain text':'明文'),'language')
 check(getComputedStyle(document.body).colorScheme===(en?'dark':'light'),'theme')
 if(en) {
   const font=getComputedStyle(el('[name=name]'))
   check(font.fontFamily.includes('Times') && font.fontStyle==='italic' && font.fontWeight==='700','form font')
   check(getComputedStyle(el('[name=command]')).fontFamily.includes('monospace'),'command font')
 }
 const fits=()=>document.documentElement.scrollWidth<=innerWidth&&el('.primary').getBoundingClientRect().bottom<=Math.min(innerHeight,330)
 check(fits(),'layout '+[innerWidth,innerHeight,document.documentElement.scrollWidth,el('.primary').getBoundingClientRect().bottom])
 check(document.querySelectorAll('.profile').length===1 && el('[name=name]').value==='OpenCode' && el('textarea').value==='acp','default agent')
 input('command','demo-cli');el('.add').click();await wait(()=>!el('[name=name]').value)
 const missing='apla-uninstalled-settings-fixture-394873'
 input('name','OpenCode');input('command',missing);await wait(()=>el('footer [role=alert]'))
 check(el('.primary').disabled,'duplicate name')
 input('name','Local agent');input('args','--password\nexample');await wait(()=>!el('.primary').disabled)
 el('.primary').click();await wait(()=>el('footer [role=alert]')?.innerText.includes(en?'password':'密码'))
 input('args','--mode\nwith spaces');await wait(()=>!el('.primary').disabled)
 el('.primary').click();await wait(()=>el('footer [role=status]')?.innerText===(en?'Saved':'已保存'))
 check(el('.profile[aria-current=true] b').textContent==='Local agent','saved selection')
 check(el('.editor > [role=alert]')?.innerText.includes(en?'absolute path':'绝对路径'),'missing executable warning')
 input('command','other-cli');await wait(()=>!el('.editor > [role=alert]'))
 input('command',missing);await wait(()=>el('.editor > [role=alert]'))
 input('name','Copy');await wait(()=>el('.primary').textContent===(en?'Save as new':'另存为新配置'))
 check(fits(),'copy action clipped')
 el('footer button[type=button]').click();await wait(()=>el('[name=name]').value==='Local agent')
 el('.profile:nth-child(1)').click();await wait(()=>el('[name=command]').value==='demo-cli')
 el('footer button[type=button]').click();await wait(()=>el('[name=command]').value==='opencode')
 input('command','updated-cli');await wait(()=>!el('.primary').disabled);el('.primary').click()
 await wait(()=>el('.profile[aria-current=true] small').textContent==='updated-cli')
 await apla.call('test.done',{ok:true,width:innerWidth,height:innerHeight})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	for _, tc := range []struct{ lang, size string }{{"zh-CN", "610,418"}, {"en", "960,418"}} {
		t.Run(tc.lang, func(t *testing.T) {
			t.Chdir(t.TempDir())
			workspace := t.TempDir()
			t.Setenv("APLA_WORKSPACE", workspace)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			done := make(chan string, 1)
			page := settingsPage(tc.lang)
			server, err := vuepage.Open(page["source"].(string)+exercise, append(page["methods"].([]string), "test.done"), func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
				if m == "test.done" {
					done <- string(raw)
					return json.RawMessage("true"), nil
				}
				if m == "chat.save" {
					var p params
					if json.Unmarshal(raw, &p) != nil || p.Folder != workspace {
						t.Error("missing workspace")
					}
				}
				return settingsRPC(m, raw)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			if tc.lang == "en" {
				server.SetTheme(vuepage.NewTheme("vs-dark", map[string]string{"editor.background": "#191b20", "editor.foreground": "#f5f5f5"}).WithFont(vuepage.Font{Family: "Times", Size: 12, Style: "bold-italic"}))
			}
			cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(), "--window-size="+tc.size, "--no-first-run", "--disable-background-networking", "--disable-component-update", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--app="+server.URL())
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.Process.Signal(os.Interrupt) != nil {
					cancel()
				}
				cmd.Wait()
			}()
			select {
			case result := <-done:
				t.Log(result)
				if !strings.Contains(result, `"ok":true`) {
					t.Fatal(result)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			list, err := profiles()
			if err != nil || len(list) != 2 || list[0].Command != "updated-cli" || list[1].Name != "Local agent" || !slices.Equal(list[1].Args, []string{"--mode", "with spaces"}) {
				t.Fatal("wrong saved profiles", err)
			}
		})
	}
}

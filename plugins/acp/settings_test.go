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
		if err != nil || json.Unmarshal(raw, &page) != nil || page.ID != "preferences" || page.Background || page.Region != "settings" || page.Entry != "settings.js" || page.Title != map[string]string{"en": "Agent settings", "zh-CN": "Agent 设置"}[lang] || !slices.Equal(page.Methods, []string{"chat.info", "chat.save", "chat.deleteAgents"}) || !strings.Contains(page.Source, settingsJS) {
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

func TestDeleteProfiles(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	t.Setenv("APLA_WORKSPACE", workspace)
	customDefault := profile{defaultAgent.Name, "custom-solcode", []string{"--acp"}}
	one := profile{"One", "agent-one", []string{"a", "b"}}
	two := profile{"Two", "agent-two", nil}
	later := profile{"Later", "agent-three", nil}
	for _, p := range []profile{customDefault, one, two, later} {
		if err := saveProfile(p); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(folder string, targets ...profile) error {
		raw, _ := json.Marshal(params{Folder: folder, Agents: targets})
		_, err := settingsRPC("chat.deleteAgents", raw)
		return err
	}
	before, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	stale := two
	stale.Command = "old-command"
	for _, bad := range [][]profile{nil, {one, defaultAgent}, {customDefault}, {one, stale}, {one, one}, {{Name: "missing"}}} {
		if remove(workspace, bad...) == nil {
			t.Fatalf("accepted invalid deletion: %v", bad)
		}
	}
	if remove(t.TempDir(), one) == nil {
		t.Fatal("accepted cross-workspace request")
	}
	if after, err := os.ReadFile(configFile); err != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected deletion changed profiles", err)
	}
	if err := remove(workspace, one, two); err != nil {
		t.Fatal(err)
	}
	list, err := profiles()
	if err != nil || len(list) != 2 || !list[0].matches(customDefault) || !list[1].matches(later) {
		t.Fatal("deleted a profile outside the confirmed set", list, err)
	}
	if err := remove(workspace, later); err != nil {
		t.Fatal(err)
	}
	list, err = profiles()
	if err != nil || len(list) != 1 || !list[0].matches(customDefault) {
		t.Fatal("lost customized default", list, err)
	}
}

func TestDeleteAgentsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	t.Setenv("APLA_WORKSPACE", workspace)
	for _, name := range []string{"Custom one", "Custom two"} {
		if err := saveProfile(profile{name, "my-cli", []string{"--acp"}}); err != nil {
			t.Fatal(err)
		}
	}
	const exercise = `
const previous = attachments.mounted
let host
attachments.mounted = function(){ host=this; previous.call(this) }
;(async()=>{
 const el=s=>document.querySelector(s)
 const check=(ok,msg)=>{if(!ok)throw Error(msg)}
 const wait=async fn=>{for(let i=0;i<300;i++){if(fn())return;await new Promise(r=>setTimeout(r,15))}throw Error(fn.toString()+' '+document.body.innerText)}
 await wait(()=>host?.workspace && !host.pending)
 host.selected='Custom one'; host.connected='Custom one'; host.thread='test-thread'; host.draft='保留草稿'
 await host.$nextTick(); el('.model').click(); await wait(()=>el('.selector')); el('.selector').click()
 await wait(()=>el('.clear-agents'))
 check(!el('[title="删除 SolCode"]') && el('[title="删除 Custom one"]'),'wrong delete actions')
 el('[title="删除 Custom one"]').click();await wait(()=>el('.agent-removal[open]'))
 check(el('.agent-removal ul').textContent==='Custom one','wrong profile')
 el('.agent-removal button').click();await wait(()=>!el('.agent-removal'))
 check(host.agents.length===3,'cancel removed a profile')
 el('.clear-agents').click(); await wait(()=>el('.agent-removal[open]'))
 check(el('.agent-removal ul').textContent==='Custom oneCustom two','wrong clear targets')
 el('.agent-removal .remove-agent').click(); await wait(()=>!el('.agent-removal'))
 check(host.agents.length===1 && host.agents[0].name==='SolCode' && !el('.clear-agents'),'clear failed')
 check(host.thread==='test-thread' && host.selected==='Custom one' && host.connected==='Custom one' && host.draft==='保留草稿' && !el('.send').disabled,'live chat disrupted')
 host.dead=true;await host.$nextTick();check(el('.send').disabled,'deleted profile available for reconnect')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "335,540", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		switch m {
		case "chat.info":
			info, err := (&chat{workspace: workspace}).call(t.Context(), m, params{})
			if err != nil {
				return nil, err
			}
			delete(info.(map[string]any), "preferred")
			return json.Marshal(info)
		case "chat.deleteAgents":
			return settingsRPC(m, raw)
		}
		return json.RawMessage("{}"), nil
	})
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
 check(document.querySelectorAll('.profile').length===1 && el('[name=name]').value==='SolCode' && el('[name=command]').value==='solcode' && el('textarea').value==='--acp','default agent')
 input('command','demo-cli');el('.add').click();await wait(()=>!el('[name=name]').value)
 const missing='apla-uninstalled-settings-fixture-394873'
 input('name','SolCode');input('command',missing);await wait(()=>el('footer [role=alert]'))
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
 el('footer button[type=button]').click();await wait(()=>el('[name=command]').value==='solcode')
 input('command','updated-cli');await wait(()=>!el('.primary').disabled);el('.primary').click()
 await wait(()=>el('.profile[aria-current=true] small').textContent==='updated-cli')
 check(!el('footer .remove-agent'),'default can be removed')
 el('.clear-agents').click();await wait(()=>el('.agent-removal[open]'))
 check(el('.agent-removal ul').textContent==='Local agent','protected default in clear list')
 el('.agent-removal button').click();await wait(()=>!el('.agent-removal'))
 check(document.querySelectorAll('.profile').length===2,'cancelled clear removed profiles')
 input('name','Disposable');await wait(()=>!el('.primary').disabled);el('.primary').click()
 await wait(()=>el('.profile[aria-current=true] b')?.textContent==='Disposable')
 el('footer .remove-agent').click();await wait(()=>el('.agent-removal[open]'))
 check(el('.agent-removal li').textContent==='Disposable','wrong removal target')
 el('.agent-removal .remove-agent').click();await wait(()=>!el('.agent-removal'))
 check(document.querySelectorAll('.profile').length===2 && el('[name=name]').value==='SolCode','wrong selection after removal')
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
				if m == "chat.save" || m == "chat.deleteAgents" {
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

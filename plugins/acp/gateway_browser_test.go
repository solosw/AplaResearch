package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func TestGatewayBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
const mounted=attachments.mounted
let host
attachments.mounted=function(){ host=this; mounted.call(this) }
;(async()=>{
 const el=s=>document.querySelector(s), field=name=>el('.gateway [name='+name+']')
 const check=(ok,msg)=>{if(!ok)throw Error(msg)}
 const until=async(f,msg)=>{for(let i=0;i<180;i++){if(f())return;await new Promise(r=>setTimeout(r,12))}throw Error(msg)}
 const click=async s=>{await until(()=>el(s) && !el(s).disabled,s);el(s).click();await host.$nextTick()}
 const set=async(name,value)=>{
   const input=field(name); input.value=value
   input.dispatchEvent(new Event(input.tagName==='SELECT'?'change':'input',{bubbles:true}));await host.$nextTick()
 }
 await until(()=>host?.workspace && !host.pending,'mount')
 const dark=innerWidth<340, fg=dark?'#e9e9ee':'#202025', bg=dark?'#242428':'#ffffff'
 for(const [name,value] of Object.entries({'menu-background':bg,'menu-foreground':fg,'input-background':bg,'input-foreground':fg})) {
   document.documentElement.style.setProperty('--vscode-'+name,value)
 }
 host.thread='sample';host.revision=12;host.autoApprove=false;host.draft='保留草稿';host.messages=[{kind:'user',text:'原消息'}];host.connected='Local'
 const rpc=host.call, calls=[]
 host.call=async(name,data)=>{
   calls.push(name)
   if(name==='gatewayModels') {
     const {provider,revision}=JSON.parse(data.value)
     check(provider.id===field('provider').value && typeof revision==='string' && !('catalog' in provider),'discovery contract')
     if(provider.apiKey==='failed-fetch')throw Error('拉取失败 failed-fetch')
     if(provider.apiKey!=='test-only')throw Error('wrong provider key')
     return {models:['demo','demo-fast','demo','vector','long-id-'.repeat(24)]}
   }
   return rpc(name,data)
 }
 const count=name=>calls.filter(n=>n===name).length
 const open=async()=>{await click('.extras');await click('.gateway-link');await until(()=>field('model'),'load settings')}
 const save=async()=>{await click('.gateway .primary');await until(()=>!el('.gateway') && !host.pending,'save or reconnect failed')}
 const refused=async text=>{
   const n=count('saveGateway'); await click('.gateway .primary')
   check(el('.gateway [role=alert]')?.textContent.includes(text) && count('saveGateway')===n,'validation '+text)
 }
 const layout=()=>{
   const panel=el('.gateway'), r=panel.getBoundingClientRect()
   check(r.left>=0 && r.right<=innerWidth+1 && r.top>=0 && r.bottom<=innerHeight+1,'dialog clipped')
   for (const box of [panel,el('.gateway-body'),el('.gateway fieldset')]) check(box.scrollWidth<=box.clientWidth+1,'horizontal overflow '+box.className)
   const button=el('.gateway .primary');button.scrollIntoView({block:'nearest'})
   const rect=button.getBoundingClientRect(); check(rect.top>=0 && rect.bottom<=innerHeight,'save clipped')
 }
 await click('.extras');await click('.gateway-link')
 await until(()=>el('.gateway [role=alert]')?.textContent.includes('读取失败'),'load error')
 await click('.gateway .primary');await until(()=>field('enabled'),'retry load')
 layout()
 check(getComputedStyle(field('provider')).color!==getComputedStyle(field('provider')).backgroundColor,'provider text contrast')
 check(el('.gateway').innerText.includes('当前内核的全部工作区') && !el('.gateway').innerText.includes(host.workspace) && el('.gateway').innerText.includes('明文'),'scope and storage notice')
 check(field('apiKey').type==='password' && !field('apiKey').value && !field('clearKey'),'initial credential state')
 check(field('enabled').checked,'gateway not enabled on first setup');await refused('Base URL')
 for(const invalid of ['ftp://remote.invalid','http://user@host.invalid','http://host.invalid:99999','https://user@host.invalid','https://host.invalid?key','https://host.invalid#hash']){
   await set('baseURL',invalid);await refused('HTTPS')
 }
 await set('baseURL','http://127.0.0.1:1234/v1');await refused('模型 ID')
 const add=async id=>{await set('model',id);await click('.gateway .add-model')}
 const roleTab=()=>click('.gateway .tabs button:last-child')
 const providersTab=()=>click('.gateway .tabs button:first-child')
 const rows=()=>[...document.querySelectorAll('.gateway-model')]
 const first=field('provider').value
 check(/^[a-zA-Z0-9_-]+$/.test(first),'invalid provider ID')
 await set('providerName','Alpha');await set('client','responses');check(!field('upstream'),'direct protocol')
 await click('.gateway-modes button:last-child');layout()
 check(field('upstream').value==='openai','conversion default')
 await set('client','openai');check(field('upstream').value==='responses','conversion must stay distinct')
 await set('upstream','anthropic');await set('baseURL','https://host.invalid/v1/responses');await refused('上游协议')
 await set('baseURL','http://192.168.1.20:8080/v1/messages');await set('apiKey','failed-fetch')
 check(el('.gateway').innerText.includes('HTTP 会明文传输'),'HTTP warning missing')
 await click('.fetch-models'); await until(()=>el('.gateway [role=alert]')?.textContent.includes('拉取失败'),'failed discovery')
 check(!el('.gateway').textContent.includes('failed-fetch'),'failed discovery leaked key')
 await set('apiKey','test-only');await click('.fetch-models');await until(()=>rows().length===4,'discovery or deduplication');layout()
 await set('search','DEMO');check(rows().length===2,'model filter')
 await click('.gateway-model input[value=demo]');await click('.gateway-model input[value=demo-fast]')
 await set('search','vector');await click('.gateway-model input[value=vector]');await click('.gateway-model [name=forChat]')
 await set('search','');check(rows().filter(r=>r.querySelector('input').checked).length===3,'selection lost during search')
 await click('.gateway-model input[value=demo-fast]');check(!el('.gateway-model input[value=demo-fast]').checked,'deselect model')
 await click('.gateway-model input[value=demo-fast]')
 await click('.add-provider');const second=field('provider').value
 check(first!==second && !field('apiKey').value && !rows().length,'provider drafts mixed')
 await set('providerName','Alpha');await refused('重复');await set('providerName','Beta')
 await set('baseURL','https://beta.invalid');await set('apiKey','beta-key');await set('client','openai')
 await add('demo');await add('draw:1');await add('draw:1');check(rows().length===2,'manual model rows: '+rows().map(r=>r.innerText).join(','))
 await click('.gateway-model:last-child [name=forChat]');await add('embed-2')
 await click('.gateway-model:last-child [name=forChat]');layout()
 await set('provider',first);check(field('apiKey').value==='test-only' && rows().length===4 && field('upstream').value==='anthropic','lost first provider')
 await roleTab();layout()
 check(field('chat').options.length===4 && field('chat').value===first+':demo','service model in chat list or wrong default')
 check(field('image').options.length===7,'service-only model unavailable')
 for (const [role,hint] of Object.entries({fast:'会话摘要和整理记忆',jev:'System One',embedding:'OpenAI /embeddings',image:'OpenAI Images'})) {
   check(field(role).closest('label').querySelector('small')?.innerText.includes(hint),'missing usage hint '+role)
 }
 const roles={chat:second+':demo',fast:first+':demo-fast',jev:first+':demo',embedding:second+':embed-2',image:second+':draw:1'}
 for(const [role,value] of Object.entries(roles)) await set(role,value)
 await providersTab()
 host.busy=true;await host.$nextTick();check(el('.gateway .primary').disabled,'busy save')
 host.busy=false;await host.$nextTick();await set('providerName','fail');await click('.gateway .primary')
 await until(()=>el('.gateway [role=alert]')?.textContent.includes('保存失败'),'save error')
 check(!el('.gateway').textContent.includes('test-only') && !count('reset'),'failed save reconnected or leaked key')
 await set('providerName','Renamed');await click('.add-provider')
 await set('apiKey','only-key');await refused('Base URL');await set('apiKey','');await save()
 check(count('connect')===1 && count('reset')===1 && host.connected==='Local' && !host.dead,'SolCode reconnect')
 check(host.thread==='sample' && host.revision===12 && !host.autoApprove && host.draft==='保留草稿' && host.messages[0].text==='原消息' && !count('send'),'history or draft changed')
 await open();check(field('baseURL').value==='http://192.168.1.20:8080/v1/messages','HTTP address lost on save')
 check(field('client').value==='openai' && field('upstream').value==='anthropic' && field('clearKey') && !field('apiKey').value,'read back redacted settings')
 check(field('provider').options.length===2 && field('providerName').value==='Renamed' && field('provider').value===first && rows().length===3,'renamed provider or model selection not persisted')
 await roleTab();for(const [role,value] of Object.entries(roles))check(field(role).value===value,'role not persisted '+role)
 await set('fast',''); await providersTab();await set('provider',second)
 check(field('clearKey') && !field('apiKey').value,'second key not redacted')
 await click('.delete-provider');check(el('.gateway .primary').disabled,'delete requires confirmation')
 await click('.gateway-delete button');check(field('provider').value===second,'delete cancellation')
 await click('.delete-provider');await click('.gateway-delete .failed');check(field('provider').value===first,'provider delete')
 await roleTab();check(!field('image').value && !field('embedding').value && !field('fast').value && field('chat').value===first+':demo','stale role bindings')
 await providersTab();await set('baseURL','https://new.invalid');await refused('重新填写')
 const requests=count('gatewayModels');await click('.fetch-models');check(count('gatewayModels')===requests,'model discovery sent old key to new upstream')
 await click('.gateway [name=clearKey]');check(field('apiKey').disabled,'clear and replace are exclusive')
 await click('.gateway-modes button:first-child');await set('client','responses');await save()
 check(count('connect')===2 && count('reset')===2,'direct reconnect')
 host.profile.command='another';host.profile.args=['--acp']
 await open();check(!field('clearKey') && !field('upstream') && field('client').value==='responses','cleared key or direct mode')
 await set('apiKey','replacement');await save();await open();await set('apiKey','   ');await set('baseURL','https://new.invalid/');await save()
 await open();await set('baseURL','http://[::1]:8800/v1');await set('apiKey','new-key');await save()
 check(count('connect')===2 && count('reset')===2,'unrelated Agent reset')
 host.profile.command='/opt/bin/solcode';host.profile.args=['--version']
 await open();check(field('clearKey') && !field('apiKey').value,'blank did not retain key')
 await click('.gateway [name=enabled]');await save()
 check(count('connect')===2,'non ACP SolCode reset')
 host.profile.args=['acp'];await open();check(!field('enabled').checked,'gateway re-enabled after opt-out')
 await click('.gateway [name=clearKey]');await click('.delete-provider');await click('.gateway-delete .failed');await save()
 check(count('connect')===3 && count('reset')===3,'disabled save without required fields')
 await open();await set('apiKey','discard');await click('.gateway [title="关闭模型网关"]')
 check(!el('.gateway') && document.activeElement===host.$refs.input,'close focus')
 await open();check(!field('apiKey').value,'unsaved secret retained')
 field('model').dispatchEvent(new KeyboardEvent('keydown',{bubbles:true,cancelable:true,key:'Escape'}));await host.$nextTick()
 check(!el('.gateway') && !count('send') && count('connect')===3,'escape')
 host.profile.args=['--acp']
 host.call=async(name,data)=>{if(name==='connect')throw Error('重连失败');return rpc(name,data)}
 await open();await save()
 check(host.dead && host.error.includes('重连失败') && host.draft==='保留草稿' && host.thread==='sample','reconnect error lost draft')
})().then(()=>apla.call('test.done',{ok:true})).catch(e=>apla.call('test.done',{error:String(e)}))
`
	for _, size := range []string{"238,540", "740,230"} {
		t.Run(size, func(t *testing.T) {
			retry := true
			t.Chdir(t.TempDir())
			workspace := t.TempDir()
			runChatBrowser(t, browser, size, source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
				var p params
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				switch method {
				case "chat.info":
					return json.Marshal(map[string]any{"workspace": workspace, "agents": []profile{{Name: "Local", Command: `C:\Tools\SolCode.exe`, Args: []string{"-acp"}}}})
				case "chat.gateway", "chat.saveGateway":
					if retry {
						retry = false
						return nil, errors.New("读取失败")
					}
					if method == "chat.saveGateway" {
						var next map[string]any
						if err := json.Unmarshal([]byte(p.Value), &next); err != nil {
							return nil, err
						}
						if p.Folder != workspace || len(next) != 8 {
							return nil, errors.New("保存字段错误")
						}
						for _, rawProvider := range next["providers"].([]any) {
							provider := rawProvider.(map[string]any)
							if provider["name"] == "fail" {
								return nil, errors.New("保存失败 test-only")
							}
							if provider["clearKey"] == true && provider["apiKey"] != "" {
								return nil, errors.New("清除时携带了密钥")
							}
						}
					}
					result, err := gatewaySettings(workspace, p, method == "chat.saveGateway")
					if err != nil {
						return nil, err
					}
					encoded, err := json.Marshal(result)
					if bytes.Contains(encoded, []byte("apiKey")) {
						return nil, errors.New("返回了密钥字段")
					}
					return encoded, err
				case "chat.connect":
					if p.Thread != "sample" || p.Revision != 12 || p.Agent.Name != "Local" {
						return nil, errors.New("重连状态错误")
					}
					return json.RawMessage(`{"after":1}`), nil
				case "chat.poll":
					return json.RawMessage(`{"events":[{"kind":"ready","text":"Local"}],"busy":false,"after":2}`), nil
				}
				return json.RawMessage("{}"), nil
			})
		})
	}
}

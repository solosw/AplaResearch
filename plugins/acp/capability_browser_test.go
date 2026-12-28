package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestActiveChatBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let host
const mount=attachments.mounted
attachments.mounted=function(){host=this;mount.call(this)}
;(async()=>{
 const el=s=>document.querySelector(s)
 const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+document.body.innerText)}
 const until=async f=>{for(let i=0;i<250;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
 await until(()=>el('.mode')&&!el('.mode').disabled)
 check(!host.autoApprove && !host.thread,'handshake granted approval or created a thread')
 host.draft='保留草稿'
 const approval=()=>el('.approval')?.getAttribute('aria-checked')
 check(approval()==='false','unexpected default authorization')
 el('.approval').click();await until(()=>approval()==='true')
 el('.mode').click();await until(()=>el('.choices button'))
 check(!el('.choosing .actions'),'extra mode confirmation')
 el('.choices button:first-child').click();await until(()=>!el('.choosing'))
 el('.mode').click();await until(()=>el('.choices button:last-child'))
 el('.choices button:last-child').click();await until(()=>el('.mode span').textContent==='Bypass'&&!host.pending)
 check(approval()==='true','mode switch revoked independent approval')
 host.receive({kind:'config',config:[]})
 el('.approval').click();await until(()=>approval()==='false')
 el('.approval').click();await until(()=>approval()==='true')
 host.busy=true;host.elapsed=3
 host.receive({kind:'user',text:'检查'})
 host.receive({kind:'plan',entries:[{content:'检查依赖',status:'completed'},{content:'运行测试',status:'in_progress'}]})
 host.receive({kind:'subagent',id:'worker',status:'in_progress',text:'检查依赖',detail:'读取配置'})
 await until(()=>el('.activity .worker'))
 check(el('.activity summary').textContent.includes('运行测试') && el('.activity summary').textContent.includes('1/2'),'plan missing')
 el('.activity summary').click();await until(()=>el('.activity details').open)
 el('.worker').click();await until(()=>el('article.subagent details').open)
 host.receive({kind:'subagent',id:'worker',status:'completed',detail:'完成'})
 await until(()=>!el('.worker') && el('article.subagent .completed'))
 host.finish();await host.refreshOptions()
 await until(()=>host.dead)
 await until(()=>host.connected&&!host.dead&&!host.pending)
 check(!host.autoApprove&&host.draft==='保留草稿'&&!el('.activity'),'reconnect leaked approval or dropped draft')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	var mu sync.Mutex
	connections, configured := 0, false
	runChatBrowser(t, browser, "320,550", source("standalone-window", "")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch m {
		case "chat.info":
			return json.RawMessage(`{"workspace":"/work","preferred":"Local","agents":[{"name":"Other"},{"name":"Local"}]}`), nil
		case "chat.extensions":
			return json.RawMessage("{}"), nil
		case "chat.connect":
			connections++
			if p.Agent.Name != "Local" || connections > 2 || p.Text != "" {
				t.Error("unexpected connect", p)
			}
			return json.RawMessage(`{"after":0}`), nil
		case "chat.configure":
			if configured || p.ID != "mode" || p.Value != "bypass" || p.AutoApprove {
				t.Error("unexpected configure", p)
			}
			configured = true
		case "chat.reset":
			configured = false
		case "chat.poll":
			if !p.Refresh {
				return json.Marshal(map[string]any{"events": []event{}, "after": p.After, "dead": configured})
			}
			mode := sessionOption{ID: "mode", Category: "mode", CurrentValue: "opaque", Options: []sessionChoice{{Name: "自定义", Value: "opaque"}, {Name: "Bypass", Value: "bypass"}}}
			if configured {
				mode.CurrentValue = "bypass"
			}
			return json.Marshal(map[string]any{"after": p.After + 2, "events": []event{{Kind: "ready", Text: "solcode"}, {Kind: "config", Config: []sessionOption{mode}}}})
		default:
			return nil, errors.New("unexpected RPC: " + m)
		}
		return json.RawMessage("true"), nil
	})
}

func TestChatExtensionsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	browserHome := os.Getenv("HOME")
	workspace, _ := extensionFixture(t)
	extensionFixtureFile(t, workspace, ".agents/skills/demo/SKILL.md", "---\nname: demo\ndescription: skill demo\n---\nExample skill")
	first := reviewTurn(t, workspace, params{}, func() { reviewWrite(t, workspace, "file.txt", "one\n") })
	second := reviewTurn(t, workspace, first, func() {
		reviewWrite(t, workspace, "file.txt", "<script>two\n")
		reviewWrite(t, workspace, "other.txt", "keep")
	})
	thread := second.Thread
	const exercise = `
;(async()=>{
 const el=s=>document.querySelector(s), all=s=>[...document.querySelectorAll(s)]
 const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+document.body.innerText)}
 const until=async f=>{for(let i=0;i<200;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
 const click=async s=>{try {await until(()=>el(s)&&!el(s).disabled)} catch(e){throw Error(s+' '+e)} el(s).click()}
 const write=(s,text)=>{const e=el(s);e.value=text;e.dispatchEvent(new Event('input',{bubbles:true}))}
 const tab=async name=>{all('.tabs button').find(b=>b.textContent===name).click();await until(()=>el('.tabs [aria-pressed=true]').textContent===name)}
 await click('.extras');await click('.extensions-link')
 await until(()=>el('[name=prompt]'));write('[name=prompt]','中文回答')
 await click('[name=override]');await click('[name=skillCatalog]')
 await tab('/ 命令');await click('.extensions .quiet');await until(()=>el('[name=template]'))
 write('[name=command-name]','review');write('[name=template]','检查 $ARGUMENTS')
 await tab('MCP');await click('.extensions .quiet');await until(()=>el('[name=command]'))
 write('[name=server-name]','docs');write('[name=command]','demo-stdio');write('[name=args]','--stdio')
 await until(()=>el('.extensions .primary').disabled)
 await click('.trust input');await until(()=>!el('.extensions .primary').disabled)
 write('[name=args]','--stdio\nfile name');await until(()=>!el('.trust input').checked)
 await click('.extensions .quiet');await until(()=>all('[name=transport]').length===2)
 const remote=all('[name=transport]')[1];remote.value='sse';remote.dispatchEvent(new Event('change'))
 await until(()=>el('[name=url]'));write('.extension-row:nth-of-type(2) [name=server-name]','docs-sse')
 write('[name=url]','http://example.invalid');await click('.trust input');await click('.extensions .primary')
 await until(()=>el('.extensions [role=alert]')?.textContent.includes('HTTPS'))
 write('[name=url]','http://127.0.0.1:54321/sse');await click('.trust input');await click('.extensions .primary');await until(()=>!el('.extensions'))
 await until(()=>el('.connected')&&!el('.connect'))
 await click('.extras');await click('.tools-menu button');await click('.skills [aria-pressed=false]')
 await until(()=>el('.skill-chips')?.textContent.includes('demo'))
 write('.composer textarea','/');await until(()=>all('.commands button').length===3)
 check(el('.commands').textContent.includes('/review') && el('.commands').textContent.includes('/native'),'missing commands')
 write('.composer textarea','/rev');await until(()=>all('.commands button').length===1);await click('.commands button')
 await until(()=>el('.composer textarea').value==='/review ');write('.composer textarea','/review app')
 await click('.send');await until(()=>el('.open-changes')&&!el('.skill-chips'))
 check(all('article.subagent').length===2&&el('.child .lineage').textContent.includes('Worker')&&el('article.subagent').textContent.includes('onetwo')&&el('.subagent .completed'),'lost child session')
 await click('article.subagent summary');check(el('.subagent details').open,'cannot expand child')
 await until(()=>el('.review-bar')?.textContent.includes('已更改 2 个文件'))
 check(el('.review-bar .added').textContent==='+2' && el('.review-bar .deleted').textContent==='−1','wrong file counts')
 await click('.review-bar');await click('.changes .file')
 await until(()=>el('.diff .added'));check(!el('.diff script')&&el('.diff').textContent.includes('+<script>two')&&el('.diff').textContent.includes('-one'),'bad diff')
 if(el('.undo')){
   await click('.undo');await click('.changes .actions button:first-child');await click('.undo');await click('.undo-confirm')
   await until(()=>el('.changes').textContent.includes('已撤销'))
 }
 await click('.diff-path');await click('[title="other.txt"]');await click('.keep')
 await until(()=>el('.changes').textContent.includes('已保留'))
 const round=el('.round select');round.value='1';round.dispatchEvent(new Event('change'))
 await until(()=>el('.changes .file')?.textContent.includes('新增'));await click('.changes .file');await until(()=>el('.diff')?.textContent.includes('+one'))
 check(!el('.diff').textContent.includes('two')&&!el('.undo')&&!el('.keep'),'stale diff or controls')
 await click('[title=关闭文件变更]');await click('[title=对话历史]');await click('.record')
 await until(()=>el('article.subagent')?.textContent.includes('restored'))
 check(all('article.subagent').length===1 && el('article.plan').textContent.includes('1/1'),'history state missing')
 check(el('#error').hidden,'Vue runtime error')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "360,650", source("standalone-window", "")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch m {
		case "chat.info":
			return json.Marshal(map[string]any{"agents": []profile{{Name: "Demo"}}, "preferred": "Demo", "workspace": workspace})
		case "chat.extensions", "chat.saveExtensions":
			result, err := extensions(workspace, p, m == "chat.saveExtensions")
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		case "chat.connect":
			return json.RawMessage(`{"after":0}`), nil
		case "chat.send":
			msg, err := extensionPrompt(workspace, p)
			if err != nil || p.Text != "/review app" || !strings.Contains(msg, "中文回答") || !strings.Contains(msg, "Example skill") || !strings.Contains(msg, "检查 app") {
				t.Errorf("expanded prompt %q: %v", msg, err)
			}
			return json.Marshal(map[string]any{"thread": thread, "revision": 2, "after": 2})
		case "chat.poll":
			if p.Thread == "other" {
				return json.RawMessage(`{"busy":false,"after":1,"events":[{"kind":"ready","text":"Demo"}]}`), nil
			}
			if p.Thread == "" {
				if p.After == 0 {
					return json.RawMessage(`{"busy":false,"after":1,"events":[{"kind":"ready","text":"Demo"}]}`), nil
				}
				return json.RawMessage(`{"busy":false,"after":2,"events":[{"kind":"commands","commands":[{"name":"native"}]}]}`), nil
			}
			return json.RawMessage(`{"busy":false,"after":3,"events":[{"kind":"subagent","id":"a","text":"Worker","detail":"one"},{"kind":"subagent","id":"a","detail":"two","status":"completed"},{"kind":"subagent","id":"b","parentId":"a","detail":"nested","text":"Tester"}]}`), nil
		case "chat.changes", "chat.reviewChange":
			result, err := (&chat{workspace: workspace}).call(t.Context(), m, p)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		case "chat.history":
			return json.RawMessage(`[{"id":"other","title":"older","agent":"Demo","updated":1700000000000}]`), nil
		case "chat.read":
			return json.RawMessage(`{"title":"older","agent":"Demo","revision":1,"messages":[{"kind":"user","text":"check"},{"kind":"subagent","id":"a","text":"Worker","detail":"re"},{"kind":"subagent","id":"a","detail":"stored"},{"kind":"plan","entries":[{"content":"do","status":"completed"}]}]}`), nil
		case "chat.reset":
			return json.RawMessage("true"), nil
		default:
			return nil, errors.New("unexpected RPC: " + m)
		}
	}, "HOME="+browserHome)
	wantText := "one\n"
	if runtime.GOOS == "windows" {
		wantText = "<script>two\n"
	}
	for path, want := range map[string]string{"file.txt": wantText, "other.txt": "keep"} {
		data, err := os.ReadFile(filepath.Join(workspace, path))
		if err != nil || string(data) != want {
			t.Errorf("review %s: %s %v", path, data, err)
		}
	}
	cfg, err := loadExtensions(workspace, "Demo")
	if err != nil || !cfg.Override || !cfg.SkillCatalog || len(cfg.MCPServers) != 2 || cfg.MCPServers[1].Type != "sse" || strings.Join(cfg.MCPServers[0].Args, "|") != "--stdio|file name" {
		t.Errorf("wrong MCP arguments %+v: %v", cfg, err)
	}
}

func TestCapabilityBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
;(async()=>{
 const el=s=>document.querySelector(s), all=s=>[...document.querySelectorAll(s)]
 const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+innerWidth+'x'+innerHeight+' '+document.body.innerText)}
 const until=async f=>{for(let i=0;i<250;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
 const box=()=>el('.composer textarea')
 const type=text=>{box().value=text;box().dispatchEvent(new Event('input'))}
 const key=key=>box().dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true}))
 function fits(s){const b=el(s).getBoundingClientRect();check(b.width>0&&b.height>0&&b.left>=0&&b.right<=innerWidth&&b.top>=0&&b.bottom<=innerHeight,'clipped '+s)}
 await until(()=>el('.connected')&&!el('.mode').disabled)
 for (const s of ['.mode','.model','.usage','.selector']) fits(s)
 type('草稿');el('.mode').click()
 await until(()=>el('.menu-title')?.textContent.includes('模式'))
 await until(()=>el('.usage span').textContent==='0%')
 check(!el('.choosing .actions'),'mode requires confirmation')
 fits('.approval');fits('.choices')
 check(el('.choices').clientHeight>=20,'no room for choices')
 el('.session-options button[aria-pressed=false]').click()
 await until(()=>el('.mode span').textContent==='计划'&&!el('.mode').disabled)
 el('.usage').click();await until(()=>el('.context-detail')?.textContent.includes('0 / 100 tokens'));fits('.context-detail')
 el('.usage').click()
 check(box().value==='草稿'&&!el('article'),'connect consumed draft')
 for (const s of ['.options','.selector','.send','.composer textarea']) fits(s)
 if(innerWidth<=340){
   el('.top-toggle').click(); await until(()=>el('.top-actions.expanded')); fits('.top-actions'); fits('[title="新窗口"]')
   el('.top-toggle').click(); await until(()=>!el('.top-actions.expanded'))
 }
 for(const s of ['.mode','.model','.usage','.selector','.mode span','.model span']) fits(s)
 check(el('.bar').scrollWidth<=el('.bar').clientWidth,'toolbar overflow')
 el('.approval').click();await until(()=>el('.approval').getAttribute('aria-checked')==='true')
 el('.selector').click();await until(()=>all('.item').length===2)
 all('.item button:first-child')[1].click()
 await until(()=>el('.selector').textContent.includes('Other')&&el('.options')&&!el('.options').disabled)
 check(el('.mode span').textContent==='默认'&&el('.usage span').textContent==='上下文'&&box().value==='草稿','agent leaked session state')
 check(el('.approval').getAttribute('aria-checked')==='false','agent inherited approval')
 for(let i=0;i<2;i++){
  await until(()=>el('.options')&&!el('.options').disabled)
  if (!i) {
   el('.options').click();await until(()=>el('.session-options b'));fits('.session-options')
   check(all('.session-options b').map(b=>b.textContent).join(',')==='模式,模型,推理强度','config names')
  }
  el('.model').click();await until(()=>el('.menu-title')?.textContent.includes('模型'));fits('.session-options')
  el('[aria-pressed=false]').click()
  await until(()=>!el('.choosing .primary').disabled);el('.choosing .primary').click()
  if (!i) {
    await until(()=>el('.alert')?.textContent.includes('选择失败'))
    check(el('.model').textContent.includes('First'),'optimistic config')
  }
 }
 await until(()=>el('.model')?.textContent.includes('Second')&&!el('.options').disabled)
 check(!el('.alert'),'stale error')
 el('.approval').click();await until(()=>el('.approval').getAttribute('aria-checked')==='true')
 type('/');await until(()=>all('.commands button').length===2);fits('.commands')
 check(el('.commands').getBoundingClientRect().bottom<=box().getBoundingClientRect().top,'completion covered the input')
 key('ArrowDown');key('Tab');await until(()=>box().value==='/review ')
 type('/rev');await until(()=>all('.commands button').length===1);key('Enter');await until(()=>box().value==='/review ')
 check(!el('article.user'),'completion sent text')
 type('/review example');await until(()=>!el('.send').disabled);el('.send').click()
 await until(()=>el('.permission pre'))
 check(el('.permission pre').textContent==='requested file','permission details')
 check(el('.usage span').textContent==='25%'&&el('.usage').title.includes('100'),'usage')
 check(all('article.plan').length===1&&el('article.plan').textContent.includes('1/2'),'plan updates')
 check(all('article.tool').length===1&&el('article.tool').textContent.includes('检查')&&el('article.tool .completed'),'tool update lost title')
 el('article.tool summary').click()
 check(el('article.tool pre').textContent.includes('+ <script>')&&!el('article.tool script'),'unsafe diff')
 type('next');key('Enter');await until(()=>el('.queue')?.textContent.includes('next'))
 el('.queue [title=移回输入框]').click();await until(()=>!el('.queue')&&box().value==='next');key('Enter')
 await until(()=>el('.queue'));type('later draft')
 check(el('.permission .primary').disabled,'preselected approval')
 el('.permission input').click();await until(()=>el('.permission .chosen')&&!el('.permission .primary').disabled)
 fits('.permission .primary');el('.permission .primary').click();await until(()=>!el('.permission')&&!el('.options').disabled&&all('article.user').length===2)
 check(box().value==='later draft'&&!el('.queue')&&el('article.text').textContent==='done','queued turn did not preserve draft')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	for _, size := range []string{"215,510", "720,185", "318,614", "356,690"} {
		t.Run(size, func(t *testing.T) {
			var mu sync.Mutex
			var connected string
			var authorized bool
			var cursor int
			runChatBrowser(t, browser, size, source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
				mu.Lock()
				defer mu.Unlock()
				var p params
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				switch m {
				case "chat.info":
					return json.RawMessage(`{"workspace":"/work","preferred":"Demo","agents":[{"name":"Demo"},{"name":"Other"}]}`), nil
				case "chat.extensions":
					return json.RawMessage(`{"commands":[],"skills":[],"mcpServers":[],"prompt":""}`), nil
				case "chat.reset":
					connected = ""
					cursor = 0
				case "chat.connect":
					if connected != "" || p.Thread != "" {
						t.Error("connected without reset")
					}
					connected = p.Agent.Name
					return json.RawMessage(`{"after":0}`), nil
				case "chat.configure":
					if connected == "Demo" && p.ID == "mode" && p.Value == "plan" && p.After == 2 && !p.AutoApprove {
						cursor = p.After
						break
					}
					if p.After != cursor || p.ID != "model" || p.Value != "second" || connected != "Other" {
						t.Error("invalid setting", p)
					}
				case "chat.send":
					if !p.AutoApprove {
						t.Error("approval missing from prompt")
					}
					if cursor == 5 {
						if !authorized || p.Thread != "demo" || p.Revision != 1 || p.Text != "next" || p.After != cursor {
							t.Error("wrong queued message", p)
						}
						return json.RawMessage(`{"after":5,"thread":"demo","revision":2}`), nil
					}
					if p.After != cursor || p.Text != "/review example" || p.Agent.Name != connected {
						t.Error("wrong prompt", p)
					}
					return json.RawMessage(`{"after":3,"thread":"demo","revision":1}`), nil
				case "chat.changes":
					if p.Action != "summary" {
						t.Error(p.Action)
					}
					return json.RawMessage(`{"count":0}`), nil
				case "chat.permission":
					if p.ID != "request" || p.Text != "once" || authorized {
						t.Error("wrong permission", p)
					}
					authorized = true
				case "chat.poll":
					if !p.Refresh {
						if connected == "Demo" && p.After == 1 {
							return json.RawMessage(`{"after":2,"events":[{"kind":"usage","used":0,"size":100}]}`), nil
						}
						return json.Marshal(map[string]any{"after": p.After, "events": []event{}})
					}
					if p.After != cursor {
						t.Error("bad cursor", p.After, cursor)
					}
					var events string
					busy := false
					switch cursor {
					case 0, 2:
						mode, value := "default", "first"
						if cursor == 2 && connected == "Demo" {
							mode = "plan"
						} else if cursor == 2 {
							value = "second"
						}
						events = `[{"kind":"ready","text":"Demo"},{"kind":"commands","commands":[{"name":"run"},{"name":"review","hint":"file"}]},{"kind":"config","config":[{"id":"mode","category":"mode","currentValue":"` + mode + `","options":[{"name":"默认","value":"default"},{"name":"计划","value":"plan"}]},{"id":"model","category":"model","currentValue":"` + value + `","options":[{"name":"First","value":"first"},{"name":"Second","value":"second"}]},{"id":"effort","category":"thought_level","currentValue":"high","options":[{"name":"高","value":"high"}]}]}]`
					case 1:
						events = `[{"kind":"config_error","text":"选择失败"}]`
					case 3:
						busy = true
						events = `[{"kind":"usage","used":25,"size":100},{"kind":"plan","entries":[{"content":"inspect","status":"pending"}]},{"kind":"tool","id":"1","text":"检查","detail":"+ <script>","status":"pending"},{"kind":"tool","id":"1","status":"completed"},{"kind":"plan","entries":[{"content":"inspect","status":"completed"},{"content":"report","status":"in_progress"}]},{"kind":"permission","id":"request","text":"read","detail":"requested file","options":[{"name":"允许一次","id":"once"}]}]`
					case 5:
						events = `[{"kind":"text","text":"followup"},{"kind":"done","text":"end_turn"}]`
					case 4:
						if !authorized {
							return json.RawMessage(`{"busy":true,"after":4,"events":[]}`), nil
						}
						events = `[{"kind":"text","text":"done"},{"kind":"done","text":"end_turn"}]`
					default:
						return nil, errors.New("unexpected poll")
					}
					cursor++
					return json.Marshal(map[string]any{"after": cursor, "events": json.RawMessage(events), "busy": busy})
				default:
					return nil, errors.New("unexpected RPC")
				}
				return json.RawMessage("true"), nil
			})
		})
	}
}

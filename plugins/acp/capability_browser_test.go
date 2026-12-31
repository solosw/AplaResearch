package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSolCodeInstallBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let connections=0, resets=0, release
const call=apla.call
const until=async f=>{for(let i=0;i<300;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}throw Error(String(f)+' '+document.body.innerText)}
globalThis.apla={...apla,async call(method,p){
 switch(method){
 case 'chat.info':return {workspace:'/work',preferred:'SolCode',agents:[{name:'SolCode',command:'solcode',args:['--acp'],managed:true}]}
 case 'chat.extensions':case 'chat.state':case 'chat.changes':return {}
 case 'chat.connect':if(p.agent.name!=='SolCode')throw Error('wrong agent');connections++;return {after:0}
 case 'chat.poll':
   if(connections===2)return {after:1,events:[{kind:'ready',text:'SolCode'}]}
   if(!p.after)return {after:1,busy:true,events:[{kind:'install',text:'正在下载 SolCode…'}]}
   return new Promise(resolve=>release=resolve)
 case 'chat.reset':resets++;release?.({after:1,events:[]});return true
 default:return call(method,p)
 }
}}
;(async()=>{
 await until(()=>release && document.querySelector('.progress')?.textContent.includes('正在下载 SolCode'))
 document.querySelector('.connect').click()
 await until(()=>resets===1&&!document.querySelector('.progress')&&!document.querySelector('.connect')?.disabled)
 document.querySelector('.model').click();await until(()=>document.querySelector('.selector'))
 if(connections!==1 || !document.querySelector('.selector').textContent.includes('SolCode'))throw Error('offline settings')
 document.querySelector('.session-options button:last-child').click()
 await until(()=>document.querySelector('.connected')?.textContent.includes('SolCode'))
 if(document.querySelector('.progress')||connections!==2)throw Error('incorrect retry state')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "340,550", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, _ json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("unexpected method: " + m)
	})
}

func TestCancelChatBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let host, sends=0, cancels=0, finish, rejectCancel
const mount=attachments.mounted
attachments.mounted=function(){host=this;mount.call(this)}
const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+document.body.innerText)}
const until=async f=>{for(let i=0;i<300;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
const call=apla.call
globalThis.apla={...apla,async call(method,p){
 switch(method){
 case 'chat.info': return {workspace:'/work',preferred:'Local',agents:[{name:'Local'}]}
 case 'chat.connect': return {after:0}
 case 'chat.extensions':case 'chat.changes':case 'chat.state':return {}
 case 'chat.send': return {after:p.after,thread:'test',revision:++sends}
 case 'chat.queue': check(p.action==='add'&&p.text==='queued','wrong queue');return true
 case 'chat.cancel':
   check(p.thread==='test'&&p.revision===1,'wrong turn')
   cancels++
   return new Promise((_,reject)=>rejectCancel=reject)
 case 'chat.poll':
   if(!sends)return {after:1,events:[{kind:'ready',text:'Local'}]}
   if(!p.refresh)return {after:p.after,events:[]}
   return new Promise(resolve=>{finish=(events,busy=false)=>{finish=null;resolve({events,busy,after:p.after+events.length})}})
 default:return call(method,p)
 }
}}
;(async()=>{
 await until(()=>host?.connected&&!host.pending)
 host.draft='first';await host.send();await until(()=>finish)
 host.draft='queued';await host.send()
 document.querySelector('.send').click();host.cancel()
 await until(()=>host.stopping&&document.querySelector('.progress')?.textContent.includes('取消中'))
 check(cancels===1&&document.querySelector('.send').disabled,'duplicate cancel')
 finish([{kind:'text',text:'last output'}],true)
 await until(()=>finish&&host.messages.at(-1).text==='last output')
 check(host.busy&&host.stopping,'turn ended early')
 finish([{kind:'done',text:'end_turn'}])
 await until(()=>!host.busy)
 check(sends===1&&!host.stopping&&host.queue.length===1,'queue resumed during cancel')
 await host.send(true);await until(()=>finish)
 rejectCancel(Error('late cancel error'));await new Promise(r=>setTimeout(r,60))
 check(host.busy&&!host.stopping&&!host.error&&sends===2,'stale cancellation changed next turn')
 finish([{kind:'done',text:'end_turn'}]);await until(()=>!host.busy)
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "340,550", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, _ json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("unexpected method: " + m)
	})
}

func TestBackgroundQueueBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let host, finish, accept, request, sends=0
const mount=attachments.mounted
attachments.mounted=function(){host=this;mount.call(this)}
const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+document.body.innerText)}
const until=async f=>{for(let i=0;i<300;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
const call=apla.call
globalThis.apla={...apla,async call(method,p){
 switch(method){
 case 'chat.info': return {workspace:'/one',preferred:'Local',agents:[{name:'Local'}]}
 case 'chat.connect': return {after:0}
 case 'chat.extensions':case 'chat.changes':case 'chat.state':return {}
 case 'chat.send': return {after:p.after,thread:'test',revision:++sends}
 case 'chat.queue':request=p;return new Promise(resolve=>accept=resolve)
 case 'chat.poll':
   if(!sends)return {after:1,events:[{kind:'ready',text:'Local'}]}
   if(!p.refresh)return {after:p.after,events:[]}
   return new Promise(resolve=>{finish=(events,busy=false)=>{finish=null;resolve({events,busy,after:p.after+events.length})}})
 default:return call(method,p)
 }
}}
;(async()=>{
 await until(()=>host?.connected&&!host.pending)
 host.autoApprove=false
 host.draft='first';await host.send();await until(()=>finish)
 host.draft='queued';host.attachmentRefs=['a.txt'];host.attachmentImages=[{mimeType:'image/png',data:'AA=='}]
 const write=host.send();await until(()=>accept)
 check(request.action==='add'&&request.folder==='/one'&&request.thread==='test'&&request.revision===1&&!request.autoApprove,'queue binding')
 check(request.references[0]==='a.txt'&&request.images[0].data==='AA==','queued attachments')
 host.draft='next draft';host.attachmentRefs=['b.txt']
 Object.defineProperty(document,'hidden',{value:true,configurable:true})
 window.dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true}))
 finish([{kind:'done',text:'end_turn'}]);await until(()=>finish)
 check(host.busy&&sends===1,'idle raced with queue write')
 accept(true);await write
 const queued={kind:'queued',queueId:request.queueId,revision:2}
 finish([queued,{kind:'text',text:'next reply'},{kind:'done',text:'end_turn'}])
 await until(()=>finish);finish([])
 await until(()=>!host.busy)
 host.receive(queued)
 check(!host.queue.length&&host.revision===2&&sends===1,'prompt replayed')
 check(host.messages.map(m=>m.text).join('|')==='first|queued|next reply'&&host.messages[1].references[0]==='a.txt','transcript order')
 check(host.draft==='next draft'&&host.attachmentRefs[0]==='b.txt','draft clobbered')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "340,550", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, _ json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("unexpected method: " + m)
	})
}

func TestSuspendedChatBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let host, started=0, released=0
const mount = attachments.mounted
attachments.mounted = function(){ host=this; mount.call(this) }
const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+document.body.innerText)}
const until=async f=>{for(let i=0;i<300;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
globalThis.apla={...apla,async keepAlive(method,owner,cleanup){
  check(method==='chat.ping' && owner.window===windowID && owner.instance===instance && owner.folder==='/work' && cleanup==='chat.reset','wrong owner')
  started++
  return async()=>{ released++ }
}}
;(async()=>{
  await until(()=>host?.connected&&!host.pending)
  check(started===1,'heartbeat missing')
  host.autoApprove=false; host.draft='question'
  await host.send()
  host.draft='unsent'
  await until(()=>host.pollError)
  window.dispatchEvent(new PageTransitionEvent('pagehide',{persisted:true}))
  window.dispatchEvent(new PageTransitionEvent('pageshow',{persisted:true}))
  window.dispatchEvent(new Event('focus'))
  await until(()=>!host.busy)
  check(!host.pollError && !host.dead && !host.autoApprove && host.draft==='unsent','connection or draft lost')
  check(host.messages.at(-1).text==='firstlast' && host.after===4,'cursor lost or replayed')
  check(started===1 && released===0,'lease restarted')
  await host.refreshOptions()
  check(!host.dead && !host.autoApprove,'failed idle probe reset the connection')
  host.draft='second'
  await host.send()
  host.draft='after sleep'
  await until(()=>started===2 && host.connected && !host.pending && !host.busy)
  check(host.messages.at(-1).text==='archived' && host.draft==='after sleep','expired worker lost history or draft')
  check(released===1,'expired heartbeat was not released')
  await host.disconnect()
  check(released===2,'reset did not release lease')
  await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	var mu sync.Mutex
	var sends, failures, resets int
	runChatBrowser(t, browser, "340,550", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch m {
		case "chat.info":
			return json.RawMessage(`{"workspace":"/work","preferred":"Local","agents":[{"name":"Local"}]}`), nil
		case "chat.connect":
			return json.RawMessage(`{"after":0}`), nil
		case "chat.extensions", "chat.changes", "chat.state":
			return json.RawMessage("{}"), nil
		case "chat.send":
			sends++
			return json.Marshal(map[string]any{"thread": "test", "revision": sends, "after": p.After})
		case "chat.read":
			return json.RawMessage(`{"agent":"Local","messages":[{"kind":"text","text":"archived"}],"revision":2,"busy":false}`), nil
		case "chat.poll":
			if !p.Refresh {
				return nil, errors.New("interrupted probe")
			}
			switch p.After {
			case 0:
				return json.RawMessage(`{"events":[{"kind":"ready","text":"Local"}],"after":1}`), nil
			case 1:
				return json.RawMessage(`{"events":[{"kind":"text","text":"first"}],"after":2,"busy":true}`), nil
			case 2:
				if failures < 2 {
					failures++
					return nil, errors.New("插件调用超时")
				}
				return json.RawMessage(`{"events":[{"kind":"text","text":"last"},{"kind":"done","text":"end_turn"}],"after":4}`), nil
			case 4:
				return json.RawMessage(`{"expired":true,"busy":false,"dead":true,"events":[]}`), nil
			}
		case "chat.reset":
			resets++
			return json.RawMessage("true"), nil
		}
		return nil, errors.New("unexpected RPC: " + m)
	})
	mu.Lock()
	defer mu.Unlock()
	if sends != 2 || failures != 2 || resets != 1 {
		t.Fatal("unexpected send, retry, reset counts", sends, failures, resets)
	}
}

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
 const openSettings=async()=>{await until(()=>host?.connected&&!host.pending);el('.model').click();await until(()=>el('.approval'))}
 await openSettings()
 check(host.autoApprove && !host.thread,'unexpected default or thread created during handshake')
 host.draft='保留草稿'
 const approval=()=>el('.approval')?.getAttribute('aria-checked')
 check(approval()==='true','unexpected default authorization')
 const config=host.config
 host.receive({kind:'config',config:[]});await until(()=>!el('.setting'))
 el('.approval').click();await until(()=>approval()==='false')
 el('.approval').click();await until(()=>approval()==='true')
 host.receive({kind:'config',config});await until(()=>el('.setting'))
 el('.approval').click();await until(()=>approval()==='false')
 el('.setting').click();await until(()=>el('.choices button'))
 check(!el('.choosing .actions'),'extra mode confirmation')
 el('.choices button:first-child').click();await until(()=>!el('.choosing'))
 await openSettings();el('.setting').click();await until(()=>el('.choices button:last-child'))
 el('.choices button:last-child').click();await until(()=>host.mode?.current==='Bypass'&&!host.pending)
 check(!host.autoApprove,'mode switch reset independent approval')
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
 check(host.autoApprove&&host.draft==='保留草稿'&&!el('.activity'),'reconnect did not reset approval or dropped draft')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	var mu sync.Mutex
	connections, configured := 0, false
	runChatBrowser(t, browser, "320,550", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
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

func TestChangeTreeBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let host
const mount = attachments.mounted
attachments.mounted = function(){ host=this; mount.call(this) }
;(async()=>{
 const el=s=>document.querySelector(s), all=s=>[...document.querySelectorAll(s)]
 const check=(ok,msg)=>{if(!ok)throw Error(msg+' '+document.body.innerText)}
 const until=async f=>{for(let i=0;i<250;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}check(false,String(f))}
 const click=async s=>{await until(()=>el(s)&&!el(s).disabled);el(s).click();await host.$nextTick()}
 await until(()=>host?.connected && !host.pending)
 host.draft='test'
 await host.send()
 await until(()=>el('.change-summary'))
 check(!el('.change-tree')&&!el('.keep-all'),'inline tree or bulk actions')
 check(el('.review-bar span').textContent==='已更改 3 个文件' && el('.review-bar .added').textContent==='+16' && el('.review-bar .deleted').textContent==='−7','totals')
 await click('.change-summary');await until(()=>el('.keep-all') && !el('.keep-all').disabled)
 check(all('.tree-name').map(e=>e.textContent).join('|')==='ruoyi_html|editor|editor-citation-navigation.mjs|editor-script-characters.mjs|tests|chat-send-refresh-browser.mjs','tree order')
 check(all('.tree-folder').length===3 && all('.tree-type[data-type=js]').length===3 && all('.tree-row .modified').length===3 && all('.tree-row .deleted').length===2,'file badges')
 check(all('.file')[0].querySelector('.added').textContent==='+9' && all('.file')[1].querySelector('.deleted').textContent==='−3','file stats')
 const tree=el('.change-tree')
 for(const width of ['100%','272px']) {
   tree.style.width=width
   check(tree.scrollWidth===tree.clientWidth && el('.tree-rows').scrollWidth===el('.tree-rows').clientWidth,'overflow: '+width)
 }
 await click('[title="ruoyi_html/editor/"]');check(all('.file').length===1,'child collapse')
 await click('.directory');check(!el('.file'),'parent collapse')
 await click('.directory');check(all('.file').length===1,'lost nested state')
 await click('[title="ruoyi_html/editor/"]')
 await click('.undo-all');await click('.changes .actions button:first-child');await until(()=>el('.changes .file'))
 check(all('.file').length===3,'cancelled undo removed files')
 await click('.undo-all');await click('.undo-all-confirm')
 await until(()=>el('.changes [role=alert]')?.textContent.includes('已处理 1 个文件'))
 check(all('.file').length===2,'unsafe undo continued after conflict')
 await click('.keep-all');await until(()=>!el('.change-tree')&&!el('.changes'))
 check(el('#error').hidden,'Vue error')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	home := os.Getenv("HOME")
	root, _ := extensionFixture(t)
	const a = "ruoyi_html/editor/editor-citation-navigation.mjs"
	const b = "ruoyi_html/editor/editor-script-characters.mjs"
	const c = "ruoyi_html/tests/chat-send-refresh-browser.mjs"
	reviewWrite(t, root, a, strings.Repeat("original\n", 4))
	reviewWrite(t, root, b, strings.Repeat("before\n", 3))
	reviewWrite(t, root, c, "unchanged\n")
	turn := reviewTurn(t, root, params{}, func() {
		reviewWrite(t, root, a, strings.Repeat("one\n", 9))
		reviewWrite(t, root, b, strings.Repeat("two\n", 5))
		reviewWrite(t, root, c, "unchanged\nnew\nnew\n")
	})
	runChatBrowser(t, browser, "636,720", source("acp-workbench-chat-right", "right")+exercise, func(ctx context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch m {
		case "chat.info":
			return json.Marshal(map[string]any{"agents": []profile{{Name: "Demo"}}, "preferred": "Demo", "workspace": root})
		case "chat.extensions", "chat.connect":
			return json.RawMessage("{}"), nil
		case "chat.send":
			return json.Marshal(map[string]any{"thread": turn.Thread, "revision": turn.Revision, "after": 1})
		case "chat.poll":
			return json.RawMessage(`{"busy":false,"after":2,"events":[{"kind":"ready","text":"Demo"}]}`), nil
		case "chat.changes", "chat.reviewChange":
			if m == "chat.reviewChange" && p.Value == a && p.Action == "undo" {
				// Change the next file after the list was shown, while the batch runs.
				if err := os.WriteFile(filepath.Join(root, b), []byte("manual edit"), 0600); err != nil {
					return nil, err
				}
			}
			result, err := (&chat{workspace: root}).call(ctx, m, p)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		}
		return nil, errors.New("unexpected RPC: " + m)
	}, "HOME="+home)
	want, next := strings.Repeat("original\n", 4), "manual edit"
	for path, value := range map[string]string{a: want, b: next, c: "unchanged\nnew\nnew\n"} {
		if data, err := os.ReadFile(filepath.Join(root, path)); err != nil || string(data) != value {
			t.Fatalf("unexpected content after review %s: %s %v", path, data, err)
		}
	}
}

func TestLiveReviewBrowser(t *testing.T) {
	browser, home := os.Getenv("APLA_VUE_BROWSER"), os.Getenv("HOME")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	root, _ := extensionFixture(t)
	log, _, err := beginTurn(root, params{Agent: profile{Name: "Demo"}, Text: "review"})
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	s, err := beginChanges(root, log.id, log.revision)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		reviewWrite(t, root, name, "changed")
	}
	s.sample(s.initial)
	const exercise = `
let host
const mount = attachments.mounted
attachments.mounted = function(){ host=this; mount.call(this) }
;(async()=>{
 const el=s=>document.querySelector(s)
 const until=async f=>{for(let i=0;i<250;i++){if(f())return;await new Promise(r=>setTimeout(r,15))}throw Error(String(f)+' '+document.body.innerText)}
 const click=async s=>{await until(()=>el(s)&&!el(s).disabled);el(s).click();await host.$nextTick()}
 await until(()=>host?.connected && !host.pending)
 host.draft='test';await host.send()
 await click('.change-summary');await click('.file')
 await until(()=>el('.changes [role=status]') && el('.changes').textContent.includes('只读快照'))
 await click('.keep');await until(()=>!el('[title="a.txt"]') && el('.file'))
 await click('.file');await until(()=>el('.diff') && el('.keep'))
 await click('.undo');await new Promise(r=>setTimeout(r,3200));await click('.undo-confirm')
 await until(()=>el('.file') && !el('[title="b.txt"]'))
 await click('.keep-all');await until(()=>!el('.changes')&&!el('.change-summary'))
 if(!host.busy || !el('#error').hidden) throw Error('reply ended or Vue error')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "390,680", source("acp-workbench-chat-right", "right")+exercise, func(ctx context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch m {
		case "chat.info":
			return json.Marshal(map[string]any{"agents": []profile{{Name: "Demo"}}, "preferred": "Demo", "workspace": root})
		case "chat.extensions", "chat.connect":
			return json.RawMessage("{}"), nil
		case "chat.send":
			return json.Marshal(map[string]any{"thread": log.id, "revision": log.revision, "after": 1})
		case "chat.poll":
			if p.Thread != "" {
				return json.RawMessage(`{"busy":true,"after":1,"events":[]}`), nil
			}
			return json.RawMessage(`{"busy":false,"after":0,"events":[{"kind":"ready","text":"Demo"}]}`), nil
		case "chat.changes":
			v, err := conversationChanges(root, p)
			if err != nil {
				return nil, err
			}
			if p.Value != "" && p.Action != "preview" {
				return nil, errors.New("missing preview")
			}
			if p.Value == "a.txt" && v.Detail != nil {
				v.Detail["opened"] = true
				delete(v.Detail, "diff")
			}
			return json.Marshal(v)
		case "chat.reviewChange":
			result, err := reviewChange(root, p)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		}
		return nil, errors.New("unexpected RPC: " + m)
	}, "HOME="+home)
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	if v, err := conversationChanges(root, params{Thread: log.id}); err != nil || v.Count != 0 {
		t.Fatal(v, err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !os.IsNotExist(err) {
		t.Fatal("live undo failed", err)
	}
}

func TestChatExtensionsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	browserHome := os.Getenv("HOME")
	workspace, _ := extensionFixture(t)
	extensionFixtureFile(t, workspace, ".agents/skills/demo/SKILL.md", "---\nname: demo\ndescription: skill demo\n---\nExample skill")
	reviewWrite(t, workspace, "file.txt", "base\n")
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
 await click('.send');await until(()=>el('.open-changes')&&!el('.skill-chips')&&all('article.subagent').length===2)
 check(all('article.subagent').length===2&&el('.child .lineage').textContent.includes('Worker')&&el('article.subagent').textContent.includes('onetwo')&&el('.subagent .completed'),'lost child session')
 await click('article.subagent summary');check(el('.subagent details').open,'cannot expand child')
 await until(()=>el('.review-bar')?.textContent.includes('已更改 2 个文件'))
 check(el('.review-bar .added').textContent==='+2' && el('.review-bar .deleted').textContent==='−1','wrong file counts')
 check(!el('.tree-rows'),'inline tree')
 await click('.change-summary');await click('.changes .change-tree .file')
 await until(()=>el('.diff .added'));check(!el('.diff script')&&el('.diff').textContent.includes('+<script>two')&&el('.diff').textContent.includes('-base')&&!el('.diff').textContent.includes('-one'),'bad aggregate diff')
 await click('.undo');await click('.changes .actions button:first-child');await click('.undo');await click('.undo-confirm')
 await until(()=>el('.changes .file')&&!el('[title="file.txt"]'))
 check(!el('.changes select')&&el('.review-bar').textContent.includes('已更改 1 个文件'),'review did not update totals')
 await click('[title="other.txt"]');await click('.keep')
 await until(()=>el('.changes').textContent.includes('暂无待审阅')&&!el('.review-bar'))
 await click('[title=刷新文件变更]');await until(()=>!el('[title=刷新文件变更]').disabled)
 check(!el('.changes .file')&&!el('.review-bar'),'reviewed files reappeared')
 await click('[title=关闭文件变更]');await click('[title=对话历史]');await click('.record')
 await until(()=>!el('.records')&&!el('[title=对话历史]').disabled)
 check(all('article.subagent').length===2,'opening history replaced the active session')
 check(el('#error').hidden,'Vue runtime error')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	const other = "1234567890abcdef1234567890abcdef"
	opened := make(chan params, 1)
	call := func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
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
			if p.Thread == other {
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
			return json.Marshal([]map[string]any{{"id": other, "title": "older", "agent": "Demo", "updated": 1700000000000}})
		case "chat.open":
			opened <- p
			return json.RawMessage("true"), nil
		case "chat.state":
			if p.ID != other {
				t.Error("wrong history page", p.ID)
			}
			return json.RawMessage(`{"title":"older"}`), nil
		case "chat.read":
			return json.RawMessage(`{"title":"older","agent":"Demo","revision":1,"messages":[{"kind":"user","text":"check"},{"kind":"subagent","id":"a","text":"Worker","detail":"re"},{"kind":"subagent","id":"a","detail":"stored"},{"kind":"plan","entries":[{"content":"do","status":"completed"}]}]}`), nil
		case "chat.reset":
			return json.RawMessage("true"), nil
		default:
			return nil, errors.New("unexpected RPC: " + m)
		}
	}
	runChatBrowser(t, browser, "360,650", source("acp-workbench-chat-right", "right")+exercise, call, "HOME="+browserHome)
	if len(opened) != 1 {
		t.Fatal("missing history page request")
	}
	request := <-opened
	if request.ID != other || request.Thread != thread {
		t.Fatal("wrong history page request", request)
	}
	const restored = `
const observer = new MutationObserver(() => {
 if (!document.querySelector('article.subagent')?.textContent.includes('restored')) return
 observer.disconnect()
 const ok = document.querySelectorAll('article.subagent').length===1 && document.querySelector('article.plan')?.textContent.includes('1/1') && document.querySelector('#error').hidden
 apla.call('test.done',{ok})
})
observer.observe(document.body,{childList:true,subtree:true,characterData:true})
`
	runChatBrowser(t, browser, "360,650", source("acp-workbench-chat-"+request.ID, "tab")+restored, call, "HOME="+browserHome)
	for path, want := range map[string]string{"file.txt": "base\n", "other.txt": "keep"} {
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
 const settings=async()=>{await until(()=>el('.connected')&&!el('.model').disabled);el('.model').click();await until(()=>el('.approval'))}
 const setting=name=>all('.setting').find(e=>e.querySelector('b').textContent===name)
 const press=(target,key)=>target.dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true}))
 await until(()=>el('.connected')&&!el('.model').disabled)
 for (const s of ['.model','.usage','.extras','.send']) fits(s)
 check(el('.bar').textContent.trim()==='First','expected only model name')
 type('草稿');press(el('.model'),'ArrowDown');await until(()=>document.activeElement===el('.selector'))
 press(document.activeElement,'ArrowDown');await until(()=>document.activeElement===setting('模式'))
 press(document.activeElement,'Escape');await until(()=>!el('.session-options')&&document.activeElement===el('.model'))
 await settings();setting('模式').click()
 await until(()=>el('.menu-title')?.textContent.includes('模式'))
 await until(()=>el('.usage').title.includes('0 / 100'))
 check(!el('.choosing .actions'),'mode requires confirmation')
 fits('.choices')
 check(el('.choices').clientHeight>=20,'no room for choices')
 el('.session-options button[aria-pressed=false]').click()
 await until(()=>!el('.session-options')&&!el('.model').disabled)
 el('.usage').click();await until(()=>el('.context-detail')?.textContent.includes('0 / 100 tokens'));fits('.context-detail')
 el('.usage').click()
 check(box().value==='草稿'&&!el('article'),'connect consumed draft')
 for (const s of ['.model','.extras','.send','.composer textarea']) fits(s)
 if(innerWidth<=340){
   el('.top-toggle').click(); await until(()=>el('.top-actions.expanded')); fits('.top-actions'); fits('[title="新窗口"]')
   el('.top-toggle').click(); await until(()=>!el('.top-actions.expanded'))
 }
 for(const s of ['.model','.usage','.model span']) fits(s)
 check(el('.bar').scrollWidth<=el('.bar').clientWidth,'toolbar overflow')
 await settings();check(setting('模式').textContent.includes('计划'),'mode update')
 el('.approval').click();await until(()=>el('.approval').getAttribute('aria-checked')==='false')
 el('.selector').click();await until(()=>all('.item').length===2)
 all('.item button:first-child')[1].click()
 await until(()=>el('.connected')?.textContent.includes('Other')&&!el('.model').disabled)
 await settings();check(el('.selector').textContent.includes('Other')&&setting('模式').textContent.includes('默认')&&el('.usage').title.includes('尚未上报')&&box().value==='草稿','agent leaked session state')
 check(el('.approval').getAttribute('aria-checked')==='true','new agent did not use default approval')
 for(let i=0;i<2;i++){
  if (i) await settings()
  fits('.session-options')
  check(all('.session-options b').map(b=>b.textContent).join(',')==='Agent,模式,模型,推理强度','config names')
  setting('模型').click();await until(()=>el('.menu-title')?.textContent.includes('模型'));fits('.session-options')
  el('[aria-pressed=false]').click()
  await until(()=>!el('.choosing .primary').disabled);el('.choosing .primary').click()
  if (!i) {
    await until(()=>el('.alert')?.textContent.includes('选择失败'))
    check(el('.model').textContent.includes('First'),'optimistic config')
  }
 }
 await until(()=>el('.model')?.textContent.includes('Second')&&!el('.model').disabled)
 check(!el('.alert'),'stale error')
 await settings();check(el('.approval').getAttribute('aria-checked')==='true','model change reset approval');el('.model').click()
 type('/');await until(()=>all('.commands button').length===2);fits('.commands')
 check(el('.commands').getBoundingClientRect().bottom<=box().getBoundingClientRect().top,'completion covered the input')
 key('ArrowDown');key('Tab');await until(()=>box().value==='/review ')
 type('/rev');await until(()=>all('.commands button').length===1);key('Enter');await until(()=>box().value==='/review ')
 check(!el('article.user'),'completion sent text')
 type('/review example');await until(()=>!el('.send').disabled);el('.send').click()
 await until(()=>el('.permission pre'))
 check(el('.permission pre').textContent==='requested file','permission details')
 check(el('.usage').title.includes('25 / 100'),'usage')
 check(all('article.plan').length===1&&el('article.plan').textContent.includes('1/2'),'plan updates')
 check(all('article.tool').length===1&&el('article.tool').textContent.includes('检查')&&el('article.tool .completed'),'tool update lost title')
 el('article.tool summary').click()
 check(el('article.tool pre').textContent.includes('+ <script>')&&!el('article.tool script'),'unsafe diff')
 type('next');key('Enter');await until(()=>el('.queue')?.textContent.includes('next')&&!el('.queue [title=移回输入框]').disabled)
 el('.queue [title=移回输入框]').click();await until(()=>!el('.queue')&&box().value==='next');key('Enter')
 await until(()=>el('.queue')&&!el('.queue [title=移回输入框]').disabled);type('later draft')
 check(el('.permission .primary').disabled,'preselected approval')
 el('.permission input').click();await until(()=>el('.permission .chosen')&&!el('.permission .primary').disabled)
 fits('.permission .primary');el('.permission .primary').click();await until(()=>!el('.permission')&&!el('.model').disabled&&all('article.user').length===2)
 check(box().value==='later draft'&&!el('.queue')&&el('article.text').textContent==='done','queued turn did not preserve draft')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	for _, size := range []string{"215,510", "720,185", "318,614", "356,690"} {
		t.Run(size, func(t *testing.T) {
			var mu sync.Mutex
			var connected string
			var authorized bool
			var queued int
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
				case "chat.queue":
					if p.Thread != "demo" || p.Revision != 1 || authorized || cursor != 4 {
						t.Error("wrong queue target", p)
					}
					if p.Action == "remove" && p.QueueID == queued && queued == 1 {
						queued = 0
					} else if p.Action == "add" && queued == 0 && p.Text == "next" && p.AutoApprove {
						queued = p.QueueID
					} else {
						t.Error("wrong queue operation", p)
					}
				case "chat.send":
					if !p.AutoApprove {
						t.Error("approval missing from prompt")
					}
					if p.After != cursor || p.Text != "/review example" || p.Agent.Name != connected {
						t.Error("wrong prompt", p)
					}
					return json.RawMessage(`{"after":3,"thread":"demo","revision":1}`), nil
				case "chat.changes":
					if p.Kind != "conversation" || p.Value != "" {
						t.Error("unexpected change listing", p)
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
						if queued != 2 {
							t.Error("second prompt not queued")
						}
						busy = true
						events = `[{"kind":"text","text":"done"},{"kind":"done","text":"end_turn"},{"kind":"queued","queueId":2,"revision":2}]`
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

package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestChatEditingBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
window.addEventListener('contextmenu',e=>e.preventDefault())
const mounted=attachments.mounted
let host
attachments.mounted=function(){host=this; mounted.call(this)}
const el=s=>document.querySelector(s), tick=()=>new Promise(resolve=>setTimeout(resolve,10))
function check(ok,message){if(!ok)throw Error(message)}
function key(target,key,mods={}){
  return !target.dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true,cancelable:true,...mods}))
}
async function right(target){
  const event=new MouseEvent('contextmenu',{bubbles:true,cancelable:true,button:2,clientX:innerWidth-2,clientY:innerHeight-1})
  target.dispatchEvent(event); await tick()
  const menu=el('.chat-edit')
  check(menu && event.defaultPrevented,'missing menu')
  const {x,y,right,bottom}=menu.getBoundingClientRect()
  check(x>=0 && y>=0 && right<=innerWidth && bottom<=innerHeight,'menu clipped')
  return menu
}
async function choose(target,label){
  const menu=await right(target)
  const item=[...menu.children].find(b=>b.firstChild.textContent===label)
  check(item && !item.disabled,'missing or disabled '+label)
  item.click(); await tick(); check(!el('.chat-edit'),'not dismissed')
}
async function run(){
  while (!host?.workspace) await tick()
  const input=host.$refs.input
  let copied, sent=false
  const clipboard={writeText:async value=>copied=value,readText:async()=>copied}
  Object.defineProperty(navigator,'clipboard',{value:clipboard})
  host.send=()=>{sent=true}
  const answer='**标记** 示例\n\n~~~js\nlet x = 1\n~~~', original='示例问题\n补充'
  host.messages=[{kind:'user',text:original},{kind:'text',text:answer}]
  host.draft='原稿草稿'; await tick()
  input.focus(); input.setSelectionRange(2,4)
  const rightPress=target=>target.dispatchEvent(new MouseEvent('mousedown',{button:2,bubbles:true,cancelable:true}))
  check(!rightPress(input),'right click must preserve the input selection')
  await choose(input,'复制'); check(copied==='草稿','copy input')
  await choose(input,'剪切'); check(host.draft==='原稿' && copied==='草稿','cut')
  await choose(input,'撤销'); check(host.draft==='原稿草稿','undo')
  await choose(input,'重做'); check(host.draft==='原稿','redo')
  copied='123\n中'; input.setSelectionRange(1,2)
  await choose(input,'粘贴'); check(host.draft==='原123\n中','paste replaces selection')
  await choose(input,'全选'); check(input.selectionStart===0 && input.selectionEnd===host.draft.length,'select all')
  await choose(input,'删除'); check(host.draft==='','delete')
  await choose(input,'撤销'); check(host.draft==='原123\n中','undo deletion')
  check(key(input,'y',{ctrlKey:true}) && !host.draft,'Ctrl Y')
  check(key(input,'z',{metaKey:true}) && host.draft==='原123\n中','Cmd Z')
  check(key(input,'a',{ctrlKey:true}) && input.selectionEnd===input.value.length && !input.selectionStart,'Ctrl A')
  check(key(input,'z',{ctrlKey:true,shiftKey:true}) && !host.draft,'Ctrl Shift Z')
  check(key(input,'ArrowUp') && host.draft===original,'recall last')
  host.draft='保留'; await tick(); input.select()
  check(!key(input,'ArrowUp') && !key(input,'ArrowUp',{isComposing:true}),'recall over draft or IME')
  const article=el('article.text'), code=el('.md-code code')
  await choose(el('article.user'),'重新编辑')
  check(host.draft==='保留\n'+original && !sent,'draft overwritten')
  await choose(article,'复制原始 Markdown'); check(copied===answer,'markdown')
  await choose(code,'复制代码'); check(copied==='let x = 1','code')
  const draft=host.draft
  await choose(article,'引用回复'); check(host.draft===draft+'\n> '+answer.split('\n').join('\n> ')+'\n\n','quote')
  input.blur(); const sel=getSelection(); sel.selectAllChildren(el('article strong'))
  check(!rightPress(article),'right click must preserve the message selection')
  await choose(article,'复制'); check(copied==='标记','copy selected')
  await choose(article,'引用选中文字'); check(host.draft.endsWith('> 标记\n\n') && !sent,'quote selection')
  await choose(article,'全选'); check(sel.toString().includes('示例问题') && sel.toString().includes('标记'),'select transcript')
  sel.removeAllRanges(); input.focus()
  check(key(input,'f',{metaKey:true}),'find shortcut'); await tick()
  const find=el('.chat-find input'); check(document.activeElement===find,'find focus')
  find.value='示例';find.dispatchEvent(new Event('input',{bubbles:true}));await tick()
  check(host.findCount===2 && el('article.user.find-match'),'find user')
  key(find,'Enter'); await tick(); check(el('article.text.find-match'),'next')
  check(!CSS.highlights || [...CSS.highlights.get('chat-find')][0].toString()==='示例','highlight')
  key(find,'Enter',{shiftKey:true}); await tick(); check(el('article.user.find-match'),'previous')
  key(find,'Escape');await tick(); check(!el('.chat-find') && !el('.find-match') && document.activeElement===input,'close find')
  await right(input);key(input,'ArrowDown');check(el('.chat-edit [aria-selected=true]'),'keyboard navigation')
  check(key(input,'Escape'),'escape captured'); await tick(); check(!el('.chat-edit'),'escape menu')
  await right(input);document.body.dispatchEvent(new PointerEvent('pointerdown',{bubbles:true})); await tick();check(!el('.chat-edit'),'outside click')
  clipboard.read=async()=>[new ClipboardItem({'text/plain':new Blob(['菜单粘贴'],{type:'text/plain'})})]
  input.setSelectionRange(0,0);await choose(input,'粘贴');check(host.draft.startsWith('菜单粘贴'),'read clipboard item')
  delete clipboard.read
  const before=host.draft
  clipboard.readText=async()=>{throw Error('denied')}
  await choose(input,'粘贴');check(host.draft===before && host.editNotice.includes('粘贴'),'denied paste')
  let resolve
  clipboard.readText=()=>new Promise(r=>resolve=r)
  await choose(input,'粘贴'); host.draft='新草稿';await tick();resolve('stale');await tick();check(host.draft==='新草稿','stale paste')
  clipboard.writeText=async()=>{throw Error('denied')}
  const exec=document.execCommand
  document.execCommand=()=>false
  input.select(); await choose(input,'剪切');check(host.draft==='新草稿' && host.editNotice.includes('复制'),'failed cut lost text')
  document.execCommand=command=>{
    const data=new DataTransfer()
    document.dispatchEvent(new ClipboardEvent('copy',{clipboardData:data,cancelable:true}))
    copied=data.getData('text/plain'); return command==='copy'
  }
  await choose(article,'复制原始 Markdown'); check(copied===answer,'copy fallback')
  document.execCommand=exec
  clipboard.writeText=async value=>copied=value
  host.messages=[{kind:'user',text:'第一条'},{kind:'text',text:'答复一'},{kind:'thought',text:'不复制'},
    {kind:'user',text:'第二条'},{kind:'text',text:'答复二\n\n'.repeat(30)}]
  host.draft='原草稿';await tick();input.focus()
  check(!key(input,'ArrowUp') && host.draft==='原草稿','plain up stole cursor')
  check(key(input,'ArrowUp',{altKey:true}) && host.draft==='第二条','start browsing');await tick()
  check(key(input,'ArrowUp') && host.draft==='第一条','previous prompt');await tick()
  check(key(input,'ArrowDown') && host.draft==='第二条','next prompt');await tick()
  check(key(input,'ArrowDown') && host.draft==='原草稿','restore draft');await tick()
  const questions=document.querySelectorAll('article.user'),feed=host.$refs.feed
  await choose(questions[0],'复制已加载的对话')
  check(copied.includes('答复一') && copied.includes('第二条') && !copied.includes('不复制'),'copy conversation')
  await choose(questions[0],'下一条提问');check(feed.scrollTop>0,'jump to next question')
  await choose(questions[1],'上一条提问');check(feed.scrollTop<30,'jump to previous question')
  await choose(questions[0],'回到最新消息');check(feed.scrollTop>50,'jump to bottom')
  await choose(questions[1],'回到开头');check(!feed.scrollTop,'jump to top')
  host.messages.push({kind:'user',text:'/tmp'},{kind:'user',text:'@src'})
  input.focus();check(key(input,'ArrowUp',{altKey:true}) && host.draft==='@src','recall reference');await tick()
  check(key(input,'ArrowUp') && host.draft==='/tmp','recall slash');await tick()
  check(key(input,'ArrowDown') && host.draft==='@src','slash recall stuck');await tick()
  const oldID=host.thread
  host.rememberDraft();host.thread='other';host.restoreDraft('other',host.selected);await tick()
  host.thread=oldID;host.restoreDraft(oldID,host.selected);await tick()
  check(host.draft==='原草稿' && !host.recall,'draft lost during history browsing')
  const savedDraft=host.draft
  clipboard.readText=async()=>copied
  host.editingGateway=true
  while (!el('.gateway input[name=providerName]')) await tick()
  const gateway=el('dialog.gateway[open]'), field=name=>gateway.querySelector('input[name='+name+']')
  const name=field('providerName'), url=field('baseURL'), secret=field('apiKey')
  name.focus(); name.setSelectionRange(1,4)
  check(!rightPress(name),'gateway selection lost')
  const menu=await right(name), button=menu.querySelector('button:enabled'), rect=button.getBoundingClientRect()
  check(gateway.contains(menu) && button.contains(document.elementFromPoint(rect.x+8,rect.y+8)),'menu behind modal')
  check(key(name,'Escape'),'gateway menu escape'); await tick()
  check(gateway.open && !el('.chat-edit'),'escape closed gateway')
  await choose(name,'复制'); check(copied==='lph','gateway selection copy')
  await choose(name,'全选'); await choose(name,'粘贴')
  check(name.value==='lph' && gateway.querySelector('select[name=provider] option').textContent==='lph','provider not updated')
  url.focus(); check(key(url,'a',{ctrlKey:true}) && !url.selectionStart && url.selectionEnd===url.value.length,'gateway Ctrl A')
  check(!key(url,'c',{ctrlKey:true}) && !key(url,'v',{metaKey:true}),'blocked native clipboard')
  check(!key(url,'f',{metaKey:true}),'find intercepted settings')
  copied='updated'; await choose(url,'粘贴'); check(url.value==='updated','replace URL')
  for (const target of [secret,field('model'),field('search')]) {
    target.focus(); copied='example'; await choose(target,'粘贴')
    check(key(target,'a',{metaKey:true}) && !target.selectionStart && target.selectionEnd===7,'gateway Cmd A')
    copied=''; await choose(target,'复制'); check(copied==='example','gateway copy '+target.name)
  }
  clipboard.readText=()=>new Promise(r=>resolve=r)
  url.focus(); await choose(url,'粘贴'); secret.focus(); resolve('stale'); await tick()
  check(url.value==='updated' && secret.value==='example','paste after focus change')
  await right(secret); host.editingGateway=false; await tick()
  check(!el('.chat-edit') && !el('.chat-edit-notice') && host.draft===savedDraft,'gateway edits leaked')
  await right(input);host.thread='new';await tick()
  check(!el('.chat-edit') && !host.finding && !sent,'cross-thread menu or unexpected send')
}
setTimeout(()=>run().then(()=>apla.call('test.done',{ok:true})).catch(e=>apla.call('test.done',{error:String(e)})))
`
	runChatBrowser(t, browser, "285,470", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method == "chat.info" {
			return json.RawMessage(`{"workspace":"/work","agents":[{"name":"Test"}]}`), nil
		}
		if method == "chat.gateway" {
			return json.RawMessage(`{"providers":[{"id":"alpha","name":"Alpha","baseURL":"initial","models":[{"id":"example"}]}]}`), nil
		}
		return json.RawMessage("{}"), nil
	})
}

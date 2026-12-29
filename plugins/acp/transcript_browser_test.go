package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

func TestTranscriptBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	pic, err := json.Marshal(sampleMediaPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	const exercise = `
const mounted = attachments.mounted
let host
attachments.mounted = function() { host=this; mounted.call(this) }
const el = s => document.querySelector(s), all = s => [...document.querySelectorAll(s)]
const check = (ok,message) => { if (!ok) throw Error(message) }
async function until(fn,msg) {
  for(let i=0;i<150;i++) { if (fn()) return; await new Promise(resolve=>setTimeout(resolve,20)) }
  throw Error(msg)
}
async function run() {
  await until(()=>host?.workspace,'mount')
  const calls = [], backend = host.call, openDocument = host.openDocument
  host.openDocument = path => { calls.push(['openDocument',path]); return openDocument(path) }
  host.call = (name,p) => { calls.push([name,p]); return backend(name,p) }
  host.thread = 'sample'; host.follow=false
  host.messages = [
    {kind:'user',text:'看看 @main.go\n第二行\n第三行\n第四行\n第五行\n结束',references:['doc/read me.txt'],images:[{id:'attached'}]},
    {kind:'tool',status:'completed',text:'读文件',detail:'src/run.go:37:4'},
    {kind:'tool',status:'completed',text:'检查'},
    {kind:'tool',status:'failed',text:'失败'},
    {kind:'media',media:{uri:'file:///work/a%20b.md',name:'a b.md',text:'<script>none</script>'}},
    {kind:'media',media:{id:'media',name:'输出'}},
  ]
  const q='\x60'
  const details='<details>\n<summary>展开步骤</summary>\n\n**核对**\n\n</details>'
  const body='参考 '+q+'src/hello world.ts:9:2'+q+' 或 [文档](doc/read%20me.md#L1-L9)，以及 README.md。\n\n![预览](img/demo.png)\n\n![外部](https://example.invalid/bad.png) [x](https://example.invalid)\n\n'
  host.receive({kind:'text',text:body+details})
  await until(()=>el('.fold-user')&&all('article img').length===3&&all('article img').every(i=>i.naturalWidth===5),'missing media or fold '+document.querySelector('.feed').innerText)
  check(calls.filter(c=>c[0]==='path').length===1 && calls.some(c=>c[1]?.value==='img/demo.png') && !calls.some(c=>c[0]==='openDocument'),'unexpected requests')
  check(!el('article script,article a') && el('.resource-text pre').textContent==='<script>none</script>','unsafe content')
  check(el('.user .clipped') && el('.step-group') && all('article.tool').filter(node=>node.offsetHeight).length===1 && el('.failed').offsetHeight,'wrong collapse')
  el('.fold-user').click(); el('.step-group').click(); el('.md-details summary').click()
  await host.$nextTick()
  check(!el('.clipped') && el('article.tool').offsetHeight && el('.md-details strong').textContent==='核对','disclosures')
  const paths = all('article .path-link')
  for(const node of paths) node.click()
  const opened = calls.filter(c=>c[0]==='openDocument').map(c=>c[1])
  check(opened.join('|')==='main.go|doc/read me.txt|src/run.go|file:///work/a%20b.md|src/hello world.ts|doc/read me.md|README.md|img/demo.png','paths '+opened.join('|'))
  el('.sent-attachments img').click(); await host.$nextTick()
  check(el('.gallery[open] img').alt==='图片','gallery')
  el('.gallery').dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight'})); await host.$nextTick()
  check(el('.gallery img').alt==='输出','image navigation')
  el('.gallery img').click(); await until(()=>!el('.gallery'),'gallery close')
  const feed=el('.feed')
  check(feed.scrollWidth<=feed.clientWidth+1,'horizontal overflow')
  host.messages.at(-1).text=''; await host.$nextTick()
  for(const char of details) {host.receive({kind:'text',text:char});await host.$nextTick()}
  check(el('.md-details strong')?.textContent==='核对','streaming details mismatch')
}
setTimeout(()=>run().then(()=>apla.call('test.done',{ok:true})).catch(e=>apla.call('test.done',{error:String(e)})))
`
	runChatBrowser(t, browser, "280,920", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		switch method {
		case "chat.info":
			return json.RawMessage(`{"workspace":"/work","agents":[{"name":"Test"}]}`), nil
		case "chat.media", "chat.path":
			return pic, nil
		}
		return json.RawMessage("{}"), nil
	})
}

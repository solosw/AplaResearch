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
  const calls = [], backend = host.call, openEditor = host.openEditor
  host.openEditor = target => { calls.push(['openEditor',target]); return openEditor(target) }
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
  check(calls.filter(c=>c[0]==='path').length===1 && calls.some(c=>c[1]?.value==='img/demo.png') && !calls.some(c=>c[0]==='openEditor'),'unexpected requests')
  check(!el('article script,article a') && el('.resource-text pre').textContent==='<script>none</script>','unsafe content')
  check(el('.user .clipped') && el('.step-group') && all('article.tool').filter(node=>node.offsetHeight).length===1 && el('.failed').offsetHeight,'wrong collapse')
  el('.fold-user').click(); el('.step-group').click(); el('.md-details summary').click()
  await host.$nextTick()
  check(!el('.clipped') && el('article.tool').offsetHeight && el('.md-details strong').textContent==='核对','disclosures')
  const paths = all('article .path-link')
  for(const node of paths) node.click()
  const opened = calls.filter(c=>c[0]==='openEditor').map(c=>c[1])
  check(JSON.stringify(opened)===JSON.stringify([{path:'main.go'},{path:'doc/read me.txt'},{path:'src/run.go',line:37,column:4},
    {path:'file:///work/a%20b.md'},{path:'src/hello world.ts',line:9,column:2},{path:'doc/read me.md',line:1},{path:'README.md'}]),'paths '+JSON.stringify(opened))
  el('.sent-attachments img').click(); await host.$nextTick()
  check(el('.gallery[open] img').alt==='图片','gallery')
  el('.gallery').dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowRight'})); await host.$nextTick()
  check(el('.gallery img').alt==='输出','image navigation')
  el('.gallery img').click(); await until(()=>!el('.gallery'),'gallery close')
  host.messages=[{kind:'user',text:'@notes/ 访问 @src',references:['folder with spaces/']},{kind:'text',text:[
    'src/components ./目录/ [数据](my%20data/) '+q+'/work/folder with spaces'+q+' '+q+'C:\\work\\src\\views'+q,
    '无效 https://example.invalid/pic.png //other.invalid/path.jpg ftp://example.invalid/(pic)/asset.png www.example.invalid/assets.jpg and/or 1/2 普通内容',
    '[链接](file://server/tmp/other.png) [隐私](../outside.png) [脚本](javascript%3Aalert) '+q+'a / b'+q,
    '[**图**](assets/pic%201.PNG) img/plain.jpg '+q+'shots/code pic.webp'+q+' ![预览](file:///work/1.gif)',
    '[远程](https://example.invalid/path.png) ![远程图片](https://example.invalid/path.gif) '+q+'https://example.invalid/file.jpg'+q,
  ].join('\n\n')}]
  await host.$nextTick()
  const folders = all('article .path-link')
  check(folders.map(n=>n.textContent).join('|')==='@notes/|@src|@folder with spaces/|src/components|./目录/|数据|/work/folder with spaces|C:\\work\\src\\views','folders '+folders.map(n=>n.textContent).join('|'))
  check(el('.sent-attachments .path-link.directory'),'directory reference')
  for(const button of folders) button.click()
  const targets = calls.filter(c=>c[0]==='openEditor').slice(opened.length).map(c=>c[1].path)
  check(targets.join('|')==='notes/|src|folder with spaces/|src/components|./目录/|my data/|/work/folder with spaces|C:\\work\\src\\views','targets '+targets.join('|'))
  await until(()=>all('article img').length===4 && all('article img').every(img=>img.naturalWidth===5),'missing inline images')
  const previews = calls.filter(c=>c[0]==='path').map(c=>c[1].value).sort()
  check(previews.join('|')==='assets/pic 1.PNG|file:///work/1.gif|img/demo.png|img/plain.jpg|shots/code pic.webp','unexpected preview '+previews.join('|'))
  check(all('article img').every(i=>i.src.startsWith('data:image/png;base64,')),'external image source')
  for (const trigger of [el('.picture-caption strong'),el('article img')]) {
    trigger.click(); await host.$nextTick()
    check(el('.gallery[open] img')?.src===el('article img').src,'image zoom')
    el('.gallery img').click(); await until(()=>!el('.gallery'),'close zoom')
  }
  check(calls.filter(c=>c[0]==='openEditor').length===opened.length+folders.length,'image opened editor')
  const feed=el('.feed')
  check(feed.scrollWidth<=feed.clientWidth+1,'horizontal overflow')
  host.messages.at(-1).text=''; await host.$nextTick()
  for(const char of details) {host.receive({kind:'text',text:char});await host.$nextTick()}
  check(el('.md-details strong')?.textContent==='核对','streaming details mismatch')

  host.thread='folding'
  const answer=text=>({kind:'text',text}), done=text=>({kind:'tool',text,status:'completed',detail:'详情'})
  host.messages=[answer('之前'),done('读文件'),{kind:'thought',text:'分析'},done('检查'),answer('之后'),
    done('单次'),answer('最后'),{kind:'tool',text:'处理中',status:'in_progress'}]
  await host.$nextTick()
  const visible=selector=>all(selector).filter(node=>node.offsetHeight)
  check(all('.step-group').length===2 && visible('article.text').length===3,'answer boundaries')
  check(visible('article.tool').length===1 && !visible('article.thought').length,'tool visibility')
  el('.step-group').click(); await host.$nextTick()
  check(visible('article.tool').length===3 && visible('article.thought').length===1,'independent groups')
  el('article.tool summary').click(); await host.$nextTick()
  check(el('article.tool details').open,'inner disclosure')
  el('.step-group').click(); await host.$nextTick()
  check(visible('article.tool').length===1,'collapse again')
  host.messages.at(-1).status='completed'; await host.$nextTick()
  check(all('.step-group').length===3 && !visible('article.tool').length,'live completion')

  const input=host.$refs.input
  input.focus(); input.select()
  let reads=0, copied=''
  const clipboard={writeText:async value=>copied=value,read:async()=>{throw Error('text only')},
    readText:async()=>{reads++;return copied}}
  Object.defineProperty(navigator,'clipboard',{value:clipboard})
  await copyChatText('来自系统'); check(!reads,'copy must not read clipboard')
  await host.pasteChat(input,()=>true)
  check(reads===1 && host.draft==='来自系统','plain text fallback')
  clipboard.read=async()=>[{types:['image/png','text/plain'],getType:async type=>{
    check(type==='text/plain','prefer text'); return new Blob(['混合内容'])
  }}]
  input.select(); await host.pasteChat(input,()=>true)
  check(host.draft==='混合内容','mixed clipboard')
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

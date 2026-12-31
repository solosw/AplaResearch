package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
)

func TestMarkdownLinkMethods(t *testing.T) {
	for _, method := range []string{"workspace.openEditor", "workspace.openURL"} {
		if !slices.Contains(methods, method) || slices.Contains(rpcMethods, method) {
			t.Fatalf("%s must be available only through the page bridge", method)
		}
	}
}

func TestMarkdownLinksBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
const mount = attachments.mounted
let host
attachments.mounted = function(){host=this;mount.call(this)}
const check=(ok,msg)=>{if(!ok) throw Error(msg)}
const until=async(fn,msg)=>{for(let i=0;i<120;i++){if(await fn())return;await new Promise(r=>setTimeout(r,20))}throw Error(msg)}
async function run(){
  await until(()=>host?.workspace,'mount')
  const q='\x60', initial=location.href
  host.follow=false
  host.messages=[{kind:'text',text:'## 第一个 标题\n\n## 第一个 标题'},{kind:'user',text:'test'},{kind:'text',text:[
    '[**网站**](https://example.invalid/docs?a=1&b=2#top) <http://example.invalid/a> 裸链接：https://example.invalid/page.md。',
    '[重复标题](#第一个-标题-1) [缺失](#missing) [拒绝](https://example.invalid/deny) [文档](notes/read%20me.md#L2)',
    '![远程图片](https://example.invalid/image.png) [脚本](javascript:alert(1)) [数据](data:text/html,hello) [未知](ftp://example.invalid/hello)',
    '[空凭据](https://@example.invalid/bad) [编码](javascript%3Aalert) [换行](https://example.invalid/a&#10;b)',
    '[凭据](https://user:pass@example.invalid/a) [控制符](https://example.invalid/%0d%0a) [歧义](https://example.invalid/%5cfoo) [无协议](//example.invalid/a)',
    'https://user:pass@example.invalid/no https://user@example.invalid/never '+q+'https://example.invalid/code'+q,
    '~~~\nhttps://example.invalid/fence\n~~~',
    '## 第一个 **标题**', '段落\n'.repeat(30),
    '<details>\n<summary>展开</summary>\n\n## 第一个 标题\n\n</details>', '段落\n'.repeat(25),
  ].join('\n\n')}]
  await host.$nextTick()
  const answer=[...document.querySelectorAll('.answer')].at(-1)
  const links=[...answer.querySelectorAll('.md-link')]
  check(links.length===6,'unexpected links '+links.map(b=>b.title).join('|'))
  check(links[0].title==='https://example.invalid/docs?a=1&b=2#top' && links[2].title==='https://example.invalid/page.md','wrong tooltip')
  check(!answer.querySelector('a,[href],img,[src],iframe') && answer.querySelectorAll('.path-link').length===1,'unexpected navigation or file link')
  const count=async()=>await apla.call('chat.action',{})
  check(await count()===0,'automatic open')
  links[3].click()
  await host.$nextTick()
  check(document.activeElement===answer.querySelector('details h2') && answer.querySelector('details').open && host.$refs.feed.scrollTop>0,'heading not scoped, focused or revealed')
  links[4].click();await host.$nextTick()
  check(host.error.includes('标题') && await count()===0,'missing heading')
  host.error=''
  links[0].querySelector('strong').click();links[1].click();links[2].click();answer.querySelector('.path-link').click()
  links[5].click()
  await until(()=>host.error.includes('模拟拒绝'),'opener error not surfaced '+host.error)
  await until(async()=>await count()===5,'missing or duplicate opens')
  check(location.href===initial && !window.injected,'unexpected page navigation')
}
setTimeout(()=>run().then(()=>apla.call('test.done',{ok:true})).catch(e=>apla.call('test.done',{error:String(e)})))
`
	for _, region := range []string{"right", ""} {
		t.Run("region="+region, func(t *testing.T) {
			var mu sync.Mutex
			var opened []string
			runChatBrowser(t, browser, "335,600", source("acp-workbench-chat-right", region)+exercise, func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
				switch method {
				case "chat.info":
					return json.RawMessage(`{"workspace":"/work","agents":[{"name":"Demo"}]}`), nil
				case "chat.action":
					mu.Lock()
					defer mu.Unlock()
					return json.Marshal(len(opened))
				case "workspace.openEditor", "workspace.openURL":
					var arg struct {
						URL, Path    string
						Line, Column int
					}
					if err := json.Unmarshal(raw, &arg); err != nil {
						return nil, err
					}
					if method == "workspace.openEditor" && (arg.Line != 2 || arg.Column != 0) {
						return nil, errors.New("wrong line or column")
					}
					mu.Lock()
					opened = append(opened, method+" "+arg.URL+arg.Path)
					mu.Unlock()
					if arg.URL == "https://example.invalid/deny" {
						return nil, errors.New("模拟拒绝")
					}
				}
				return json.RawMessage(`{"ok":true}`), nil
			})
			mu.Lock()
			defer mu.Unlock()
			slices.Sort(opened)
			want := []string{
				"workspace.openEditor notes/read me.md",
				"workspace.openURL http://example.invalid/a",
				"workspace.openURL https://example.invalid/deny",
				"workspace.openURL https://example.invalid/docs?a=1&b=2#top",
				"workspace.openURL https://example.invalid/page.md",
			}
			if !slices.Equal(opened, want) {
				t.Fatalf("unexpected opens: %q", opened)
			}
		})
	}
}

func TestMarkdownBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
const mount = attachments.mounted
let host, copied, updates = 0
attachments.mounted = function() { host = this; mount.call(this) }
Transcript.updated = () => updates++
const check = (ok, message) => { if (!ok) throw Error(message) }
const el = selector => document.querySelector(selector)
const tick = () => host.$nextTick()
const push = async text => { host.receive({kind:'text',text}); await tick() }
const run = async () => {
  Object.defineProperty(navigator,'clipboard',{value:{writeText: async text => { copied = text }}})
  const q = '\x60', fence = q.repeat(4)
  const dangerous = '<img src="https://example.invalid/x" onerror="window.injected=1"><script>window.injected=2</script>'
  const body = [
    '## **检查** '+q+'main.go'+q+' ##', '',
    '3. **先读 '+q+'a_b_c'+q+'**', '   - *嵌套* 和 _强调_', '     1. ~~旧~~', '4. 保留 \\* 和 foo_bar_baz', '',
    '> **备注**', '> > 引用', '', '---', '',
    '| 文件 | 描述 | 状态 | 数量 |', '| :--- | --- | :---: | ---: |',
    '| '+q+'a|b'+q+' | x\\|y | **正常** | 42 |', '',
    dangerous, '![x](https://example.invalid/img) [x](javascript:alert(1)) {{window.injected=3}}',
    '',q+'w'.repeat(900)+q,'',fence+'js data-id="1"',
    '  '+dangerous, q.repeat(3), '  **literal** '+ 'x'.repeat(5000),
  ].join('\n')
  host.messages = Array.from({length:150},(_,i)=>({kind:i%2?'user':'text',text:'### 消息 '+i+'\n\n'+('普通内容 '.repeat(30))}))
  host.receive({kind:'user',text:'**保持原样**'})
  host.receive({kind:'tool',id:'read',text:'检查',detail:dangerous,status:'pending'})
  await push(body)
  const article = el('.feed article:last-of-type'), answer = article.querySelector('.answer')
  const first = el('article .answer h3'), heading = answer.querySelector('h2'), table = answer.querySelector('table')
  const pre = answer.querySelector('pre'), initial = updates
  check(!el('article.user strong') && heading.textContent === '检查 main.go' && heading.querySelector('strong'),'heading or raw user text')
  check(answer.querySelector('ol').start===3 && answer.querySelector('ol ul ol del') && answer.querySelector('li strong code').textContent==='a_b_c','nested list')
  check(answer.querySelectorAll('em').length===2 && answer.textContent.includes('保留 * 和 foo_bar_baz'),'inline marks')
  check(answer.querySelector('blockquote blockquote p') && answer.querySelector('hr'),'quote and rule')
  const cells = table.rows[1].cells
  check(cells.length===4 && cells[0].textContent==='a|b' && cells[1].textContent==='x|y' && cells[2].querySelector('strong'),'table cells')
  check(cells[2].style.textAlign==='center' && cells[3].style.textAlign==='right','table alignment')
  check(!el('article :is(img, script, a, iframe, [src], [href], [onerror])') && !window.injected && answer.textContent.includes(dangerous),'agent content executed')
  check(pre.textContent.endsWith('x'.repeat(5000)) && answer.querySelector('.md-bar span').textContent==='js','unclosed fence')
  const feed = host.$refs.feed
  check(feed.scrollWidth <= feed.clientWidth+1 && pre.scrollWidth>pre.clientWidth && table.parentElement.scrollWidth>table.parentElement.clientWidth,'overflow outside scroll containers')
  host.draft='未发送'; host.elapsed++; await tick()
  for (let i=0;i<80;i++) await push('y')
  check(updates===initial && first===el('article .answer h3') && pre===answer.querySelector('pre'),'stream rerendered history')
  check(pre.querySelector('code').childNodes.length<=3,'one DOM node per delta')
  await push('\n'+q.repeat(2)); await push(q.repeat(2)+'\n\n### 完成')
  check(answer.querySelector('h2')===heading && table===answer.querySelector('table') && answer.querySelector('h3').textContent==='完成','stable blocks or closing fence')
  answer.querySelector('.md-copy').click(); await tick()
  check(copied === body.slice(body.indexOf('\n',body.indexOf(fence))+1)+'y'.repeat(80),'copy code changed content')
  article.querySelector('.copy').click(); await tick()
  check(copied===host.messages.at(-1).text,'copy message lost Markdown')
  el('article.tool summary').click()
  host.receive({kind:'tool',id:'read',status:'completed',detail:'done'}); await tick()
  check(el('article.tool details').open && el('article.tool pre').textContent==='done' && el('article.tool .completed'),'tool interaction')
  await host.load('prior',true); await tick()
  check(host.messages[0].text==='older' && article===el('.feed article:last-of-type') && el('article.tool details').open,'prepend reset message state')
  const sample = '# 标题\r\n\r\nA | B\r\n--- | ---\r\n1 | 2\r\n\r\n~~~sh\r\na\r\n~~~\r\n\r\n**结束**'
  host.messages.at(-1).text = ''; await tick()
  for (const char of sample) await push(char)
  check(answer.querySelector('pre')?.textContent==='a' && answer.querySelector('strong')?.textContent==='结束','CRLF fence or replacement')
  const compareHistory = () => {
    const expected = document.createElement('div')
    Vue.render(Vue.h(Answer,{message:{kind:'text',text:host.messages.at(-1).text}}),expected)
    check(answer.isEqualNode(expected.firstElementChild),'stream and history differ: '+answer.innerHTML.slice(0,210)+' / '+expected.firstElementChild.innerHTML.slice(0,210))
    Vue.render(null,expected)
  }
  compareHistory()
  host.messages.at(-1).text = 'x | y\n--- | ---\n1 | 2\n'; await tick()
  const row = answer.querySelector('tbody tr')
  for (let i=0;i<60;i++) { await push(String(i)); await push(' | abc'); await push('d\n') }
  await push('### 结束')
  check(row===answer.querySelector('tbody tr') && answer.querySelectorAll('tbody tr').length===61 &&
        answer.querySelector('tbody tr:last-child td:last-child').textContent==='abcd' && answer.querySelector('h3'),'incremental table')
  compareHistory()
  const change = async text => { host.messages.at(-1).text = text; await tick() }
  await change('标题\n===\n\n- [x] **完成**\n- [ ] 未完成\n\n[文档][docs] ![预览](https://example.invalid/x) &amp; ***强调***\n\n')
  await push('[docs]: https://example.invalid/docs')
  check(answer.querySelector('h1')?.textContent==='标题' && answer.querySelector('em strong'),'setext or emphasis')
  check(answer.querySelector('input:checked:disabled') && answer.querySelector('input:not(:checked):disabled') && answer.querySelector('.md-task strong')?.textContent==='完成','task list')
  check(answer.querySelector('.md-link')?.textContent==='文档' && answer.querySelector('.md-image')?.textContent==='预览' && !answer.querySelector('a,img,[src],[href]') && answer.textContent.includes(' & '),'link labels and entities')
  compareHistory()
  const script = 'const name = "<img onerror=alert(1)>";\nconsole.log(name, 23)'
  await change('~~~js\n')
  for (const chunk of [script.slice(0,14),script.slice(14),'\n~~']) await push(chunk)
  const pane = answer.querySelector('pre')
  check(!pane.querySelector('span') && pane.textContent===script+'\n~~','open code content')
  await push('~')
  const keyword = pane.querySelector('.hljs-keyword')
  check(keyword?.textContent==='const' && pane.querySelector('.hljs-number')?.textContent==='23' && !pane.querySelector('img') && pane.textContent===script,'highlighted code')
  check(getComputedStyle(keyword).color!==getComputedStyle(pane.querySelector('code')).color,'keyword color')
  answer.querySelector('.md-copy').click(); await tick()
  check(copied===script,'copy highlighted code')
  await change('> ~~~python\n> def greet():\n>     return 1\n> ~~~\n\n    indent <b>\n\n~~~unknown\nfoo\n~~~')
  check(answer.querySelector('blockquote .hljs-keyword')?.textContent==='def' && answer.querySelectorAll('pre')[1]?.textContent==='indent <b>' && !answer.querySelector('b') && !answer.querySelector(':scope > div.md-code:last-child pre span'),'nested or unknown code '+answer.innerHTML.slice(-600))
  await change('~~~vue\n<template><div>{{ user }}</div></template>\n~~~')
  check(answer.querySelector('.hljs-name')?.textContent==='template' && !answer.querySelector('template'),'Vue SFC highlighting')
  await change('')
  const mixed = '标题\n===\n\n1. 嵌套\n   - 列表\n\nA|B\n---|---\n'+q+'a||b'+q+'|2\n3|4\n\n~~~go\nvar n = 1\n~~~\n\n下一段\n\nX|Y\n---|---\n1|2\n\n结束'
  for (const char of mixed) await push(char)
  compareHistory()
  check(answer.querySelector('td code')?.textContent==='a||b' && answer.querySelectorAll('table').length===2,'consecutive pipes or tables')
  await change('~~~go\n')
  for (let i=0;i<512;i++) await push('x'.repeat(511)+'\n')
  check(answer.querySelector('pre code').childNodes.length<=33,'large stream DOM growth')
  await push('~~~')
  check(answer.querySelector('pre').textContent.length===262143 && !answer.querySelector('pre span'),'large code fallback')
  compareHistory()
  await push('\n')
  const parse = markdown.parse
  let maxInput = 0
  markdown.parse = function(source,env) { maxInput = Math.max(maxInput,source.length); return parse.call(this,source,env) }
  await push('尾段')
  await push('\n\n表头 | 结果\n--- | ---\n')
  for (let i=0;i<80;i++) await push(i+' | 正常\n')
  markdown.parse = parse
  check(maxInput<100,'reparsed completed code or table rows')
  compareHistory()
  check(el('#error').hidden && host.draft==='未发送','Vue state')
}
setTimeout(()=>run().then(()=>apla.call('test.done',{ok:true})).catch(e=>apla.call('test.done',{error:String(e)})))
`
	runChatBrowser(t, browser, "238,610", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method == "chat.read" {
			return json.RawMessage(`{"messages":[{"kind":"user","text":"older"}]}`), nil
		}
		if method == "chat.info" {
			return json.RawMessage(`{"workspace":"/work","agents":[{"name":"Demo"}]}`), nil
		}
		return json.RawMessage("{}"), nil
	})
}

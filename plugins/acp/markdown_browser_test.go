package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
)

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
  check(answer.querySelector('.md-link')?.textContent==='文档' && answer.querySelector('.md-image')?.textContent==='预览' && !answer.querySelector('a,img,[src],[href]') && answer.textContent.includes(' & '),'passive links and entities')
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

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// Drive the same component that ships with the plugin. Test text is handled by
// a mock on the page bridge so the browser never needs a model service.
func TestHistoryBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
const el = selector => document.querySelector(selector)
const until = async condition => {
 for (let i=0; i<300; i++) { if (condition()) return; await new Promise(r => setTimeout(r,20)) }
 throw Error(document.body.innerText)
}
const input = text => { const box=el('textarea'); box.value=text; box.dispatchEvent(new Event('input')) }
;(async()=>{
 await until(()=>el('.model')?.title.includes('Demo') && !el('[title="对话历史"]').disabled)
 if (!sessionStorage.getItem('reopened')) {
  input('保留草稿');el('[title="对话历史"]').click()
  await until(()=>el('.record'))
  el('.record').click()
  await until(()=>el('article.text')?.textContent.includes('这是回复'))
  if(el('textarea').value || el('.permission')) throw Error('crossed draft or permissions')
  await until(()=>el('.usage').title.includes('0 / 200')&&!el('.model').disabled)
  input('继续');el('.model').click();await until(()=>el('.setting'))
  el('.setting').click();await until(()=>el('.menu-title')?.textContent.includes('模型'))
  if(!el('.usage').title.includes('0 / 200') || el('textarea').value!=='继续') throw Error('wrong live context or draft')
  el('.model').click();await until(()=>!el('.send').disabled);el('.send').click()
  await until(()=>el('article.notice'))
  sessionStorage.setItem('reopened','true'); location.reload();return
 }
 await until(()=>el('article.text')?.textContent.includes('这是回复'))
 el('[title="新对话"]').click();await until(()=>el('.dialog .primary'));el('.dialog .primary').click()
 await until(()=>el('.empty') && !el('[title="对话历史"]').disabled)
 input('原始草稿'); el('[title="对话历史"]').click();await until(()=>el('.record')); el('.record').click()
 await until(()=>el('article.text')&&!el('[title="新对话"]').disabled)
 el('[title="新对话"]').click();await until(()=>el('.dialog .primary'));el('.dialog .primary').click()
 await until(()=>el('.empty') && el('textarea').value==='原始草稿')
 await apla.call('test.done',{ok:true})
})().catch(err=>apla.call('test.done',{error:String(err)}))
`
	runChatBrowser(t, browser, "340,620", source("standalone-window", "")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		json.Unmarshal(raw, &p)
		switch m {
		case "chat.info":
			return json.RawMessage(`{"workspace":"/work","agents":[{"name":"Demo"}]}`), nil
		case "chat.history":
			return json.RawMessage(`[{"id":"demo","title":"原问题","agent":"Demo","updated":1700000000000}]`), nil
		case "chat.read":
			if p.Thread != "demo" {
				t.Error("wrong record", p.Thread)
			}
			return json.RawMessage(`{"title":"原问题","revision":1,"usage":{"used":31,"size":100},"messages":[{"kind":"user","text":"原问题"},{"kind":"text","text":"这是"},{"kind":"text","text":"回复"}],"agent":"Demo"}`), nil
		case "chat.connect":
			if p.Thread == "" && p.Agent.Name == "Demo" {
				return json.RawMessage(`{"after":0}`), nil
			}
			if p.Thread != "demo" || p.Revision != 1 || p.Agent.Name != "Demo" || p.Text != "" {
				t.Errorf("unexpected connect %+v", p)
			}
			return json.RawMessage(`{"after":0}`), nil
		case "chat.send":
			if p.Thread != "demo" || p.Revision != 1 || p.Text != "继续" || !p.Refresh || p.After != 3 {
				t.Errorf("unexpected send %+v", p)
			}
			return json.RawMessage(`{"thread":"demo","revision":2,"after":3}`), nil
		case "chat.poll":
			if p.Thread == "" {
				return json.RawMessage(`{"after":1,"events":[{"kind":"ready","text":"Demo"}]}`), nil
			}
			if !p.Refresh {
				return json.Marshal(map[string]any{"after": p.After, "events": []event{}})
			}
			if p.Thread == "demo" && p.Revision == 1 && p.After == 0 {
				return json.RawMessage(`{"after":3,"events":[{"kind":"config","config":[{"id":"model","category":"model","currentValue":"a","options":[{"value":"a","name":"A"}]}]},{"kind":"usage","used":0,"size":200},{"kind":"ready","text":"Demo"}]}`), nil
			}
			if p.Thread != "demo" || p.Revision != 2 || p.After != 3 {
				t.Errorf("unexpected poll %+v", p)
			}
			return json.RawMessage(`{"after":4,"events":[{"kind":"notice","text":"续聊"}],"busy":false}`), nil
		}
		return json.RawMessage("true"), nil
	})
}

func TestHistoryActionsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	t.Chdir(t.TempDir())
	c := &chat{workspace: t.TempDir()}
	data, err := json.Marshal([]profile{{Name: "Demo", Command: c.workspace + "/missing-agent"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configFile, data, 0600); err != nil {
		t.Fatal(err)
	}
	id, err := reservePage(c.workspace, "right", false)
	if err != nil {
		t.Fatal(err)
	}
	log, _, err := beginTurn(c.workspace, params{Text: "初始会话", Agent: profile{Name: "Demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	const exercise = `
const el = selector => document.querySelector(selector)
const button = label => Array.from(document.querySelectorAll('.records button')).find(b => b.textContent===label && !b.disabled)
const until = async condition => {
 for (let i=0; i<300; i++) { if (condition()) return; await new Promise(r => setTimeout(r,20)) }
 throw Error(condition.toString() + ' ' + el('.records input')?.value + ' ' + document.body.innerText)
}
;(async()=>{
 await until(()=>el('.model') && !el('[title="对话历史"]').disabled)
 await until(()=>el('.alert')?.textContent.includes('未找到启动程序'))
 el('[title="Agent 设置"]').click();await until(()=>el('.dialog input'))
 const name=el('.dialog input');name.value='测试名称';name.dispatchEvent(new Event('input'))
 el('.dialog .primary').click();await until(()=>el('.model').title.includes('测试名称')&&!el('[title="对话历史"]').disabled)
 await until(()=>el('.alert')?.textContent.includes('配置已保存。未找到启动程序'))
 const draft=el('.composer textarea');draft.value='保留草稿';draft.dispatchEvent(new Event('input'))
 const more=async label=>{
   await until(()=>el('.record-more') && !el('.record-more').disabled && !el('.record-menu'))
   if (button(label)) throw Error('record actions not collapsed')
   el('.record-more').click();await until(()=>button(label));button(label).click()
 }
 el('[title="对话历史"]').click();await more('置顶')
 await more('取消置顶'); await more('归档')
 await until(()=>!el('.record') && button('查看归档'));button('查看归档').click()
 await more('恢复归档'); await until(()=>!el('.record') && button('返回历史'));button('返回历史').click()
 await more('重命名')
 await until(()=>el('.records input')?.value==='初始会话')
 const box=el('.records input');box.value='新名称';box.dispatchEvent(new Event('input'));button('保存').click()
 await until(()=>el('.record strong')?.textContent==='新名称' && !el('.record').disabled)
 el('.record').click();await until(()=>!el('.records') && !el('[title="对话历史"]').disabled)
 if(draft.value!=='保留草稿' || el('article')) throw Error('history replaced draft')
 el('[title="对话历史"]').click();await more('创建分支')
 await until(()=>!el('.records') && !el('[title="对话历史"]').disabled)
 el('[title="对话历史"]').click();await until(()=>el('.record strong')?.textContent==='分支 · 新名称')
 await more('删除');await until(()=>button('确认删除'));button('确认删除').click()
 await until(()=>el('.record strong')?.textContent==='新名称');await more('删除')
 await until(()=>button('确认删除'));button('取消').click();await more('删除')
 await until(()=>button('确认删除'));button('确认删除').click();await until(()=>el('.records')?.textContent.includes('暂无更多对话'))
 el('[title="关闭历史"]').click();el('[title="新对话"]').click()
 await until(()=>!el('[title="新对话"]').disabled)
 if(draft.value!=='保留草稿') throw Error('new chat replaced draft')
 el('.send').click();await until(()=>el('article.user') && !el('[title="对话历史"]').disabled)
 el('[title="对话历史"]').click();await more('删除')
 await until(()=>button('确认删除'));button('确认删除').click();await until(()=>el('.records')?.textContent.includes('暂无更多对话'))
 if(el('article')) throw Error('removed messages still visible')
 await apla.call('test.done',{ok:true})
})().catch(err=>apla.call('test.done',{error:String(err)}))
`
	opens := make(chan params, 3)
	runChatBrowser(t, browser, "340,620", source("acp-workbench-chat-"+id, "right")+exercise, func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch method {
		case "chat.connect":
			return json.RawMessage(`{"after":0}`), nil
		case "chat.open":
			opens <- p
			return json.RawMessage("true"), nil
		case "chat.send":
			if p.Draft != id || p.Window != "acp-workbench-chat-"+id || len(p.Instance) != 32 || p.Folder != c.workspace || p.Agent.Name != "测试名称" {
				t.Error("wrong draft", p)
			}
			turn, _, err := beginTurn(c.workspace, p)
			if err != nil {
				return nil, err
			}
			defer turn.close()
			if err := turn.record(event{Kind: "done", Text: "end_turn"}); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"thread": turn.id, "revision": turn.revision, "after": 0, "title": turn.title})
		case "chat.poll":
			return json.RawMessage(`{"events":[],"busy":false,"after":0}`), nil
		}
		result, err := c.call(ctx, method, p)
		if err != nil {
			return nil, err
		}
		return json.Marshal(result)
	})
	if len(opens) != 3 || (<-opens).ID != log.id || !validThread((<-opens).ID) || (<-opens).Region != "right" {
		t.Fatal("wrong page targets")
	}
}

func runChatBrowser(t *testing.T, browser, size, script string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error), env ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	done := make(chan string, 2)
	page, err := vuepage.Open(script, append(methods, "test.done"), func(ctx context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		if m == "test.done" {
			done <- string(raw)
			return json.RawMessage("true"), nil
		}
		return call(ctx, m, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--user-data-dir="+t.TempDir(), "--window-size="+size, "--no-first-run", "--disable-background-networking", "--disable-component-update", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--app="+page.URL())
	cmd.Env = append(os.Environ(), env...)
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
		if !strings.Contains(result, `"ok":true`) {
			t.Fatal(result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

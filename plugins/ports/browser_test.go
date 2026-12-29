package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestPortsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run the panel in Chrome")
	}
	for _, size := range []string{"330,480", "1120,550"} {
		t.Run(size, func(t *testing.T) { testPortsBrowser(t, browser, size) })
	}
}

func testPortsBrowser(t *testing.T, browser, size string) {
	// Drive the actual form and timer through the embedded Vue runtime. Stub
	// the SSH endpoint and clipboard to keep this independent of user data.
	const drive = `
let copied
Object.defineProperty(navigator,'clipboard',{value:{writeText: async value => { copied=value }}})
const get = selector => document.querySelector(selector)
const until = async (test, message) => {
  for(let i=0;i<120;i++) {
    if(test()) return
    await new Promise(resolve=>setTimeout(resolve,50))
  }
  throw new Error(message)
}
const fill = (name,value) => {
  const field=get('[name='+name+']')
  field.value=value
  field.dispatchEvent(new Event('input',{bubbles:true}))
}
async function drive() {
  const assert = (ok, message) => { if (!ok) throw new Error(message) }
  const checkWidth = () => assert(document.documentElement.scrollWidth <= innerWidth,'horizontal overflow')
  const key = (name, key, isComposing = false) => get('[name='+name+']').dispatchEvent(new KeyboardEvent('keydown',{key,bubbles:true,cancelable:true,isComposing}))
  const opened = () => get('form').style.display !== 'none'
  const expand = async () => {
    if (!opened()) get('.add').click()
    await until(()=>opened() && !get('.refresh-ssh')?.disabled,'form did not expand')
  }
  const state = async id => {
    await apla.call('fixture',{id})
    get('.refresh-ssh').click()
    await until(()=>!get('.refresh-ssh')?.disabled,'refresh stalled')
  }
  const stop = async () => {
    get('article .stop').click()
    await until(()=>!get('article') && !get('.add').disabled,'mapping did not stop')
  }
  await until(()=>get('.incoming') && get('.saved') && get('form .connection span')?.textContent.includes('alice@lab:2222'),'missing initial state')
  assert(!opened() && !get('article') && !get('select'),'expected one auto-selected host and no background mapping')
  await expand()
  assert(get('form').querySelectorAll('input').length===2 && document.activeElement.name==='remotePort','wrong default focus or fields')
  assert(!get('[name=target],.settings,.risk,[type=checkbox]') && !/复用|独立|隧道|UDP|高级设置/.test(document.body.innerText),'legacy controls visible')
  for (const value of ['','0','1.5','65536']) {
    fill('remotePort',value)
    assert(!get('[name=remotePort]').validity.valid,'invalid service accepted '+value)
  }
  key('remotePort','Escape')
  await until(()=>!opened() && document.activeElement===get('.add'),'escape did not restore focus')
  await apla.call('fixture',{id:'reconnected'})
  await expand()
  const pasted = new DataTransfer()
  pasted.setData('text/plain','http://localhost:\x1b[1m8070\x1b[0m https://[::1]:8070 http://0.0.0.0:8080 http://elsewhere:8000')
  get('[name=remotePort]').dispatchEvent(new ClipboardEvent('paste',{clipboardData:pasted,bubbles:true,cancelable:true}))
  await until(()=>get('[name=remotePort]').value==='8070','did not recognize port')
  fill('localPort','12345')
  get('.directions button:last-child').click()
  await until(()=>get('[name=localPort]').required && get('[name=localPort]').value==='8070' && get('[name=remotePort]').value==='12345','direction lost service or listener')
  get('.directions button').click()
  await until(()=>get('[name=remotePort]').required && !get('[name=localPort]').required,'forward form missing')
  fill('localPort','')
  key('remotePort','Enter',true)
  assert(!get('.primary').disabled,'unexpected permission checkbox')
  key('remotePort','Enter')
  await until(()=>get('.problem')?.textContent.includes('授权已取消') && !get('.primary').disabled,'missing authorization error')
  fill('remotePort','8080')
  get('.primary').click()
  await until(()=>get('article.running'),'forward mapping not running')
  assert(!opened() && get('.address').textContent==='http://localhost:41000','wrong local address')
  get('.browse').click()
  get('.copy').click()
  await until(()=>copied==='http://localhost:41000','wrong copy')
  await expand()
  fill('remotePort','8080')
  get('.primary').click()
  await until(()=>get('.problem')?.textContent.includes('已有映射'),'duplicate not detected')
  checkWidth()
  await stop()
  get('.directions button:last-child').click()
  await until(()=>get('[name=localPort]').required,'no local service input')
  fill('localPort','7897')
  get('.primary').click()
  await until(()=>get('article.failed'),'missing failed route')
  checkWidth()
  await apla.call('fixture',{id:'other'})
  get('article .tools button:not(.icon)').click()
  await until(()=>get('.problem')?.textContent.includes('alice@lab:2222'),'retry switched hosts')
  assert(!opened(),'retry opened on wrong host')
  await apla.call('fixture',{id:'multi'})
  get('article .tools button:not(.icon)').click()
  await until(()=>opened() && !get('.primary').disabled,'retry did not find original login')
  assert(get('[name=localPort]').value==='7897' && get('[name=remotePort]').value==='' && !get('select') && get('article.failed'),'retry changed auto or authorized itself')
  get('.primary').click()
  await until(()=>get('article.starting'),'initial state missing')
  assert(get('.copy').disabled && !get('.address').textContent.includes(':0'),'copy before allocation')
  await until(()=>get('article.running'),'reverse status not refreshed')
  assert(!get('.browse') && get('.route').textContent.includes('本机 → alice@lab') && get('.traffic').textContent.includes('127.0.0.1:7897'),'reverse row incorrect')
  get('.copy').click()
  await until(()=>copied==='127.0.0.1:42000','wrong reverse address')
  await stop()
  get('.incoming button:last-child').click()
  await until(()=>get('.incoming')?.textContent.includes('second'),'second draft missing')
  get('.incoming button').click()
  await until(()=>get('form .draft') && get('[name=localPort]').value==='9401','draft not reviewed')
  key('localPort','Enter')
  get('form .draft button').click()
  await until(()=>!get('form .draft') && get('select') && !get('[name=localPort]').value,'draft not discarded')
  get('select').value='other'
  get('select').dispatchEvent(new Event('change',{bubbles:true}))
  fill('localPort','7897')
  fill('remotePort','7890')
  get('.primary').click()
  await until(()=>get('article.running') && get('.route').textContent.includes('bob@dev'),'multi-host selection lost')
  checkWidth()
  await stop()
  await expand()
  await state('offline')
  await until(()=>get('.primary').disabled && document.body.innerText.includes('SSH 服务器'),'offline fallback')
  await state('multi')
  await until(()=>get('select') && get('.primary').disabled,'multiple connections implicitly selected')
  get('.saved button').click()
  await until(()=>get('[name=remotePort]').value==='9000' && get('[name=localPort]').value==='' && !get('.primary').disabled,'saved auto mapping not restored')
  assert(!get('article') && !get('select'),'restore authorized itself or changed host')
  await state('other')
  await until(()=>get('.primary').disabled && get('form .problem')?.textContent.includes('已断开'),'lost connection changed pending host')
  await state('multi')
  await until(()=>!get('.primary').disabled,'original server not recovered')
  get('.primary').click()
  await until(()=>get('article.running') && !get('.saved'),'restored mapping missing or duplicated')
  await stop()
  get('.saved button:last-child').click()
  await until(()=>!get('.saved'),'did not forget saved mapping')
  await expand()
  await state('remote')
  await until(()=>!get('select') && get('form .connection span')?.textContent.includes('bob@dev'),'SSH workspace missing own host')
  fill('remotePort','8080')
  fill('localPort','18080')
  key('remotePort','Enter')
  await until(()=>get('article.running'),'remote workspace failed')
  assert(!get('.browse,button.address') && get('.address').textContent==='127.0.0.1:18080' && get('.route').textContent.includes('bob@dev → 本机'),'wrong SSH workspace target or actions')
  checkWidth()
  await stop()
  await expand()
  get('.directions button:last-child').click()
  await until(()=>get('[name=localPort]').required,'SSH workspace reverse direction unavailable')
  fill('localPort','7897')
  key('remotePort','Enter')
  await until(()=>get('article.running'),'SSH workspace reverse mapping failed')
  assert(!get('.browse') && get('.address').textContent==='127.0.0.1:7897','wrong SSH workspace reverse address')
  checkWidth()
}
drive().then(()=>apla.call('report',{}),err=>apla.call('report',{failure:err.message+' '+document.body.innerText}))
`
	type start struct {
		id, target    string
		port          int
		reverse       bool
		local, remote int
	}
	starts := []start{
		{"new", "alice@lab", 2222, false, 0, 8070},
		{"new", "alice@lab", 2222, false, 0, 8080},
		{"new", "alice@lab", 2222, true, 7897, 0},
		{"latest", "alice@lab", 2222, true, 7897, 0},
		{"other", "bob@dev", 22, true, 7897, 7890},
		{"latest", "alice@lab", 2222, false, 0, 9000},
		{"other", "bob@dev", 22, false, 18080, 8080},
		{"other", "bob@dev", 22, true, 7897, 0},
	}
	var drafts, sent atomic.Int32
	var sshState, active atomic.Value
	var browsed, forgotten atomic.Bool
	results := make(chan string, 1)
	closed := make(chan struct{}, 1)
	page, err := vuepage.Open(pageJS+drive, append([]string{"report", "fixture"}, methods...), func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		var req struct {
			Session, ID, Failure, Key string
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if method == "report" {
			results <- req.Failure
			return json.RawMessage("true"), nil
		}
		if method == "ports.open" {
			return json.RawMessage(`{"session":"demo","host":"core-1"}`), nil
		}
		if method == "ports.take" {
			switch drafts.Add(1) {
			case 1:
				return json.RawMessage(`{"caller":"first","params":{"remotePort":9040}}`), nil
			case 2:
				return json.RawMessage(`{"caller":"second","params":{"target":"alice@lab","sshPort":2222,"reverse":true,"localPort":9401}}`), nil
			default:
				return json.RawMessage("null"), nil
			}
		}
		if method == "fixture" {
			sshState.Store(req.ID)
			return json.RawMessage("true"), nil
		}
		if method == "ports.sshInfo" {
			alice := map[string]any{"id": "old", "name": "Test server", "user": "alice", "host": "lab", "port": 2222, "connected": true}
			bob := map[string]any{"id": "other", "name": "Dev", "user": "bob", "host": "dev", "port": 22, "connected": true}
			state := sshState.Load()
			connections := []any{alice}
			switch state {
			case "reconnected":
				alice["id"] = "new"
			case "offline":
				connections = []any{}
			case "other", "remote":
				connections = []any{bob}
			case "multi":
				alice["id"] = "latest"
				connections = []any{bob, alice}
			}
			return json.Marshal(map[string]any{"remote": state == "remote", "connections": connections})
		}
		if req.Session != "demo" {
			return nil, errors.New("missing session")
		}
		switch method {
		case "ports.saved", "ports.forget":
			if method == "ports.forget" {
				if req.Key != "saved" {
					return nil, errors.New("wrong key")
				}
				forgotten.Store(true)
			}
			if forgotten.Load() {
				return json.RawMessage(`{"items":[]}`), nil
			}
			return json.RawMessage(`{"items":[{"key":"saved","target":"alice@lab","sshPort":2222,"reverse":false,"remotePort":9000,"localPort":0}]}`), nil
		case "ports.start":
			n := int(sent.Add(1)) - 1
			if n >= len(starts) {
				return nil, errors.New("unexpected automatic start")
			}
			s := starts[n]
			endpoint := func(listen bool, port, other int) map[string]any {
				op, preferred := "dial", 0
				if listen {
					op = "listen"
					if port == 0 {
						preferred = other
					}
				}
				return map[string]any{"operation": op, "host": "127.0.0.1", "port": port, "preferred": preferred}
			}
			fields := map[string]any{
				"session": "demo", "connectionId": s.id, "target": s.target, "sshPort": s.port, "localPort": s.local, "remotePort": s.remote, "reverse": s.reverse,
				"ssh": map[string]any{"id": s.id, "server": s.target, "serverPort": s.port, "local": endpoint(!s.reverse, s.local, s.remote), "remote": endpoint(s.reverse, s.remote, s.local)},
			}
			expected, _ := json.Marshal(fields)
			var got, want map[string]any
			if json.Unmarshal(raw, &got) != nil || json.Unmarshal(expected, &want) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("start %d: got %s, want %s", n, raw, expected)
				return nil, errors.New("wrong start parameters")
			}
			if n == 0 {
				return nil, errors.New("授权已取消")
			}
			delete(fields, "session")
			delete(fields, "ssh")
			fields["id"], fields["status"], fields["auto"] = "one", "running", s.local == 0 || s.remote == 0
			response := func() []byte { b, _ := json.Marshal(map[string]any{"items": []any{fields}}); return b }
			if s.local == 0 {
				fields["localPort"] = 41000
			}
			if s.reverse && s.remote == 0 {
				fields["remotePort"] = s.local
			}
			if n == 2 {
				fields["status"], fields["error"], fields["remotePort"] = "failed", "已断开", 42001
			}
			if n == 3 {
				fields["remotePort"] = 42000
				active.Store(response())
				fields["status"], fields["remotePort"] = "starting", 0
				return response(), nil
			}
			reply := response()
			active.Store(reply)
			return reply, nil
		case "ports.list":
			return active.Load().([]byte), nil
		case "ports.browse":
			if req.ID != "one" {
				return nil, errors.New("wrong browser target")
			}
			browsed.Store(true)
			return json.RawMessage(`{"ok":true}`), nil
		case "ports.stop":
			if req.ID != "one" {
				return nil, errors.New("wrong mapping")
			}
			return json.RawMessage(`{"items":[]}`), nil
		case "ports.close":
			closed <- struct{}{}
			return json.RawMessage("true"), nil
		default:
			return nil, errors.New("unexpected method")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--window-size="+size, "--user-data-dir="+t.TempDir(), "--disable-background-networking", "--disable-component-update", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", page.URL())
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
	case problem := <-results:
		if problem != "" {
			t.Fatal(problem)
		}
	case <-ctx.Done():
		t.Fatal("browser did not complete test")
	}
	if int(sent.Load()) != len(starts) {
		t.Fatal("wrong number of authorized starts", sent.Load())
	}
	if !browsed.Load() {
		t.Fatal("browser action was not sent")
	}
	page.Close()
	page.WaitForWorkers()
	select {
	case <-closed:
	default:
		t.Fatal("missing lease cleanup")
	}
}

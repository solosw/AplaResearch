package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// Mount the shipped component with a local, non-privileged browser session.
// The native branch must work without the web IntersectionObserver.
func TestBrowserPanel(t *testing.T) {
	chrome := os.Getenv("APLA_VUE_BROWSER")
	if chrome == "" {
		t.Skip("set APLA_VUE_BROWSER to run panel tests")
	}
	const drive = `
const actions=[]
let failPoll=false,loading=true,polls=0,mode='control',tabs=[],copied=[]
const command='/tmp/My Agent/browser',binding='/tmp/My Agent/资料 1/mcp.json'
Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>copied.push(text)}})
const frame=document.createElement('canvas').toDataURL('image/jpeg').split(',')[1]
window.apla={native,
 call:async (method,p)=>{
  if(method==='browser.start')return {session:'fake',command,binding}
  if(method==='browser.poll' && failPoll){failPoll=false;throw Error('lost connection')}
  if(method==='browser.poll'){
    polls++
    if(loading)return {ready:true,frame,mode,url:'about:blank'}
    return {ready:true,frame:p.frameID==='same'?'':frame,frameID:'same',profileSlot:1,mode,tabs,url:'https://www.baidu.com/'}
  }
  if(method==='browser.action'){
    actions.push(p)
    if(p.action==='access')mode=p.mode
    if(p.action==='switch_tab')tabs=tabs.map(t=>({...t,active:t.tabId===p.tabId}))
    if(p.action==='close_tab')tabs=tabs.filter(t=>t.tabId!==p.tabId).map(t=>({...t,active:true}))
  }
  return {ok:true}
 },keepAlive:async()=>()=>{}
}
if(native) window.IntersectionObserver=undefined
const app=Vue.createApp(component)
const vm=app.mount('#app')
const click=s=>document.querySelector(s).click()
const check=(value,label)=>{if(!value)throw Error(label)}
const tick=()=>Vue.nextTick()
async function verify(){
 await new Promise(resolve=>setTimeout(resolve,50))
 if(!native)vm.visible=true
 await vm.poll();await tick()
 check(vm.mode==='control' && vm.ready && !vm.frame && vm.draft==='https://www.baidu.com/' && !document.querySelector('.address input').disabled,'blank startup or blocked navigation')
 loading=false;await vm.poll();await tick()
 check(document.querySelector('.frame') && !vm.failure,'no frame '+vm.failure)
 const session=vm.session
 failPoll=true;await vm.poll();await tick()
 check(vm.retries===1 && !vm.failure && vm.frame,'temporary failure discarded frame')
 await new Promise(resolve=>setTimeout(resolve,350))
 check(vm.retries===0 && vm.session===session && !vm.failure && !actions.length,'poll did not recover')
 vm.draft='https://account:secret@example.invalid/';await tick()
 click('[aria-label="前往"]');await tick()
 check(!actions.length && vm.notice,'credentials allowed')
 const before=polls
 vm.draft='localhost:5173';await tick()
 click('[aria-label="前往"]');await tick()
 check(actions[0]?.url==='http://localhost:5173/','navigation')
 await new Promise(resolve=>setTimeout(resolve,35))
 check(polls>before && vm.frame && vm.profileSlot===1,'late refresh or lost frame')
 if(native){
  vm.pointer({normalizedX:0.5,normalizedY:1});await tick()
  check(actions[1]?.action==='click' && actions[1].x===Math.round(vm.frameWidth/2) && actions[1].y===vm.frameHeight-1,'image click')
  vm.keyboard='测试';await tick();click('.row button');await tick()
  check(actions[2]?.text==='测试' && !vm.keyboard,'text')
  vm.draft='localhost:5174';await tick()
  document.querySelector('.address input').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));await tick()
  check(actions[3]?.url==='http://localhost:5174/','address enter')
 }
 const count=actions.length
 click('[data-mode]');await tick()
 check(vm.mode==='control' && !document.querySelector('.choices'),'not default control')
 click('.panel .primary');await tick();await tick()
 check(document.querySelector('.panel [role=status]').textContent==='已复制完整配置','copy status')
 for(const button of document.querySelectorAll('.copies button')){button.click();await tick()}
 const full=JSON.stringify({name:'apla-browser',command,args:['--mcp',binding]},null,2)
 check(JSON.stringify(copied)===JSON.stringify([full,'apla-browser',command,'--mcp\n'+binding]),'wrong clipboard contents')
 check(actions.length===count,'copy changed browser state')
 if(!native){
  Object.defineProperty(navigator,'clipboard',{value:undefined})
  document.execCommand=op=>op==='copy' && copied.push(document.activeElement.value)>0
  click('.copies button:last-child');await tick()
  check(copied[4]==='--mcp\n'+binding && document.querySelector('.config').value===full,'copy fallback')
  document.execCommand=()=>false
  click('.copies button:last-child');await tick();await tick()
  const field=document.querySelector('.config')
  check(field.value.slice(field.selectionStart,field.selectionEnd)==='--mcp\n'+binding,'manual fallback selection')
 }
 click('[aria-label="关闭 MCP"]');await tick();await tick()
 check(actions[count]?.mode==='off' && vm.mode==='off','disable MCP')
 click('[aria-label="开启 MCP"]');await tick();await tick()
 check(actions[count+1]?.mode==='control' && vm.mode==='control','restore MCP')
 click('[aria-label="关闭设置"]');await tick()
 tabs=[{tabId:11,title:'A',active:true},{tabId:23,title:'B',active:false}]
 await vm.poll();await tick()
 const select=document.querySelector('.tabs select')
 check(select.value==='11','active tab')
 select.value='23';select.dispatchEvent(new Event('change'));await tick()
 await vm.poll();await tick()
 check(actions[count+2]?.action==='switch_tab' && actions[count+2].tabId===23 && vm.activeTab.tabId===23,'switch tab')
 click('[aria-label="关闭当前页面"]');await tick()
 await vm.poll();await tick()
 check(actions[count+3]?.action==='close_tab' && actions[count+3].tabId===23 && !document.querySelector('.tabs'),'close tab')
 app.unmount()
}
verify().then(()=>document.title='panel-ok',e=>document.title='failed: '+e.message)
`
	for _, native := range []bool{false, true} {
		t.Run("native="+strconv.FormatBool(native), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html;charset=utf-8")
				io.WriteString(w, `<!doctype html><title>running</title><div id="app"></div><script src="/panel.js"></script>`)
			})
			mux.HandleFunc("/panel.js", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/javascript;charset=utf-8")
				io.WriteString(w, vuepage.VueSource()+"\n;const native="+strconv.FormatBool(native)+";\n"+strings.Replace(pageJS, "export default {", "const component = {", 1)+"\n;"+drive)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, chrome, "--headless", "--disable-background-networking", "--disable-component-update", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+t.TempDir(), "--virtual-time-budget=1000", "--dump-dom", srv.URL).Output()
			if err != nil || !strings.Contains(string(out), "<title>panel-ok</title>") {
				t.Fatalf("%v %.400s", err, out)
			}
		})
	}
}

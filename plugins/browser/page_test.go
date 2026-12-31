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
let failPoll=false
const frame=document.createElement('canvas').toDataURL('image/jpeg').split(',')[1]
window.apla={native,
 call:async (method,p)=>{
  if(method==='browser.start')return {session:'fake',command:'browser',binding:'test'}
  if(method==='browser.poll' && failPoll){failPoll=false;throw Error('lost connection')}
  if(method==='browser.poll')return {frame,mode:'off',url:'about:blank'}
  if(method==='browser.action')actions.push(p)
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
 check(document.querySelector('.frame') && !vm.failure,'no frame '+vm.failure)
 const session=vm.session
 failPoll=true;await vm.poll();await tick()
 check(vm.retries===1 && !vm.failure && vm.frame,'temporary failure discarded frame')
 await new Promise(resolve=>setTimeout(resolve,350))
 check(vm.retries===0 && vm.session===session && !vm.failure && !actions.length,'poll did not recover')
 vm.draft='https://account:secret@example.invalid/';await tick()
 click('[aria-label="前往"]');await tick()
 check(!actions.length && vm.notice,'credentials allowed')
 vm.draft='localhost:5173';await tick()
 click('[aria-label="前往"]');await tick()
 check(actions[0]?.url==='http://localhost:5173/','navigation')
 if(native){
  vm.pointer({normalizedX:0.5,normalizedY:1});await tick()
  check(actions[1]?.action==='click' && actions[1].x===Math.round(vm.frameWidth/2) && actions[1].y===vm.frameHeight-1,'image click')
  vm.keyboard='测试';await tick();click('.row button');await tick()
  check(actions[2]?.text==='测试' && !vm.keyboard,'text')
  vm.draft='localhost:5174';await tick()
  document.querySelector('.address input').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));await tick()
  check(actions[3]?.url==='http://localhost:5174/','address enter')
 }
 click('[data-mode]');await tick()
 const count=actions.length
 click('.choices button:last-child');await tick()
 check(actions.length===count && document.querySelector('.warning'),'unexpected control')
 click('.warning .primary');await tick();await tick()
 check(actions[count]?.mode==='control','confirmation')
 click('.revoke');await tick()
 check(actions[count+1]?.mode==='off','revoke')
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

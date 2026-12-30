package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
	"github.com/solosw/AplaResearch/sdk/rpc"
)

// The test binary doubles as an ACP peer. Only the first turn completes.
func TestReconnectPeer(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" || os.Args[len(os.Args)-1] != "reconnect-peer" {
		return
	}
	log, err := os.OpenFile("requests", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(1)
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     int
			Method string
			Params struct {
				SessionID string
				Prompt    []struct{ Text string }
			}
		}
		if json.Unmarshal(in.Bytes(), &m) != nil {
			os.Exit(2)
		}
		var reply any
		switch m.Method {
		case "initialize":
			reply = map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"name": fmt.Sprint(os.Getpid())}, "agentCapabilities": map[string]bool{"loadSession": true}}
		case "session/new":
			reply = map[string]string{"sessionId": fmt.Sprint(os.Getpid())}
		case "session/load":
			fmt.Fprintln(log, m.Params.SessionID, "load")
			reply = map[string]any{}
		case "session/prompt":
			fmt.Fprintln(log, m.Params.SessionID, m.Params.Prompt[0].Text)
			if m.Params.Prompt[0].Text != "first" {
				fmt.Printf(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"waiting"}}}}`+"\n", m.Params.SessionID)
				continue
			}
			reply = map[string]string{"stopReason": "end_turn"}
		default:
			os.Exit(3)
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": reply})
	}
	os.Exit(0)
}

func TestWorkerReconnectBrowser(t *testing.T) {
	browser, dir := os.Getenv("APLA_VUE_BROWSER"), os.Getenv("ACP_TEST_PACKAGE")
	if browser == "" || dir == "" {
		t.Skip("requires Chromium and the plugin executable")
	}
	if dir == "1" {
		dir = "."
	}
	bin, err := filepath.Abs(filepath.Join(dir, "bin", runtime.GOOS+"-"+runtime.GOARCH, "acp"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, workspace := t.TempDir(), t.TempDir()
	profiles, _ := json.Marshal([]profile{{Name: "Test", Command: exe, Args: []string{"-test.run=^TestReconnectPeer$", "--", "reconnect-peer"}}})
	if err := os.WriteFile(filepath.Join(data, configFile), profiles, 0600); err != nil {
		t.Fatal(err)
	}
	const owner = "test-owner"
	proc, err := rpc.Start(t.Context(), bin, data, filepath.Join(t.TempDir(), "log"), workspace, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if err := pluginworker.StopAll(ctx, data); err != nil {
			t.Error(err)
		}
	}()
	// A second document of the same panel must retain its own process.
	other := params{Window: "acp-workbench-chat-right", Instance: strings.Repeat("b", 32), Agent: profile{Name: "Test"}}
	if err := proc.Call(t.Context(), "chat.connect", other, nil, nil); err != nil {
		t.Fatal(err)
	}
	var otherPID string
	for otherPID == "" {
		var r struct {
			After      int
			Busy, Dead bool
			Events     []event
		}
		if err := proc.Call(t.Context(), "chat.poll", other, &r, nil); err != nil || r.Dead {
			t.Fatal(err, r)
		}
		other.After = r.After
		for _, e := range r.Events {
			if e.Kind == "ready" {
				otherPID = e.Text
			}
		}
		if !r.Busy && otherPID == "" {
			t.Fatal("other window did not connect")
		}
	}
	const exercise = `
let host
const mount=attachments.mounted
attachments.mounted=function(){host=this;mount.call(this)}
;(async()=>{
 const check=(ok,step)=>{if(!ok)throw Error(step+' '+JSON.stringify([host?.error,host?.dead,host?.busy,host?.pending,host?.after,host?.connected,host?.operation]))}
 const until=async(f,label)=>{for(let i=0;i<375;i++){if(f())return;await new Promise(r=>setTimeout(r,20))}check(false,label)}
 const ready=()=>host?.connected&&!host.dead&&!host.pending&&!host.busy
 await until(ready,'initial')
 const stop=async kind=>{const old=host.connected;await host.call('action',{action:kind,value:old});return old}
 clearTimeout(host.optionTimer)
 let old=await stop('worker')
 host.draft='keep';await host.send()
 await until(()=>ready()&&host.connected!==old,'worker stopped before first send')
 check(!host.thread&&host.draft==='keep','unexpected first send')
 host.draft='first';await host.send();await until(ready,'first')
 const thread=host.thread
 const reconnected=async(old,label)=>{
  await until(()=>ready()&&host.connected!==old,label)
  check(host.thread===thread && host.messages.filter(m=>m.kind==='user').length===host.revision,'history')
 }
 host.draft='draft'
 clearTimeout(host.optionTimer)
 old=await stop('worker')
 await reconnected(old,'idle worker')
 check(host.draft==='draft','draft')
 old=await stop('child')
 window.dispatchEvent(new Event('focus'))
 await reconnected(old,'idle child')
 for(const kind of ['worker','child']){
  host.draft=kind;await host.send();await until(()=>host.busy&&host.messages.at(-1)?.text==='waiting','running '+kind)
  host.draft='queued';if(!host.queue.length)await host.send();host.draft='unsent'
  old=await stop(kind)
  await reconnected(old,'active '+kind)
  check(host.draft==='unsent'&&host.queue.length===1&&!host.autoSend,'queued message replayed')
 }
 old=await stop('worker')
 await host.refreshOptions()
 await Vue.nextTick()
 document.querySelector('.connect').click()
 await reconnected(old,'manual retry')
 check(host.revision===3,'wrong revision')
 check(await host.call('action',{action:'verify-other'}),'another window was interrupted')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "340,550", source("acp-workbench-chat-right", "right")+exercise, func(ctx context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		if m == "chat.action" {
			var p params
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			// Check the other worker before shutting down Chrome. Closing the
			// browser can cancel an in-flight RPC and close its shared transport.
			if p.Action == "verify-other" {
				var alive json.RawMessage
				err := proc.Call(ctx, "chat.ping", other, &alive, nil)
				return alive, err
			}
			workers, err := pluginworker.List(data)
			if err != nil {
				return nil, err
			}
			for _, w := range workers {
				if !w.ExitedAt.IsZero() || w.State == "stopping" || w.Owner != owner || w.ChildPID <= 0 || w.ChildExit != "" || fmt.Sprint(w.ChildPID) != p.Value || p.Value == otherPID {
					continue
				}
				if p.Action == "worker" {
					return json.RawMessage("true"), pluginworker.StopOwned(ctx, data, w.ID, owner)
				}
				child, err := os.FindProcess(w.ChildPID)
				if err != nil {
					return nil, err
				}
				defer child.Release()
				return json.RawMessage("true"), child.Kill()
			}
			return nil, errors.New("test worker missing")
		}
		var result json.RawMessage
		err := proc.Call(ctx, m, raw, &result, func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		})
		return result, err
	})
	requests, err := os.ReadFile(filepath.Join(workspace, "requests"))
	if err != nil {
		t.Fatal(err)
	}
	sid, _, _ := strings.Cut(string(requests), " ")
	want := []string{"first", "load", "load", "worker", "load", "child", "load", "load"}
	if sid == "" || sid == otherPID || string(requests) != sid+" "+strings.Join(want, "\n"+sid+" ")+"\n" {
		t.Fatalf("wrong session or replayed prompt: %s", requests)
	}
}

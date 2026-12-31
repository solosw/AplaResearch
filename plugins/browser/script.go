package main

import (
	"encoding/json"
	"errors"
	"strings"
)

func (p *browserPage) script(op string, args fields) (result, error) {
	expression := argString(args, "expression")
	if op == "storage" {
		data, err := json.Marshal(args)
		if err != nil {
			return result{}, err
		}
		expression = "(" + storageJS + ")(" + string(data) + ")"
	}
	if strings.TrimSpace(expression) == "" {
		return result{}, errors.New("缺少 expression")
	}
	var out struct {
		Result struct {
			Value                                  json.RawMessage
			Description, Type, UnserializableValue string
		}
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	if err := p.call("Runtime.evaluate", fields{"expression": expression, "returnByValue": true, "awaitPromise": true, "timeout": 2000}, &out); err != nil {
		return result{}, err
	}
	if e := out.ExceptionDetails; e != nil {
		return result{}, errors.New(strings.TrimSpace(e.Text + " " + e.Exception.Description))
	}
	v := string(out.Result.Value)
	if v == "" {
		v = out.Result.UnserializableValue
	}
	if v == "" {
		v = out.Result.Type
	}
	if len(v) > 512<<10 {
		return result{}, errors.New("结果超过 512 KiB，请缩小查询范围")
	}
	return result{Text: v}, nil
}

// Use the current page's storage APIs. Cookie access follows document.cookie
// visibility. Never expose the browser profile or other origins via this tool.
const storageJS = `async ({kind,action='list',name,value,path='/'})=>{
 if(['set','get','delete'].includes(action)&&!name) throw Error('需要 name');
 if(action==='set' && typeof value!=='string') throw Error('需要字符串 value');
 if(kind==='localStorage'||kind==='sessionStorage'){
  const s=window[kind];
  switch(action){
   case 'list':return Object.keys(s);
   case 'get':return s.getItem(name);
   case 'set':s.setItem(name,value);return true;
   case 'delete':s.removeItem(name);return true;
   case 'clear':s.clear();return true;
  }
 }
 if(kind==='cookies'){
  const names=document.cookie?document.cookie.split(/; */).map(x=>x.split('=')[0]):[];
  if(action==='list')return names;
  if(action==='get')return document.cookie.split(/; */).find(x=>x.startsWith(name+'='))?.slice(name.length+1)??null;
  if(!path.startsWith('/')||/[;\r\n]/.test(path))throw Error('无效 cookie 路径');
  function update(k,v,remove){
   if(!k||/[=;\s]/.test(k)||/[;\r\n]/.test(v))throw Error('无效 Cookie');
   document.cookie=k+'='+v+'; Path='+path+(remove?'; Max-Age=0':'');
  }
  if(action==='set'){update(name,value,false);return document.cookie.split(/; */).includes(name+'='+value)}
  if(action==='delete'||action==='clear'){
   for(const k of action==='clear'?names:[name])update(k,'',true);
   return {remaining:document.cookie.split(/; */).filter(Boolean).map(x=>x.split('=')[0])};
  }
 }
 if(action==='list'){
  if(kind==='indexedDB')return indexedDB.databases();
  if(kind==='cache')return caches.keys();
  if(kind==='serviceWorkers')return (await navigator.serviceWorker.getRegistrations()).map(r=>r.scope);
 }
 throw Error('该存储类型不支持此操作');
}`

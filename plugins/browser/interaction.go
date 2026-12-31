package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

//go:embed interaction.js
var uiScript string

type uiMatch struct {
	X, Y, Last      int
	Direct, Missing bool
	Text, Error     string
	Info            fields
}

// A named world retains the node map until navigation without trusting page globals.
func (p *browserPage) uiWorld() (int, error) {
	var tree struct {
		FrameTree struct{ Frame struct{ ID string } }
	}
	if err := p.call("Page.getFrameTree", fields{}, &tree); err != nil {
		return 0, err
	}
	var world struct{ ExecutionContextID int }
	if err := p.call("Page.createIsolatedWorld", fields{"frameId": tree.FrameTree.Frame.ID, "worldName": "apla-browser-interaction"}, &world); err != nil {
		return 0, err
	}
	if world.ExecutionContextID <= 0 {
		return 0, errors.New("页面执行环境尚未就绪")
	}
	return world.ExecutionContextID, nil
}

func (p *browserPage) uiFind(op string, a fields, files []uiFile, until time.Time) (uiMatch, error) {
	var m uiMatch
	if _, x := a["x"]; x != (a["y"] != nil) {
		return m, errors.New("须同时提供 x 和 y")
	}
	if argInt(a, "nth") < 0 || a["nth"] != nil && argInt(a, "nth") == 0 {
		return m, errors.New("nth 从 1 开始")
	}
	id, err := p.uiWorld()
	if err != nil {
		return m, err
	}
	raw, err := json.Marshal([]any{op, a, p.refs, files})
	if err != nil {
		return m, err
	}
	expr := "(" + uiScript + ")(..." + string(raw) + ")"
	for {
		if time.Now().After(until) {
			return m, errors.New("等待目标超时")
		}
		var out struct {
			Result           struct{ Value uiMatch }
			ExceptionDetails json.RawMessage
		}
		if err := p.call("Runtime.evaluate", fields{"contextId": id, "expression": expr, "returnByValue": true, "timeout": min(2000, max(1, time.Until(until).Milliseconds()))}, &out); err != nil {
			return m, err
		}
		if out.ExceptionDetails != nil {
			return m, errors.New("网页操作未完成，请重新获取快照")
		}
		m = out.Result.Value
		p.refs = max(p.refs, m.Last)
		if m.Error != "" {
			return m, errors.New(m.Error)
		}
		if !m.Missing {
			if op == "inspect" {
				err = p.uiDetails(id, a, m.Info)
			}
			return m, err
		}
		if op == "upload" {
			return m, errors.New("找不到文件输入框")
		}
		if err := p.uiPause(75*time.Millisecond, until); err != nil {
			return m, err
		}
	}
}

func (p *browserPage) uiDetails(world int, a, info fields) error {
	parts, _ := a["parts"].([]any)
	wants := func(k string) bool {
		for _, part := range parts {
			if part == k {
				return true
			}
		}
		return len(parts) == 0
	}
	if !wants("listeners") && !wants("component") {
		return nil
	}
	var node struct{ Result struct{ ObjectID string } }
	group := "apla-inspect"
	defer func() {
		if p.conn != nil {
			_ = p.call("Runtime.releaseObjectGroup", fields{"objectGroup": group}, nil)
		}
	}()
	if err := p.call("Runtime.evaluate", fields{"contextId": world, "objectGroup": group, "expression": fmt.Sprintf("aplaInteraction.nodes.get(%d)?.deref()", argInt(info, "ref"))}, &node); err != nil {
		return err
	}
	if node.Result.ObjectID == "" {
		return errors.New("检查目标已失效")
	}
	// Listeners and framework metadata belong to the main world.
	var d struct{ Node struct{ BackendNodeID int } }
	if err := p.call("DOM.describeNode", fields{"objectId": node.Result.ObjectID}, &d); err != nil {
		return err
	}
	var resolved struct{ Object struct{ ObjectID string } }
	if err := p.call("DOM.resolveNode", fields{"backendNodeId": d.Node.BackendNodeID, "objectGroup": group}, &resolved); err != nil {
		return err
	}
	if wants("listeners") {
		var listeners struct {
			Listeners []struct {
				Type                      string
				UseCapture, Passive, Once bool
				ScriptID                  string
				LineNumber, ColumnNumber  int
			}
		}
		if err := p.call("DOMDebugger.getEventListeners", fields{"objectId": resolved.Object.ObjectID}, &listeners); err != nil {
			return err
		}
		info["listeners"] = listeners.Listeners[:min(100, len(listeners.Listeners))]
	}
	if wants("component") {
		var out struct{ Result struct{ Value any } }
		const fn = `function(){for(let n=this;n;n=n.parentElement){const vue=n.__vueParentComponent;if(vue)return {framework:'Vue',name:String(vue.type?.name||vue.type?.__name||'anonymous').slice(0,180)};let f=n[Object.keys(n).find(k=>k.startsWith('__reactFiber$'))];for(let i=0;f&&i<40;i++,f=f.return)if(typeof f.type==='function')return {framework:'React',name:String(f.type.displayName||f.type.name||'anonymous').slice(0,180)}}return null}`
		if err := p.call("Runtime.callFunctionOn", fields{"objectId": resolved.Object.ObjectID, "functionDeclaration": fn, "returnByValue": true}, &out); err != nil {
			return err
		}
		info["component"] = out.Result.Value
	}
	return nil
}

func (p *browserPage) uiPause(d time.Duration, until time.Time) error {
	if d < 0 || d > time.Until(until) {
		return errors.New("等待目标超时")
	}
	if p.ctx == nil {
		time.Sleep(d)
		return nil
	}
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-time.After(d):
		return nil
	}
}
func uiTarget(a fields) bool {
	return a["ref"] != nil || a["selector"] != nil || a["into"] != nil || a["role"] != nil || a["x"] != nil || a["y"] != nil
}

func (p *browserPage) interact(op string, args fields, workspace string) (result, error) {
	previous := p.until
	until := time.Now().Add(25 * time.Second)
	if !previous.IsZero() {
		until = uiMinTime(previous, until)
	}
	p.until = until
	defer func() { p.until = previous }()
	var r result
	var err error
	if op == "act" {
		steps, ok := args["steps"].([]any)
		if !ok || len(steps) == 0 || len(steps) > 100 {
			return r, errors.New("steps 须包含 1 到 100 个操作")
		}
		for i, raw := range steps {
			step, _ := raw.(map[string]any)
			name := argString(step, "action")
			switch name {
			case "navigate", "click", "type", "scroll", "press", "press_key", "hover", "drag", "upload", "wait":
				_, err = p.uiStep(name, step, workspace, until)
			default:
				err = errors.New("不支持的批量操作")
			}
			if err != nil {
				return r, fmt.Errorf("已完成 %d/%d 步，第 %d 步 %s 失败：%w", i, len(steps), i+1, name, err)
			}
			if name != "wait" && i+1 < len(steps) {
				if err = p.uiPause(60*time.Millisecond, until); err != nil {
					return r, fmt.Errorf("已完成 %d/%d 步：%w", i+1, len(steps), err)
				}
			}
		}
		r, err = textResult(fields{"completed": len(steps), "total": len(steps)})
	} else {
		r, err = p.uiStep(op, args, workspace, until)
	}
	if err == nil && argBool(args, "screenshot") {
		if err = p.uiPause(70*time.Millisecond, until); err != nil {
			return r, err
		}
		var shot result
		shot, err = p.do(action{Action: "screenshot"})
		r.Frame = shot.Frame
	}
	if err == nil && r.Text == "" {
		r.Text = "OK"
	}
	return r, err
}

func (p *browserPage) uiStep(op string, a fields, workspace string, until time.Time) (result, error) {
	var r result
	if time.Now().After(until) {
		return r, errors.New("操作超时")
	}
	switch op {
	case "navigate":
		act := action{Action: "navigate", URL: argString(a, "url")}
		for _, key := range []string{"back", "forward", "reload"} {
			if argBool(a, key) {
				act.Action = key
				break
			}
		}
		return p.do(act)
	case "wait":
		if a["ms"] != nil {
			ms := argInt(a, "ms")
			if ms < 0 || ms > 25000 {
				return r, errors.New("等待时间应在 0 到 25000 毫秒之间")
			}
			return r, p.uiPause(time.Duration(ms)*time.Millisecond, until)
		}
		if !uiTarget(a) && argString(a, "text") == "" {
			return r, errors.New("请指定 ms、文字或元素")
		}
	case "press", "press_key":
		return r, p.uiPress(argString(a, "key"))
	case "type":
		text, ok := a["text"].(string)
		if !ok || len(text) > 16384 {
			return r, errors.New("请输入 16 KiB 以内的文字")
		}
	case "snapshot":
		if s := argString(a, "scope"); s != "" && s != "page" && s != "screen" {
			return r, errors.New("scope 仅支持 screen 或 page")
		}
	case "click", "hover", "drag", "inspect", "upload", "scroll":
	default:
		return r, errors.New("不支持的浏览器交互")
	}
	var files []uiFile
	var err error
	if op == "upload" {
		files, err = uiUpload(workspace, a)
		if err != nil {
			return r, err
		}
	}
	var m uiMatch
	limit := argInt(a, "timeout")
	if limit == 0 && op != "wait" {
		limit = 2200
	}
	if limit < 0 {
		return r, errors.New("等待时间无效")
	}
	findUntil := until
	if limit > 0 && limit <= 25000 {
		findUntil = uiMinTime(until, time.Now().Add(time.Duration(limit)*time.Millisecond))
	}
	if a["ref"] != nil && (a["x"] != nil || a["y"] != nil) {
		return r, errors.New("请仅使用 ref 或坐标之一")
	}
	byPoint := a["x"] != nil && (op == "click" || op == "hover" || op == "drag" || op == "scroll")
	switch {
	case byPoint:
		m, err = uiCoordinates(a)
		if err != nil {
			return r, err
		}
	case op == "type" && !uiTarget(a) && a["clear"] == nil:
		// Legacy clients focus a field in a separate call and append text.
		m.Direct = argString(a, "text") == ""
	case op == "scroll" && !uiTarget(a) && a["text"] == nil:
		m = uiMatch{X: p.width / 2, Y: p.height / 2}
	default:
		m, err = p.uiFind(op, a, files, findUntil)
		if err != nil {
			return r, err
		}
	}
	switch op {
	case "inspect":
		return textResult(m.Info)
	case "wait", "snapshot", "upload":
		return result{Text: m.Text}, nil
	case "type":
		if !m.Direct {
			if argString(a, "text") == "" {
				err = p.uiPress("Backspace")
			} else {
				_, err = p.do(action{Action: "insert", Text: argString(a, "text")})
			}
		}
		if err == nil && argBool(a, "submit") {
			err = p.uiPress("Enter")
		}
		return r, err
	case "scroll":
		dx, dy := argInt(a, "deltaX"), argInt(a, "deltaY")
		if a["deltaY"] == nil {
			dy = argInt(a, "dy")
		}
		if dx == 0 && dy == 0 {
			return r, nil
		}
		return r, p.uiMouse("mouseWheel", m.X, m.Y, fields{"deltaX": dx, "deltaY": dy})
	default:
		return r, p.uiPointer(op, m, a, until)
	}
}
func uiMinTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func uiModifiers(s string) (int, error) {
	mask := 0
	if s == "" {
		return mask, nil
	}
	for _, key := range strings.Split(strings.ToLower(s), "+") {
		switch key {
		case "alt", "option":
			mask |= 1
		case "control", "ctrl":
			mask |= 2
		case "meta", "cmd", "command":
			mask |= 4
		case "shift":
			mask |= 8
		default:
			return 0, errors.New("不支持的修饰键")
		}
	}
	return mask, nil
}
func (p *browserPage) uiPress(key string) error {
	prefix, k := "", key
	if i := strings.LastIndexByte(key, '+'); i >= 0 {
		prefix, k = key[:i], key[i+1:]
	}
	mods, err := uiModifiers(prefix)
	if err != nil {
		return err
	}
	if _, ok := keys[k]; ok && mods == 0 {
		_, err = p.do(action{Action: "key", Key: k})
		return err
	}
	if k == "Space" {
		k = " "
	}
	code := k
	vk, known := keys[k]
	if !known {
		if len([]rune(k)) != 1 {
			return errors.New("不支持的按键")
		}
		if mods == 0 {
			_, err = p.do(action{Action: "insert", Text: k})
			return err
		}
		vk = int([]rune(strings.ToUpper(k))[0])
		if k == " " {
			code = "Space"
		} else if vk >= 'A' && vk <= 'Z' {
			code = "Key" + strings.ToUpper(k)
		} else if vk >= '0' && vk <= '9' {
			code = "Digit" + k
		}
	}
	for _, phase := range []string{"rawKeyDown", "keyUp"} {
		if err := p.call("Input.dispatchKeyEvent", fields{"type": phase, "key": k, "code": code, "modifiers": mods, "windowsVirtualKeyCode": vk}, nil); err != nil {
			return err
		}
	}
	return nil
}

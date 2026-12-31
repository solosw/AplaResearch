package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type devBreakpoint struct {
	ID     string `json:"id"`
	Spec   fields `json:"spec"`
	method string
	remove fields
}

func (p *browserPage) devBreakpoints(act string, a fields) (result, error) {
	d := &p.dev
	switch act {
	case "list":
		return textResult(fields{"breakpoints": d.breaks})
	case "remove", "clear":
		found := false
		for _, b := range slices.Clone(d.breaks) {
			if act == "remove" && b.ID != argString(a, "id") {
				continue
			}
			if err := p.call(b.method, b.remove, nil); err != nil {
				return result{}, err
			}
			d.breaks = slices.DeleteFunc(d.breaks, func(x devBreakpoint) bool { return x.ID == b.ID })
			found = true
		}
		if !found && act == "remove" {
			return result{}, errors.New("未知断点 ID")
		}
		return textResult(fields{"breakpoints": d.breaks})
	case "add", "":
	default:
		return result{}, errors.New("未知断点操作")
	}
	if len(d.breaks) >= 100 {
		return result{}, errors.New("请先清理已有断点")
	}
	b := devBreakpoint{Spec: a}
	var method string
	var params fields
	switch {
	case argString(a, "exceptions") != "":
		state := argString(a, "exceptions")
		if state != "all" && state != "uncaught" && state != "none" {
			return result{}, errors.New("exceptions 仅支持 all、uncaught、none")
		}
		method = "Debugger.setPauseOnExceptions"
		params = fields{"state": state}
		b.method = method
		b.remove = fields{"state": "none"}
	case a["xhr"] != nil:
		method = "DOMDebugger.setXHRBreakpoint"
		params = fields{"url": argString(a, "xhr")}
	case argString(a, "event") != "":
		method = "DOMDebugger.setEventListenerBreakpoint"
		params = fields{"eventName": argString(a, "event")}
	case argString(a, "dom") != "":
		selector := argString(a, "selector")
		kind := argString(a, "dom")
		if selector == "" || (kind != "subtree-modified" && kind != "attribute-modified" && kind != "node-removed") {
			return result{}, errors.New("请提供 selector 和有效的 dom 类型")
		}
		if err := p.call("DOM.enable", fields{}, nil); err != nil {
			return result{}, err
		}
		var doc struct{ Root struct{ NodeID int } }
		if err := p.call("DOM.getDocument", fields{"depth": 0}, &doc); err != nil {
			return result{}, err
		}
		var node struct{ NodeID int }
		if err := p.call("DOM.querySelector", fields{"nodeId": doc.Root.NodeID, "selector": selector}, &node); err != nil {
			return result{}, err
		}
		if node.NodeID == 0 {
			return result{}, errors.New("未找到断点元素")
		}
		method = "DOMDebugger.setDOMBreakpoint"
		params = fields{"nodeId": node.NodeID, "type": kind}
	default:
		url := argString(a, "url")
		line := argInt(a, "line")
		col := argInt(a, "column")
		if url == "" || line < 1 || col < 0 {
			return result{}, errors.New("请指定 URL 和从 1 开始的行号")
		}
		if !validURL(url) {
			matches := map[string]bool{}
			for _, s := range d.scripts {
				if s.ID == url || strings.Contains(s.URL, url) {
					matches[s.URL] = true
				}
			}
			if len(matches) != 1 {
				return result{}, errors.New("请提供完整脚本 URL 或已加载脚本的唯一匹配项")
			}
			for name := range matches {
				url = name
			}
		}
		method = "Debugger.setBreakpointByUrl"
		params = fields{"url": url, "lineNumber": line - 1, "columnNumber": max(0, col-1)}
		cond := argString(a, "condition")
		if log := argString(a, "log"); log != "" {
			if cond != "" {
				return result{}, errors.New("log 和 condition 只能指定一个")
			}
			cond = "(console.log(" + log + "\n), false)"
		}
		if cond != "" {
			params["condition"] = cond
		}
	}
	var reply struct{ BreakpointID string }
	if err := p.call(method, params, &reply); err != nil {
		return result{}, err
	}
	switch method {
	case "Debugger.setPauseOnExceptions":
		d.breaks = slices.DeleteFunc(d.breaks, func(x devBreakpoint) bool { return x.method == method })
		if params["state"] == "none" {
			return textResult(fields{"breakpoints": d.breaks})
		}
	case "Debugger.setBreakpointByUrl":
		b.method = "Debugger.removeBreakpoint"
		b.remove = fields{"breakpointId": reply.BreakpointID}
	default:
		b.method = strings.Replace(method, ".set", ".remove", 1)
		b.remove = params
	}
	d.nextID++
	b.ID = fmt.Sprintf("b%d", d.nextID)
	d.breaks = append(d.breaks, b)
	return textResult(b)
}

func (p *browserPage) devDebugger(act string, a fields) (result, error) {
	if err := p.call("Target.getTargetInfo", fields{}, nil); err != nil {
		return result{}, err
	}
	switch act {
	case "pause":
		if p.dev.paused == nil {
			if err := p.call("Debugger.pause", fields{}, nil); err != nil {
				return result{}, err
			}
			// Pausing an idle event loop takes effect at the next statement. Its
			// response cannot complete until resume, so send without waiting for it.
			if p.dev.paused == nil {
				if err := p.send("Runtime.evaluate", fields{"expression": "void 0"}, time.Now().Add(time.Second)); err != nil {
					return result{}, err
				}
			}
		}
	case "wait", "state", "":
	case "stepOver", "stepInto", "stepOut", "resume":
		if p.dev.paused == nil {
			return result{}, errors.New("当前未暂停")
		}
		old := p.dev.paused
		if err := p.call("Debugger."+act, fields{}, nil); err != nil {
			return result{}, err
		}
		if p.dev.paused == old {
			p.dev.paused = nil
		}
	case "eval":
		frame, err := p.devFrameID(argInt(a, "frame"))
		if err != nil {
			return result{}, err
		}
		expr := argString(a, "expression")
		if expr == "" {
			return result{}, errors.New("请提供 expression")
		}
		var out fields
		err = p.call("Debugger.evaluateOnCallFrame", fields{"callFrameId": frame, "expression": expr, "returnByValue": true, "silent": true, "timeout": 1000}, &out)
		if err != nil {
			return result{}, err
		}
		return textResult(out)
	default:
		return result{}, errors.New("未知调试操作")
	}
	seconds := 0
	switch act {
	case "pause", "stepOver", "stepInto", "stepOut":
		seconds = 1
	case "wait":
		seconds = argInt(a, "timeout")
		if seconds <= 0 {
			seconds = 8
		}
	}
	if p.dev.paused == nil {
		if err := p.devWait(seconds, func() bool { return p.dev.paused != nil }); err != nil {
			return result{}, err
		}
	}
	event := p.dev.paused
	if event == nil {
		return textResult(fields{"paused": false, "timedOut": act == "wait"})
	}
	index := argInt(a, "frame")
	if _, err := p.devFrameID(index); err != nil {
		return result{}, err
	}
	hits := []string{}
	for _, b := range p.dev.breaks {
		if slices.Contains(event.HitBreakpoints, argString(b.remove, "breakpointId")) {
			hits = append(hits, b.ID)
		}
	}
	stack := []fields{}
	for i, f := range event.CallFrames[:min(40, len(event.CallFrames))] {
		loc := f.Location
		url := f.URL
		if url == "" {
			for _, s := range p.dev.scripts {
				if s.ID == loc.ScriptID {
					url = s.URL
					break
				}
			}
		}
		stack = append(stack, fields{"frame": i, "function": f.FunctionName, "url": url, "scriptId": loc.ScriptID, "line": loc.LineNumber + 1, "column": loc.ColumnNumber + 1})
	}
	scopes := []fields{}
	for _, s := range event.CallFrames[index].ScopeChain {
		if s.Type != "local" && s.Type != "block" && s.Type != "catch" && s.Type != "closure" {
			continue
		}
		if s.Object.ObjectID == "" {
			continue
		}
		var props struct {
			Result []struct {
				Name  string
				Value struct {
					Type, Description string
					Value             any
				}
			}
		}
		if err := p.call("Runtime.getProperties", fields{"objectId": s.Object.ObjectID, "ownProperties": true}, &props); err != nil {
			return result{}, err
		}
		vars := fields{}
		for _, v := range props.Result[:min(40, len(props.Result))] {
			value := v.Value.Value
			if value == nil {
				value = v.Value.Description
			}
			if str, ok := value.(string); ok && len(str) > 300 {
				value = str[:300] + "…"
			}
			vars[v.Name] = value
		}
		scopes = append(scopes, fields{"type": s.Type, "variables": vars})
		if len(scopes) >= 4 {
			break
		}
	}
	out := fields{"paused": true, "reason": event.Reason, "hit": hits, "stack": stack, "frame": index, "scopes": scopes}
	loc := event.CallFrames[index].Location
	for _, s := range p.dev.scripts {
		if s.ID != loc.ScriptID || s.Length > 128<<10 {
			continue
		}
		var src struct{ ScriptSource string }
		if err := p.call("Debugger.getScriptSource", fields{"scriptId": s.ID}, &src); err != nil {
			if p.conn == nil {
				return result{}, err
			}
			break
		}
		line := loc.LineNumber - s.StartLine
		lines := strings.Split(src.ScriptSource, "\n")
		if line >= 0 && line < len(lines) {
			column := loc.ColumnNumber
			if line == 0 {
				column -= s.StartColumn
			}
			row := []rune(lines[line])
			start := min(len(row), max(0, column-100))
			out["sourceLine"] = string(row[start:min(len(row), start+400)])
		}
		break
	}
	return textResult(out)
}

func (p *browserPage) devFrameID(index int) (string, error) {
	event := p.dev.paused
	if event == nil || index < 0 || index >= len(event.CallFrames) {
		return "", errors.New("无可用的暂停帧，frame 从 0 开始")
	}
	return event.CallFrames[index].CallFrameID, nil
}

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Owned by the target CDP session under tab.mu. Never send a command from
// devEvent: the outer call is still waiting for its own response.
type devState struct {
	debugging, coverage, profiling, loaded, viewport bool
	scripts                                          []devScript
	paused                                           *devPause
	breaks                                           []devBreakpoint
	nextID                                           int
	sheets                                           map[string]devSheet
	memory                                           map[string]float64
	media, scheme, motion                            string
}

type devScript struct {
	ID          string `json:"scriptId"`
	URL         string `json:"url"`
	Length      int    `json:"length"`
	StartLine   int    `json:"startLine"`
	StartColumn int    `json:"startColumn"`
}

type devPause struct {
	Reason         string
	HitBreakpoints []string
	CallFrames     []struct {
		CallFrameID, FunctionName, URL string
		Location                       struct {
			ScriptID                 string
			LineNumber, ColumnNumber int
		}
		ScopeChain []struct {
			Type   string
			Object struct{ ObjectID string }
		}
	}
}

func (p *browserPage) devEvent(method string, params json.RawMessage) {
	d := &p.dev
	switch method {
	case "Debugger.scriptParsed":
		var s devScript
		if d.debugging && json.Unmarshal(params, &s) == nil && s.ID != "" && s.URL != "" && len(s.URL) <= 4096 {
			if len(d.scripts) == 512 {
				d.scripts = d.scripts[1:]
			}
			d.scripts = append(d.scripts, s)
		}
	case "Debugger.paused":
		var event devPause
		if json.Unmarshal(params, &event) == nil {
			d.paused = &event
		}
	case "Debugger.resumed":
		d.paused = nil
	case "Runtime.executionContextsCleared", "Debugger.globalObjectCleared":
		d.scripts = nil
		d.paused = nil
	case "DOM.documentUpdated":
		d.breaks = slices.DeleteFunc(d.breaks, func(b devBreakpoint) bool { return b.method == "DOMDebugger.removeDOMBreakpoint" })
	case "Page.loadEventFired":
		d.loaded = true
	case "CSS.styleSheetAdded":
		var e struct{ Header devSheet }
		if d.sheets != nil && len(d.sheets) < 1024 && json.Unmarshal(params, &e) == nil && len(e.Header.SourceURL) <= 4096 {
			d.sheets[e.Header.StyleSheetID] = e.Header
		}
	case "CSS.styleSheetRemoved":
		var e struct{ StyleSheetID string }
		if json.Unmarshal(params, &e) == nil {
			delete(d.sheets, e.StyleSheetID)
		}
	}
}

func (p *browserPage) devTool(op string, args fields) (result, error) {
	act := argString(args, "action")
	switch op {
	case "sources", "breakpoints", "debugger":
		if !p.dev.debugging {
			// Chrome sends scriptParsed before acknowledging Debugger.enable.
			p.dev.debugging = true
			if err := p.call("Debugger.enable", fields{}, nil); err != nil {
				p.dev.debugging = false
				return result{}, err
			}
			// Inspecting source alone must not leave the page susceptible to
			// future debugger statements. Keep explicit debug sessions intact.
			if op == "sources" {
				defer func() {
					if p.conn != nil && p.dev.paused == nil && p.call("Debugger.disable", fields{}, nil) == nil {
						p.dev.debugging = false
						p.dev.scripts = nil
					}
				}()
			}
		}
		switch op {
		case "sources":
			return p.devSources(act, args)
		case "breakpoints":
			return p.devBreakpoints(act, args)
		default:
			return p.devDebugger(act, args)
		}
	case "coverage", "performance":
		return p.devRecord(op, act)
	case "memory":
		return p.devMemory(act, args)
	case "emulate":
		return p.devEmulate(args)
	}
	return result{}, errors.New("不支持的调试工具")
}

// Target queries drain pending CDP events without running JavaScript on the
// inspected page. Keep waits shorter than the plugin RPC deadline.
func (p *browserPage) devWait(seconds int, ready func() bool) error {
	deadline := time.Now().Add(time.Duration(min(max(seconds, 0), 8)) * time.Second)
	for {
		if err := p.call("Target.getTargetInfo", fields{}, nil); err != nil {
			return err
		}
		if ready() || time.Now().After(deadline) {
			return nil
		}
		select {
		case <-p.ctx.Done():
			return p.ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (p *browserPage) devSources(act string, a fields) (result, error) {
	if act == "" {
		act = "list"
	}
	if act != "list" && act != "read" && act != "search" {
		return result{}, errors.New("sources 仅支持 list、read、search")
	}
	filter := argString(a, "filter")
	if act == "read" {
		filter = argString(a, "url")
		if filter == "" {
			return result{}, errors.New("请指定脚本 URL 或 scriptId")
		}
	}
	var pattern *regexp.Regexp
	if act == "search" {
		q := argString(a, "query")
		if q == "" || len(q) > 1024 {
			return result{}, errors.New("请输入 1 至 1024 字节的查询")
		}
		if !argBool(a, "regex") {
			q = regexp.QuoteMeta(q)
		}
		if !argBool(a, "caseSensitive") {
			q = "(?i)" + q
		}
		var err error
		pattern, err = regexp.Compile(q)
		if err != nil {
			return result{}, err
		}
	}
	if err := p.call("Target.getTargetInfo", fields{}, nil); err != nil {
		return result{}, err
	}
	scripts := []devScript{}
	for _, s := range slices.Backward(p.dev.scripts) {
		if act == "read" && (s.ID == filter || s.URL == filter) {
			scripts = []devScript{s}
			break
		}
		if strings.Contains(s.URL, filter) {
			scripts = append(scripts, s)
		}
	}
	if act == "list" {
		return textResult(fields{"scripts": scripts[:min(len(scripts), 100)], "total": len(scripts)})
	}
	if act == "read" && len(scripts) != 1 {
		return result{}, fmt.Errorf("匹配 %d 个脚本，请从 list 选择唯一的 scriptId", len(scripts))
	}
	matches := []fields{}
	skipped := 0
	until := time.Now().Add(4 * time.Second)
	for i, s := range scripts {
		if len(matches) >= 80 || i >= 80 || time.Now().After(until) {
			skipped += len(scripts) - i
			break
		}
		if s.Length > 1<<20 {
			if act == "read" {
				return result{}, errors.New("脚本超过 1 Mi 字符读取上限")
			}
			skipped++
			continue
		}
		var source struct{ ScriptSource string }
		if err := p.call("Debugger.getScriptSource", fields{"scriptId": s.ID}, &source); err != nil {
			if p.conn == nil || act == "read" {
				return result{}, err
			}
			skipped++
			continue
		}
		if act == "read" {
			line := max(argInt(a, "line"), 1)
			count := argInt(a, "lines")
			if count <= 0 {
				count = 150
			}
			start := max(0, argInt(a, "column")-1-100)
			rows := []string{}
			n := 0
			for row := range strings.SplitSeq(source.ScriptSource, "\n") {
				n++
				if n < line {
					continue
				}
				if len(rows) >= min(200, count) {
					break
				}
				chars := []rune(row)
				offset := min(start, len(chars))
				rows = append(rows, string(chars[offset:offset+min(len(chars)-offset, 500)]))
				start = 0
			}
			return textResult(fields{"script": s, "line": line, "lines": rows})
		}
		n := 0
		for row := range strings.SplitSeq(source.ScriptSource, "\n") {
			n++
			pos := pattern.FindStringIndex(row)
			if pos == nil {
				continue
			}
			matches = append(matches, fields{"url": s.URL, "scriptId": s.ID, "line": n, "column": len([]rune(row[:pos[0]])) + 1, "snippet": row[max(0, pos[0]-90):min(len(row), pos[0]+230)]})
			if len(matches) >= 80 {
				break
			}
		}
	}
	return textResult(fields{"matches": matches, "skippedScripts": skipped, "limitReached": len(matches) >= 80})
}

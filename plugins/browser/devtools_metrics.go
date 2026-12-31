package main

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
)

type devSheet struct {
	StyleSheetID, SourceURL string
	Length                  int
}

type devRule struct {
	StyleSheetID           string
	StartOffset, EndOffset int
	Used                   bool
}

// Record ranges in the same UTF-16 units as Chrome. Merge nested and
// overlapping rules before computing the amount of CSS used.
func devUsage(sheet devSheet, rules []devRule) fields {
	slices.SortFunc(rules, func(a, b devRule) int { return cmp.Compare(a.StartOffset, b.StartOffset) })
	end := 0
	unused := [][2]int{}
	for _, r := range rules {
		if !r.Used {
			continue
		}
		start := min(max(0, r.StartOffset), sheet.Length)
		if start > end {
			unused = append(unused, [2]int{end, start})
		}
		end = max(end, min(sheet.Length, r.EndOffset))
	}
	if end < sheet.Length {
		unused = append(unused, [2]int{end, sheet.Length})
	}
	count := 0
	for _, r := range unused {
		count += r[1] - r[0]
	}
	return fields{"id": sheet.StyleSheetID, "url": sheet.SourceURL, "length": sheet.Length, "unused": count, "unusedRanges": unused[:min(len(unused), 30)], "rangeCount": len(unused)}
}

func (p *browserPage) devRecord(op, act string) (result, error) {
	if act == "" {
		act = "reload"
	}
	d := &p.dev
	css := op == "coverage"
	active := &d.profiling
	if css {
		active = &d.coverage
	}
	if act == "stop" {
		if !*active {
			return result{}, errors.New("未开始记录")
		}
	} else {
		if act != "start" && act != "reload" {
			return result{}, errors.New("仅支持 start、stop 或 reload")
		}
		if *active {
			return result{}, errors.New("正在记录，请先 stop")
		}
		if act == "reload" {
			if d.paused != nil {
				return result{}, errors.New("请先恢复调试")
			}
			if err := p.call("Page.enable", fields{}, nil); err != nil {
				return result{}, err
			}
		}
		if css {
			if err := p.call("DOM.enable", fields{}, nil); err != nil {
				return result{}, err
			}
			d.sheets = make(map[string]devSheet)
			if err := p.call("CSS.enable", fields{}, nil); err != nil {
				d.sheets = nil
				return result{}, err
			}
			if err := p.call("CSS.startRuleUsageTracking", fields{}, nil); err != nil {
				if p.conn != nil {
					_ = p.call("CSS.disable", fields{}, nil)
				}
				d.sheets = nil
				return result{}, err
			}
		} else {
			if err := p.call("Profiler.enable", fields{}, nil); err != nil {
				return result{}, err
			}
			if err := p.call("Profiler.start", fields{}, nil); err != nil {
				return result{}, err
			}
		}
		*active = true
		if act == "start" {
			return textResult(fields{"recording": op})
		}
		d.loaded = false
		err := p.call("Page.reload", fields{}, nil)
		if err == nil {
			err = p.devWait(5, func() bool { return d.loaded || d.paused != nil })
		}
		if err != nil {
			if p.conn != nil && *active {
				_, _ = p.devRecord(op, "stop")
			}
			return result{}, err
		}
	}
	out := fields{"paused": d.paused != nil}
	if act == "reload" {
		out["loadEventFired"] = d.loaded
	}
	if css {
		var data struct{ RuleUsage []devRule }
		if err := p.call("CSS.stopRuleUsageTracking", fields{}, &data); err != nil {
			return result{}, err
		}
		*active = false
		sheets := d.sheets
		d.sheets = nil
		if err := p.call("CSS.disable", fields{}, nil); err != nil {
			return result{}, err
		}
		groups := make(map[string][]devRule)
		for _, r := range data.RuleUsage {
			groups[r.StyleSheetID] = append(groups[r.StyleSheetID], r)
		}
		rows := []fields{}
		for id, s := range sheets {
			rows = append(rows, devUsage(s, groups[id]))
		}
		slices.SortFunc(rows, func(a, b fields) int { return cmp.Compare(b["unused"].(int), a["unused"].(int)) })
		out["stylesheets"] = rows[:min(len(rows), 100)]
		out["total"] = len(rows)
		out["unit"] = "UTF-16"
	} else {
		type devSample struct {
			HitCount  int
			CallFrame struct {
				URL, FunctionName string
				LineNumber        int
			}
		}
		var data struct {
			Profile struct {
				StartTime, EndTime float64
				Nodes              []devSample
			}
		}
		if err := p.call("Profiler.stop", fields{}, &data); err != nil {
			return result{}, err
		}
		*active = false
		if err := p.call("Profiler.disable", fields{}, nil); err != nil {
			return result{}, err
		}
		nodes := data.Profile.Nodes
		slices.SortFunc(nodes, func(i, j devSample) int { return cmp.Compare(j.HitCount, i.HitCount) })
		rows := []fields{}
		for _, n := range nodes[:min(20, len(nodes))] {
			if n.HitCount <= 0 {
				break
			}
			f := n.CallFrame
			rows = append(rows, fields{"function": f.FunctionName, "url": f.URL, "line": f.LineNumber + 1, "samples": n.HitCount})
		}
		out["cpuSamples"] = rows
		out["durationMs"] = (data.Profile.EndTime - data.Profile.StartTime) / 1000
		if d.paused == nil {
			var timing struct{ Result struct{ Value any } }
			if err := p.call("Runtime.evaluate", fields{"expression": devTimings, "returnByValue": true, "timeout": 800}, &timing); err != nil {
				return result{}, err
			}
			out["page"] = timing.Result.Value
		}
	}
	return textResult(out)
}

const devTimings = `(()=>{
 const n=performance.getEntriesByType('navigation')[0];
 return {ttfbMs:n&&n.responseStart-n.requestStart,domContentLoadedMs:n&&n.domContentLoadedEventEnd,loadMs:n&&n.loadEventEnd,
 paint:performance.getEntriesByType('paint').map(e=>[e.name,e.startTime]),
 slowest:performance.getEntriesByType('resource').sort((a,b)=>b.duration-a.duration).slice(0,10).map(e=>({url:e.name.split(/[?#]/)[0].slice(0,512),durationMs:e.duration,bytes:e.transferSize}))}
})()`

var devConstructor = regexp.MustCompile(`^[a-zA-Z_$][a-zA-Z0-9_$]*([.][a-zA-Z_$][a-zA-Z0-9_$]*)*$`)

func (p *browserPage) devMemory(act string, a fields) (result, error) {
	switch act {
	case "usage", "":
	case "gc", "snapshot":
		if err := p.call("HeapProfiler.collectGarbage", fields{}, nil); err != nil {
			return result{}, err
		}
	case "count":
		name := argString(a, "of")
		if len(name) > 256 || !devConstructor.MatchString(name) {
			return result{}, errors.New("请在 of 指定构造器名称，例如 HTMLDivElement")
		}
		// Release both the prototype and the returned array. Holding the array
		// through another collection would keep every counted object alive.
		defer func() {
			if p.conn != nil {
				_ = p.call("Runtime.releaseObjectGroup", fields{"objectGroup": "dev-count"}, nil)
			}
		}()
		var proto struct {
			Result           struct{ ObjectID string }
			ExceptionDetails any
		}
		if err := p.call("Runtime.evaluate", fields{"expression": name + ".prototype", "objectGroup": "dev-count", "timeout": 500, "throwOnSideEffect": true}, &proto); err != nil {
			return result{}, err
		}
		if proto.Result.ObjectID == "" || proto.ExceptionDetails != nil {
			return result{}, errors.New("找不到该构造器的原型")
		}
		var objects struct{ Objects struct{ ObjectID string } }
		if err := p.call("Runtime.queryObjects", fields{"prototypeObjectId": proto.Result.ObjectID, "objectGroup": "dev-count"}, &objects); err != nil {
			return result{}, err
		}
		var count struct{ Result struct{ Value int } }
		if err := p.call("Runtime.callFunctionOn", fields{"objectId": objects.Objects.ObjectID, "functionDeclaration": "function(){return this.length}", "returnByValue": true}, &count); err != nil {
			return result{}, err
		}
		return textResult(fields{"of": name, "count": count.Result.Value})
	default:
		return result{}, errors.New("memory 仅支持 usage、snapshot、gc、count")
	}
	counters := map[string]float64{}
	for _, name := range []string{"Runtime.getHeapUsage", "Memory.getDOMCounters"} {
		if err := p.call(name, fields{}, &counters); err != nil {
			return result{}, err
		}
	}
	out := fields{"usage": counters}
	if act == "snapshot" {
		if p.dev.memory != nil {
			diff := map[string]float64{}
			for k, v := range counters {
				diff[k] = v - p.dev.memory[k]
			}
			out["changeSinceSnapshot"] = diff
		}
		p.dev.memory = counters
	}
	return textResult(out)
}

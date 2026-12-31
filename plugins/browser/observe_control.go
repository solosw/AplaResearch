package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type obsDialog struct {
	accept, always bool
	text           string
}

func (p *browserPage) obsSend(method string, args fields) {
	if p.conn != nil {
		_ = p.send(method, args, time.Now().Add(time.Second))
	}
}

type obsRule struct {
	ID           string `json:"id"`
	Action       string `json:"action"`
	URL          string `json:"url"`
	Method       string `json:"method,omitempty"`
	ResourceType string `json:"resourceType,omitempty"`
	Times        int    `json:"times,omitempty"`
	Status       int    `json:"status,omitempty"`
	match        *regexp.Regexp
	headers      []fields
	body         string
}

func (p *browserPage) obsSetRules(rules []obsRule) error {
	if len(rules) == 0 {
		return p.call("Fetch.disable", fields{}, nil)
	}
	patterns := []fields{}
	for _, r := range rules {
		patterns = append(patterns, fields{"urlPattern": strings.ReplaceAll(r.URL, "?", "\\?"), "requestStage": "Request"})
	}
	return p.call("Fetch.enable", fields{"patterns": patterns}, nil)
}

func (p *browserPage) obsIntercept(a fields) (result, error) {
	o := &p.obs
	action := argString(a, "action")
	rules := append([]obsRule{}, o.rules...)
	switch action {
	case "list":
		return textResult(rules)
	case "clear":
		rules = []obsRule{}
	case "remove":
		for i, r := range rules {
			if r.ID == argString(a, "id") {
				rules = append(rules[:i], rules[i+1:]...)
				break
			}
		}
		if len(rules) == len(o.rules) {
			return result{}, errors.New("未找到请求规则")
		}
	case "block", "mock":
		if len(rules) >= 16 {
			return result{}, errors.New("每个页面最多支持 16 条规则")
		}
		pattern := argString(a, "url")
		if len(pattern) == 0 || len(pattern) > 512 || strings.ContainsAny(pattern, "\\\r\n@#") || obsSensitive.MatchString(pattern) {
			return result{}, errors.New("请提供不含凭据或片段的网址，支持 * 通配符")
		}
		r := obsRule{Action: action, URL: pattern, Method: strings.ToUpper(argString(a, "method")), ResourceType: argString(a, "resourceType"), Times: argInt(a, "times")}
		if len(r.Method) > 16 || len(r.ResourceType) > 32 || r.Times < 0 {
			return result{}, errors.New("无效的方法、资源类型或次数")
		}
		r.match = regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), "\\*", ".*") + "$")
		if action == "mock" {
			r.Status = argInt(a, "status")
			if r.Status == 0 {
				r.Status = 200
			}
			body := argString(a, "body")
			if r.Status < 200 || r.Status > 599 || len(body) > 64<<10 {
				return result{}, errors.New("模拟状态需为 200 到 599，正文最多 64 KiB")
			}
			r.body = base64.StdEncoding.EncodeToString([]byte(body))
			headers, _ := a["headers"].(map[string]any)
			if len(headers) > 16 {
				return result{}, errors.New("模拟响应头过多")
			}
			for key, value := range headers {
				name := http.CanonicalHeaderKey(key)
				switch name {
				case "Content-Type", "Cache-Control", "Access-Control-Allow-Origin", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers":
				default:
					return result{}, errors.New("仅允许模拟 Content-Type、Cache-Control 和 CORS 来源、方法及请求头")
				}
				s, ok := value.(string)
				if !ok || len(s) > 512 || strings.ContainsAny(s, "\x00\r\n") {
					return result{}, errors.New("无效的响应头")
				}
				r.headers = append(r.headers, fields{"name": name, "value": s})
			}
		}
		o.serial++
		r.ID = fmt.Sprintf("i%d", o.serial)
		rules = append(rules, r)
	default:
		return result{}, errors.New("未知请求规则操作")
	}
	// A matching pause may precede the CDP acknowledgement.
	previous := o.rules
	o.rules = rules
	if err := p.obsSetRules(rules); err != nil {
		if p.conn != nil {
			o.rules = previous
		}
		return result{}, err
	}
	return textResult(o.rules)
}

// Always unblock the request, including unmatched methods and stale pauses
// delivered while rules are changing. Avoid a nested CDP read in this callback.
func (p *browserPage) obsPaused(id, url, method, resourceType string) {
	o := &p.obs
	for i := range o.rules {
		r := &o.rules[i]
		if r.Method != "" && r.Method != method || r.ResourceType != "" && !strings.EqualFold(r.ResourceType, resourceType) || !r.match.MatchString(url) {
			continue
		}
		if r.Action == "block" {
			p.obsSend("Fetch.failRequest", fields{"requestId": id, "errorReason": "BlockedByClient"})
		} else {
			args := fields{"requestId": id, "responseCode": r.Status, "body": r.body}
			if len(r.headers) > 0 {
				args["responseHeaders"] = r.headers
			}
			p.obsSend("Fetch.fulfillRequest", args)
		}
		if p.conn == nil {
			return
		} // A failed send clears all state.
		if r.Times > 0 {
			r.Times--
			if r.Times == 0 {
				o.rules = append(o.rules[:i], o.rules[i+1:]...)
				if len(o.rules) == 0 {
					p.obsSend("Fetch.disable", fields{})
				}
			}
		}
		return
	}
	p.obsSend("Fetch.continueRequest", fields{"requestId": id})
}

const obsBinding = "aplaWatchEvent"
const obsWorld = "apla-watch"

// An isolated main-frame world reports only coordinates and a small set of
// control keys. Never copy input values, keystroke text, target labels or DOM.
const obsScript = `(()=>{
 if(window!==top || globalThis.aplaWatchInstalled)return;
 globalThis.aplaWatchInstalled=true;
 const record=(e,step)=>{
   if(e.isTrusted && typeof globalThis.aplaWatchEvent==='function')globalThis.aplaWatchEvent(JSON.stringify(step));
 };
 addEventListener('click',e=>record(e,{action:'click',x:e.clientX,y:e.clientY}),true);
 addEventListener('wheel',e=>record(e,{action:'scroll',x:e.clientX,y:e.clientY,deltaY:Math.round(e.deltaY)}),{capture:true,passive:true});
 addEventListener('keydown',e=>{
   if(['Tab','Enter','Escape','PageUp','PageDown','Home','End','ArrowLeft','ArrowRight','ArrowUp','ArrowDown'].includes(e.key))record(e,{action:'press',key:e.key});
 },true);
})();`

func (o *observation) obsStep(s string) {
	if len(s) > 256 {
		return
	}
	var step struct {
		Action, Key  string
		X, Y, DeltaY int
	}
	if json.Unmarshal([]byte(s), &step) != nil {
		return
	}
	out := fields{"action": step.Action}
	switch step.Action {
	case "click", "scroll":
		out["x"] = step.X
		out["y"] = step.Y
		if step.Action == "scroll" {
			out["deltaY"] = step.DeltaY
		}
	case "press":
		if keys[step.Key] == 0 {
			return
		}
		out["key"] = step.Key
	default:
		return
	}
	o.obsAdd(obsEvent{Kind: "step", Step: out})
}

func (p *browserPage) obsStartWatch() error {
	if err := p.call("Runtime.addBinding", fields{"name": obsBinding, "executionContextName": obsWorld}, nil); err != nil {
		return err
	}
	var res struct{ Identifier string }
	if err := p.call("Page.addScriptToEvaluateOnNewDocument", fields{"worldName": obsWorld, "source": obsScript, "runImmediately": true}, &res); err != nil {
		p.obsSend("Runtime.removeBinding", fields{"name": obsBinding})
		return err
	}
	p.obs.watchID = res.Identifier
	return nil
}

func (p *browserPage) obsWatch(a fields) (result, error) {
	o := &p.obs
	switch argString(a, "action") {
	case "", "start":
		if !o.watching {
			if err := p.obsStartWatch(); err != nil {
				return result{}, err
			}
			o.watching = true
			o.watchStart = time.Now()
			o.watchStop = time.Time{}
			o.task = obsText(argString(a, "task"), 256)
		}
	case "status":
	case "stop":
		if o.watching {
			o.watching = false
			o.watchStop = time.Now()
			if err := p.call("Runtime.removeBinding", fields{"name": obsBinding}, nil); err != nil {
				return result{}, err
			}
			if err := p.call("Page.removeScriptToEvaluateOnNewDocument", fields{"identifier": o.watchID}, nil); err != nil {
				return result{}, err
			}
		}
	default:
		return result{}, errors.New("未知录制操作")
	}
	return o.obsList("watch", a)
}

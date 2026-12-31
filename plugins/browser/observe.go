package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// All state belongs to one CDP target and is serialized by the tab. No separate
// reader competes with call for replies. Keep neither raw events nor bodies.
type observation struct {
	events                []obsEvent
	serial                int
	rules                 []obsRule
	dialog                *obsDialog
	watching              bool
	watchStart, watchStop time.Time
	watchID, task         string
}

const obsMaxEvents = 384

type obsEvent struct {
	Time    time.Time   `json:"time"`
	Kind    string      `json:"kind"`
	Level   string      `json:"level,omitempty"`
	Text    string      `json:"text,omitempty"`
	URL     string      `json:"url,omitempty"`
	Step    fields      `json:"step,omitempty"`
	Request *obsRequest `json:"request,omitempty"`
}

type obsRequest struct {
	ID             string `json:"id"`
	URL            string `json:"url"`
	Method         string `json:"method"`
	Type           string `json:"type"`
	Status         int    `json:"status,omitempty"`
	Mime           string `json:"mime,omitempty"`
	Bytes          int64  `json:"bytes,omitempty"`
	Millis         int64  `json:"ms,omitempty"`
	Error          string `json:"error,omitempty"`
	Finished       bool   `json:"finished"`
	rawID          string
	start          float64
	sent, received fields
}

func (o *observation) obsAdd(e obsEvent) {
	if len(o.events) == obsMaxEvents {
		copy(o.events, o.events[1:])
		o.events = o.events[:obsMaxEvents-1]
	}
	e.Time = time.Now()
	o.events = append(o.events, e)
}

func (o *observation) obsLookup(id string, internal bool) *obsRequest {
	if id == "" {
		return nil
	}
	for i := len(o.events) - 1; i >= 0; i-- {
		r := o.events[i].Request
		if r != nil && ((internal && r.rawID == id) || (!internal && r.ID == id)) {
			return r
		}
	}
	return nil
}

func (p *browserPage) startObserving() error {
	// Body retention is Chrome's bounded buffer. Never request uploads or extra
	// header events. The request tool fetches an eligible body only on demand.
	if err := p.call("Network.enable", fields{"maxTotalBufferSize": 2 << 20, "maxResourceBufferSize": 256 << 10, "maxPostDataSize": 0}, nil); err != nil {
		return err
	}
	for _, name := range []string{"Page.enable", "Runtime.enable", "Log.enable"} {
		if err := p.call(name, fields{}, nil); err != nil {
			return err
		}
	}
	return nil
}

// Called while reading a command's response. Do not call p.call recursively.
func (p *browserPage) observeEvent(method string, params json.RawMessage) {
	var e struct {
		RequestID, Type, ErrorText, Message, Name, Payload string
		URL, ResourceType                                  string
		Timestamp                                          float64
		EncodedDataLength                                  int64
		Request                                            struct {
			URL, Method string
			Headers     fields
		}
		Response, RedirectResponse *struct {
			URL, MimeType string
			Status        int
			Headers       fields
		}
		Frame            struct{ ParentID, URL string }
		Entry            struct{ Level, Text, URL string }
		ExceptionDetails struct {
			Text, URL string
			Exception struct{ Description string }
		}
		Args []struct {
			Value       any
			Description string
		}
	}
	switch method {
	case "Network.requestWillBeSent", "Network.responseReceived", "Network.loadingFinished", "Network.loadingFailed", "Runtime.consoleAPICalled", "Runtime.exceptionThrown", "Log.entryAdded", "Page.frameNavigated", "Page.navigatedWithinDocument", "Page.javascriptDialogOpening", "Fetch.requestPaused", "Runtime.bindingCalled":
	default:
		return
	}
	if json.Unmarshal(params, &e) != nil {
		return
	}
	o := &p.obs
	switch method {
	case "Network.requestWillBeSent":
		if prev := o.obsLookup(e.RequestID, true); prev != nil && e.RedirectResponse != nil {
			prev.Status = e.RedirectResponse.Status
			prev.received = obsHeaders(e.RedirectResponse.Headers)
			prev.Finished = true
			prev.rawID = ""
			prev.Millis = int64((e.Timestamp - prev.start) * 1000)
		}
		if e.RequestID == "" || len(e.RequestID) > 128 {
			return
		}
		o.serial++
		o.obsAdd(obsEvent{Kind: "request", Request: &obsRequest{
			ID: fmt.Sprintf("r%d", o.serial), rawID: e.RequestID, URL: obsURL(e.Request.URL),
			Method: obsClip(e.Request.Method, 16), Type: obsClip(e.Type, 32),
			sent: obsHeaders(e.Request.Headers), start: e.Timestamp,
		}})
	case "Network.responseReceived":
		if r := o.obsLookup(e.RequestID, true); r != nil && e.Response != nil {
			r.Status = e.Response.Status
			r.Mime = obsClip(e.Response.MimeType, 100)
			r.received = obsHeaders(e.Response.Headers)
			if e.Type != "" {
				r.Type = obsClip(e.Type, 32)
			}
		}
	case "Network.loadingFinished", "Network.loadingFailed":
		if r := o.obsLookup(e.RequestID, true); r != nil {
			r.Finished = true
			r.Millis = int64((e.Timestamp - r.start) * 1000)
			r.Bytes = e.EncodedDataLength
			r.Error = obsText(e.ErrorText, 240)
			if method == "Network.loadingFailed" && r.Error == "" {
				r.Error = "failed"
			}
		}
	case "Runtime.consoleAPICalled":
		var values []string
		for _, a := range e.Args[:min(12, len(e.Args))] {
			switch v := a.Value.(type) {
			case string, float64, bool:
				values = append(values, obsClip(fmt.Sprint(v), 2048))
			default:
				values = append(values, obsClip(a.Description, 2048))
			}
		}
		level := e.Type
		if level == "warn" {
			level = "warning"
		}
		if level == "assert" {
			level = "error"
		}
		o.obsAdd(obsEvent{Kind: "console", Level: obsClip(level, 24), Text: obsText(strings.Join(values, " "), 2048)})
	case "Runtime.exceptionThrown":
		d := e.ExceptionDetails
		o.obsAdd(obsEvent{Kind: "console", Level: "error", Text: obsText(d.Text+" "+d.Exception.Description, 2048), URL: obsURL(d.URL)})
	case "Log.entryAdded":
		o.obsAdd(obsEvent{Kind: "console", Level: obsClip(e.Entry.Level, 24), Text: obsText(e.Entry.Text, 2048), URL: obsURL(e.Entry.URL)})
	case "Page.frameNavigated":
		if e.Frame.ParentID == "" {
			o.obsAdd(obsEvent{Kind: "page", URL: obsURL(e.Frame.URL)})
		}
	case "Page.navigatedWithinDocument":
		o.obsAdd(obsEvent{Kind: "page", URL: obsURL(e.URL)})
	case "Page.javascriptDialogOpening":
		reply := fields{"accept": e.Type == "alert"}
		if d := o.dialog; d != nil {
			reply["accept"] = d.accept
			if d.accept && e.Type == "prompt" {
				reply["promptText"] = d.text
			}
			if !d.always {
				o.dialog = nil
			}
		}
		p.obsSend("Page.handleJavaScriptDialog", reply)
		o.obsAdd(obsEvent{Kind: "dialog", Level: obsClip(e.Type, 20), Text: obsText(e.Message, 512), Step: fields{"accept": reply["accept"]}})
	case "Fetch.requestPaused":
		p.obsPaused(e.RequestID, e.Request.URL, e.Request.Method, e.ResourceType)
	case "Runtime.bindingCalled":
		if o.watching && e.Name == obsBinding {
			o.obsStep(e.Payload)
		}
	}
}

func (p *browserPage) observe(op string, args fields) (result, error) {
	// Flush pending notifications even while the workbench is in the background.
	if err := p.call("Target.getTargetInfo", fields{}, nil); err != nil {
		return result{}, err
	}
	switch op {
	case "console", "network", "history":
		if op == "history" && argString(args, "id") != "" {
			return p.obsDetails(args)
		}
		return p.obs.obsList(op, args)
	case "request":
		return p.obsDetails(args)
	case "intercept":
		return p.obsIntercept(args)
	case "dialog":
		if len(argString(args, "text")) > 4096 {
			return result{}, errors.New("对话框文本过长")
		}
		p.obs.dialog = &obsDialog{argBool(args, "accept"), argBool(args, "always"), argString(args, "text")}
		return textResult(fields{"armed": true, "always": p.obs.dialog.always, "accept": p.obs.dialog.accept})
	case "watch":
		return p.obsWatch(args)
	}
	return result{}, errors.New("未知浏览器观察操作")
}

func (p *browserPage) obsDetails(args fields) (result, error) {
	ids := []string{}
	if id := argString(args, "id"); id != "" {
		ids = append(ids, id)
	}
	if many, ok := args["ids"].([]any); ok {
		for _, v := range many {
			id, _ := v.(string)
			ids = append(ids, id)
		}
	}
	if len(ids) < 1 || len(ids) > 8 {
		return result{}, errors.New("请指定 1 至 8 个请求 ID")
	}
	rows := []fields{}
	for _, id := range ids {
		r := p.obs.obsLookup(id, false)
		if r == nil {
			return result{}, errors.New("请求不存在或已从当前标签的缓存淘汰")
		}
		row := fields{"request": r, "requestHeaders": r.sent, "responseHeaders": r.received}
		rows = append(rows, row)
		m := strings.ToLower(r.Mime)
		if !r.Finished || r.rawID == "" || r.Error != "" || (m != "application/json" && !strings.HasSuffix(m, "+json") && m != "text/plain") {
			continue
		}
		var body struct {
			Body          string
			Base64Encoded bool
		}
		if err := p.call("Network.getResponseBody", fields{"requestId": r.rawID}, &body); err != nil {
			if p.conn == nil {
				return result{}, err
			}
			row["bodyUnavailable"] = true
			continue
		}
		if body.Base64Encoded {
			v, err := base64.StdEncoding.DecodeString(body.Body)
			if err != nil {
				continue
			}
			body.Body = string(v)
		}
		row["body"] = obsBody(body.Body, m)
	}
	return textResult(rows)
}

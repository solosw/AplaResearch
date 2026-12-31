package nativevue

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/solosw/AplaResearch/sdk/gopage"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// StartControls consumes literal control trees. It shares Gio layout and CSS
// with Vue pages but never creates a JavaScript runtime or evaluates source.
func StartControls(parent context.Context, page *vuepage.Page, config gopage.Config, badge string, wake func()) *Engine {
	e := newEngine(parent, wake)
	c := &controls{Engine: e, page: page, config: config, badge: badge, width: 800, height: 600}
	go func() {
		defer close(e.done)
		defer page.Close()
		defer e.cancel()
		for e.ctx.Err() == nil {
			if err := c.session(); err != nil {
				if e.ctx.Err() == nil {
					e.fail(err)
				}
				return
			}
		}
	}()
	return e
}

type controls struct {
	*Engine
	page          *vuepage.Page
	config        gopage.Config
	badge         string
	width, height int
	theme         <-chan struct{}
	kind          string
	sheet         *cssSheet
	root          *gopage.Node
	fields        map[int]string
	edits         map[int]uint64
	targets       map[int]*Node
	notice        string
	sessionID     string
}

var errFrame = errors.New("原生控件页面返回了无效的内容")

func (c *controls) call(ctx context.Context, method string, req gopage.Request) (gopage.Frame, error) {
	var f gopage.Frame
	data, err := json.Marshal(req)
	if err != nil {
		return f, err
	}
	raw, err := c.page.CallNative(ctx, method, data)
	if err != nil {
		return f, err
	}
	if len(raw) > 768<<10 || json.Unmarshal(raw, &f) != nil || f.Session == "" || len(f.Session) > 256 || req.Type != "open" && f.Session != req.Session || f.After < req.After || (f.Done || req.Type == "open") && f.Root == nil {
		return f, errFrame
	}
	return f, nil
}

// Only the poll can overlap user actions. Acknowledgements follow rendering,
// so a lost reply retries the same cursor, never the last user action.
func (c *controls) session() error {
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	cfg := c.config
	initial, err := c.call(ctx, cfg.Method, gopage.Request{Type: "open"})
	if err != nil {
		return err
	}
	id := initial.Session
	c.sessionID = id
	params, _ := json.Marshal(map[string]string{"session": id})
	release, err := c.page.KeepNative(ctx, cfg.Ping, params, cfg.Close)
	if err != nil {
		_, _ = c.page.CallNative(ctx, cfg.Close, params)
		return err
	}
	c.fields = make(map[int]string)
	c.edits = make(map[int]uint64)
	c.root = nil
	c.notice = ""
	var revision uint64
	done := false
	accept := func(f gopage.Frame) error {
		// A poll can finish before an action but arrive afterwards. Acknowledge
		// its output once without restoring its older tree, drafts or status.
		if f.Root != nil && c.root != nil && f.Revision <= revision {
			f.Root, f.Clear, f.Done = nil, nil, false
			if f.Badge != nil && f.Badge.Increment > 0 {
				f.Badge = &gopage.Badge{Increment: f.Badge.Increment}
			} else {
				f.Badge = nil
			}
		}
		if f.Root != nil {
			c.root, revision = f.Root, f.Revision
		}
		for _, id := range f.Clear {
			delete(c.fields, id)
		}
		if f.Root != nil || len(f.Clear) > 0 || c.notice != "" {
			c.notice = ""
			if err := c.render(); err != nil {
				return err
			}
		}
		if f.Badge != nil && c.badge != "" {
			data, _ := json.Marshal(f.Badge)
			_, _ = c.page.CallNative(ctx, c.badge, data)
		}
		if f.Done {
			done = true
			release()
		}
		return nil
	}
	if err := accept(initial); err != nil {
		return err
	}
	type result struct {
		frame gopage.Frame
		err   error
	}
	responses := make(chan result, 1)
	after := initial.After
	poll := func(wait time.Duration) {
		if done {
			return
		}
		go func(cursor int64) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			f, err := c.call(ctx, cfg.Poll, gopage.Request{Type: "poll", Session: id, After: cursor})
			responses <- result{f, err}
		}(after)
	}
	poll(0)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.visible:
			// Keep receiving background output and badges while the tab is hidden.
			continue
		case size := <-c.sizes:
			c.width, c.height = size.X, size.Y
			c.sheet = nil
		case <-c.theme:
			c.sheet = nil
		case r := <-responses:
			if done {
				continue
			}
			if r.err != nil {
				if errors.Is(r.err, errFrame) {
					return r.err
				}
				if !c.page.KeepingAlive() {
					return r.err
				}
				c.notice = "等待重新连接…"
				poll(2 * time.Second)
				break
			}
			if err := accept(r.frame); err != nil {
				return err
			}
			after = r.frame.After
			poll(16 * time.Millisecond)
			continue
		case event := <-c.events:
			// A restart can reuse control IDs while old input is still queued.
			if event.session != id {
				continue
			}
			target := c.targets[event.ID]
			if target == nil || attrSet(target, "disabled") {
				continue
			}
			if done {
				if event.Type == "click" && target.Tag == "button" && attrSet(target, "data-restart") {
					return nil
				}
				continue
			}
			if target.Tag == "input" && event.Type == "input" {
				c.fields[event.ID] = event.Value
				c.edits[event.ID] = event.Edit
				continue
			}
			req := gopage.Request{Session: id, Type: event.Type, ID: event.ID, Key: event.Key, Value: event.Value}
			switch {
			case target.Tag == "grid":
				switch event.Type {
				case "resize", "mouse", "key", "text", "paste", "scroll":
					req.X, req.Y, req.Mods = int(event.X), int(event.Y), event.Mods
				default:
					continue
				}
			case target.Tag == "button" && event.Type == "click", target.Tag == "input" && event.Type == "keydown" && event.Key == "Enter":
				req.Fields = c.fields
			default:
				continue
			}
			f, err := c.call(ctx, cfg.Method, req)
			if err != nil {
				if errors.Is(err, errFrame) {
					return err
				}
				c.notice = err.Error()
				break
			}
			if err := accept(f); err != nil {
				return err
			}
			continue
		}
		if err := c.render(); err != nil {
			return err
		}
	}
}

func (c *controls) render() error {
	if c.sheet == nil {
		kind, css, notify := c.page.NativeTheme()
		c.kind, c.theme = kind, notify
		c.sheet = parseStyles(documentStyle+css+c.config.CSS, c.width, c.height)
	}
	// Rebuild a private immutable snapshot. Do not retain any user draft in the
	// plugin's tree or accept event handlers, URLs or arbitrary node kinds.
	const maxID = 1 << 20
	seen := map[int]bool{}
	c.targets = map[int]*Node{}
	count := 0
	var convert func(*gopage.Node, int) (*Node, error)
	convert = func(src *gopage.Node, depth int) (*Node, error) {
		count++
		if src == nil || depth > 48 || count > 4096 || src.ID < 0 || src.ID > maxID || seen[src.ID] || len(src.Children) > 4096 || len(src.Children) > 0 && src.Text != "" {
			return nil, errFrame
		}
		if (src.Tag == "grid") != (src.Grid != nil) {
			return nil, errFrame
		}
		n := &Node{Tag: src.Tag, Text: src.Text, ID: src.ID, Attr: src.Attr, Grid: src.Grid}
		for attr := range src.Attr {
			switch attr {
			case "class", "title", "aria-label", "placeholder", "value", "disabled", "data-scroll-to-end", "data-restart", "style", "autofocus":
			default:
				return nil, errFrame
			}
		}
		if src.ID == 0 {
			n.ID = maxID + count
		} else {
			seen[src.ID] = true
		}
		switch n.Tag {
		case "div", "section", "span", "pre", "code", "strong", "small", "header", "label":
		case "button", "input", "grid":
			if src.ID == 0 || len(src.Children) != 0 || n.Tag == "grid" && src.Text != "" {
				return nil, errFrame
			}
			c.targets[src.ID] = n
			if n.Tag == "input" {
				n.Attr = maps.Clone(src.Attr)
				if n.Attr == nil {
					n.Attr = map[string]string{}
				}
				value, exists := c.fields[n.ID]
				if !exists {
					value = n.Attr["value"]
					c.fields[n.ID] = value
				}
				n.Attr["value"] = value
				n.Attr["maxlength"] = "32768"
				n.Edit = c.edits[n.ID]
				n.Events = map[string]bool{"keydown": true}
			}
		default:
			return nil, errFrame
		}
		for _, child := range src.Children {
			x, err := convert(child, depth+1)
			if err != nil {
				return nil, errFrame
			}
			n.Children = append(n.Children, x)
		}
		return n, nil
	}
	panel, err := convert(c.root, 0)
	if err != nil {
		return err
	}
	for id := range c.fields {
		if n := c.targets[id]; n == nil || n.Tag != "input" {
			delete(c.fields, id)
			delete(c.edits, id)
		}
	}
	body := &Node{Tag: "body", ID: maxID + 4097, Attr: map[string]string{"class": c.kind}, Children: []*Node{panel}}
	if c.notice != "" {
		body.Children = []*Node{{ID: maxID + 4098, Tag: "div", Text: c.notice, Attr: map[string]string{"style": "color:var(--vscode-errorForeground,#c33);padding:5px"}}, panel}
	}
	sheet := *c.sheet
	sheet.apply(body, nil, nil)
	if err := prepareGrids(&sheet, body, nil); err != nil {
		return err
	}
	previous := c.latest.Load()
	if c.ctx.Err() == nil && c.latest.CompareAndSwap(previous, &Frame{Tree: body, session: c.sessionID}) {
		c.wake()
	}
	return nil
}

package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// IDs are local to one Chrome profile, never reused within its lifetime.
type pageInfo struct {
	ID     int    `json:"tabId"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Active bool   `json:"active"`
}

func (t *tab) addPage(p *browserPage) {
	t.next++
	p.number = t.next
	t.pages = append(t.pages, p)
}
func (t *tab) listPages() []pageInfo {
	rows := make([]pageInfo, 0, len(t.pages))
	for _, p := range t.pages {
		rows = append(rows, pageInfo{p.number, p.title, p.address, p == t.page})
	}
	return rows
}
func (t *tab) lookup(id int) *browserPage {
	if id == 0 {
		return t.page
	}
	for _, p := range t.pages {
		if p.number == id {
			return p
		}
	}
	return nil
}
func (p *browserPage) targetID() string {
	_, id, _ := strings.Cut(p.endpoint, "/devtools/page/")
	return id
}
func (t *tab) newPage(id string) (*browserPage, error) {
	if id == "" || strings.ContainsAny(id, "/\\?#%.") {
		return nil, errors.New("无效页面 ID")
	}
	base, _, ok := strings.Cut(t.page.endpoint, "/devtools/page/")
	if !ok {
		return nil, errors.New("无效调试地址")
	}
	p := &browserPage{endpoint: base + "/devtools/page/" + id, ctx: t.page.ctx, profileSlot: t.page.profileSlot}
	t.addPage(p)
	return p, nil
}

// Pick up link-opened pages in this dedicated Chrome, never an external browser.
func (t *tab) discover() error {
	var list struct {
		TargetInfos []struct{ TargetID, Type, URL, Title string }
	}
	if err := t.page.call("Target.getTargets", fields{}, &list); err != nil {
		return err
	}
	t.discovered = time.Now()
	byID := map[string]*browserPage{}
	for _, p := range t.pages {
		byID[p.targetID()] = p
	}
	seen := map[*browserPage]bool{}
	for _, row := range list.TargetInfos {
		if row.Type != "page" {
			continue
		}
		p := byID[row.TargetID]
		if p == nil {
			if len(t.pages) >= 24 || !validURL(row.URL) && row.URL != "about:blank" {
				continue
			}
			var err error
			p, err = t.newPage(row.TargetID)
			if err != nil {
				continue
			}
		}
		seen[p] = true
		p.title = row.Title[:min(512, len(row.Title))]
		p.address = row.URL[:min(2048, len(row.URL))]
	}
	if len(seen) > 0 {
		for _, p := range byID {
			if !seen[p] {
				t.forget(p)
			}
		}
	}
	return nil
}
func (t *tab) forget(p *browserPage) {
	p.disconnect()
	for i, v := range t.pages {
		if v == p {
			t.pages = append(t.pages[:i], t.pages[i+1:]...)
			break
		}
	}
	if t.page == p && len(t.pages) > 0 {
		t.page = t.pages[0]
	}
}
func (t *tab) activate(p *browserPage) error {
	if p.conn == nil {
		if err := p.connect(p.ctx); err != nil {
			return err
		}
	}
	if err := p.call("Page.bringToFront", fields{}, nil); err != nil {
		return err
	}
	t.page = p
	return nil
}
func (t *tab) manage(a action) (result, error) {
	switch a.Action {
	case "tabs":
		if err := t.discover(); err != nil {
			return result{}, err
		}
	case "open":
		address := argString(a.Args, "url")
		if !validURL(address) {
			return result{}, errors.New("仅支持 HTTP(S) 页面")
		}
		if len(t.pages) >= 24 {
			return result{}, errors.New("请先关闭不用的页面")
		}
		var v struct{ TargetID string }
		if err := t.page.call("Target.createTarget", fields{"url": "about:blank"}, &v); err != nil {
			return result{}, err
		}
		p, err := t.newPage(v.TargetID)
		if err != nil {
			return result{}, err
		}
		previous := t.page
		if err = t.activate(p); err != nil {
			t.forget(p)
			_ = previous.call("Target.closeTarget", fields{"targetId": v.TargetID}, nil)
			return result{}, err
		}
		if previous.width > 0 {
			if err := p.resize(previous.width, previous.height); err != nil {
				return result{}, err
			}
		}
		if _, err = p.do(action{Action: "navigate", URL: address}); err != nil {
			return result{}, err
		}
		p.address = address
	case "close", "switch":
		p := t.lookup(a.TabID)
		if a.TabID < 1 || p == nil {
			return result{}, errors.New("页面不存在，请刷新页面列表")
		}
		if a.Action == "switch" {
			if err := t.activate(p); err != nil {
				return result{}, err
			}
			break
		}
		if len(t.pages) < 2 {
			return result{}, errors.New("最后一个页面请在工作台关闭")
		}
		if t.page == p {
			for _, next := range t.pages {
				if next != p {
					if err := t.activate(next); err != nil {
						return result{}, err
					}
					break
				}
			}
		}
		if err := t.page.call("Target.closeTarget", fields{"targetId": p.targetID()}, nil); err != nil {
			return result{}, err
		}
		t.forget(p)
	}
	return textResult(fields{"tabId": t.page.number, "tabs": t.listPages()})
}

// Hidden panels stop asking for images. Drain CDP events (including dialogs
// and intercepted requests) even while no screenshots are requested.
func (t *tab) servicePages(ctx context.Context) {
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !t.mu.TryLock() {
				continue
			}
			for _, p := range t.pages {
				if p.conn != nil && time.Since(p.lastResponse) > 350*time.Millisecond {
					_ = p.call("Target.getTargetInfo", fields{}, nil)
				}
			}
			t.mu.Unlock()
		}
	}
}

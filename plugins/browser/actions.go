package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
)

var keys = map[string]int{"Enter": 13, "Escape": 27, "Backspace": 8, "Tab": 9, "ArrowUp": 38, "ArrowDown": 40, "ArrowLeft": 37, "ArrowRight": 39, "Home": 36, "End": 35, "Delete": 46, "PageUp": 33, "PageDown": 34}

func validURL(s string) bool {
	u, err := url.Parse(s)
	return len(s) <= 8192 && err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func (p *browserPage) do(a action) (result, error) {
	var r result
	switch a.Action {
	case "poll", "screenshot":
		if a.Action == "poll" && p.dev.paused != nil {
			r.Status = "页面已暂停调试"
			return r, p.call("Target.getTargetInfo", fields{}, nil)
		}
		if a.Action == "poll" && !p.dev.viewport && (p.width != a.Width || p.height != a.Height) {
			if a.Width < 320 || a.Height < 200 || a.Width > 1440 || a.Height > 1000 {
				return r, errors.New("无效的浏览器尺寸")
			}
			if err := p.resize(a.Width, a.Height); err != nil {
				return r, err
			}
		}
		var info struct{ TargetInfo struct{ URL, Title string } }
		if err := p.call("Target.getTargetInfo", fields{}, &info); err != nil {
			return r, err
		}
		r.URL = info.TargetInfo.URL
		r.Title = info.TargetInfo.Title
		if len(r.URL) > 8192 {
			r.URL = "…"
		}
		if len(r.Title) > 1024 {
			r.Title = r.Title[:1024]
		}
		if a.Action == "poll" && r.URL == "about:blank" && (r.Title == "" || r.Title == "about:blank") {
			r.Status = "正在打开百度…"
			return r, nil
		}
		for _, quality := range []int{74, 40, 15} {
			var shot struct{ Data string }
			if err := p.call("Page.captureScreenshot", fields{"format": "jpeg", "quality": quality, "captureBeyondViewport": false}, &shot); err != nil {
				// During a cross-origin navigation the old renderer can detach before
				// the new one is ready. Preserve the last image until the next poll.
				if a.Action == "poll" && err.Error() == "Not attached to an active page" {
					r.Status = "正在切换页面…"
					return r, nil
				}
				return r, err
			}
			if len(shot.Data) < 850000 {
				if a.Action == "poll" {
					sum := sha256.Sum256([]byte(shot.Data))
					r.FrameID = hex.EncodeToString(sum[:16])
					if a.FrameID == r.FrameID {
						return r, nil
					}
				}
				r.Frame = shot.Data
				return r, nil
			}
		}
		return r, errors.New("画面过大，请缩小窗口")
	case "navigate":
		if !validURL(a.URL) {
			return r, errors.New("只支持不带用户凭据的 HTTP(S) 地址")
		}
		var nav struct{ ErrorText string }
		if err := p.call("Page.navigate", fields{"url": a.URL}, &nav); err != nil {
			return r, err
		}
		if nav.ErrorText != "" {
			return r, errors.New(nav.ErrorText)
		}
		return r, nil
	case "reload":
		return r, p.call("Page.reload", fields{}, nil)
	case "back", "forward":
		var h struct {
			CurrentIndex int
			Entries      []struct{ ID int }
		}
		if err := p.call("Page.getNavigationHistory", fields{}, &h); err != nil {
			return r, err
		}
		i := h.CurrentIndex + 1
		if a.Action == "back" {
			i -= 2
		}
		if i < 0 || i >= len(h.Entries) {
			return r, errors.New("没有更多浏览记录")
		}
		return r, p.call("Page.navigateToHistoryEntry", fields{"entryId": h.Entries[i].ID}, nil)
	case "insert":
		if len(a.Text) > 16384 {
			return r, errors.New("输入内容过长")
		}
		return r, p.call("Input.insertText", fields{"text": a.Text}, nil)
	case "key":
		code, ok := keys[a.Key]
		if !ok {
			return r, errors.New("不支持的按键")
		}
		down := fields{"type": "rawKeyDown", "key": a.Key, "code": a.Key, "windowsVirtualKeyCode": code}
		if a.Key == "Enter" {
			down["type"] = "keyDown"
			down["text"] = "\r"
		}
		if err := p.call("Input.dispatchKeyEvent", down, nil); err != nil {
			return r, err
		}
		return r, p.call("Input.dispatchKeyEvent", fields{"type": "keyUp", "key": a.Key, "code": a.Key, "windowsVirtualKeyCode": code}, nil)
	case "scroll", "click":
		if a.X < 0 || a.Y < 0 || a.X >= p.width || a.Y >= p.height {
			return r, errors.New("坐标超出当前视口")
		}
		if a.Action == "scroll" {
			return r, p.call("Input.dispatchMouseEvent", fields{"type": "mouseWheel", "x": a.X, "y": a.Y, "deltaX": a.DX, "deltaY": a.DY}, nil)
		}
		for _, phase := range []string{"mousePressed", "mouseReleased"} {
			if err := p.call("Input.dispatchMouseEvent", fields{"type": phase, "x": a.X, "y": a.Y, "button": "left", "clickCount": 1}, nil); err != nil {
				return r, err
			}
		}
		return r, nil
	}
	return r, errors.New("未知浏览器操作")
}

func (p *browserPage) resize(w, h int) error {
	if err := p.call("Emulation.setDeviceMetricsOverride", fields{"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false}, nil); err != nil {
		return err
	}
	p.width, p.height = w, h
	return nil
}

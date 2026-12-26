package pages

import (
	"image"
	"testing"
	"time"

	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func noticeDesktop() *Desktop {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	return &Desktop{Theme: th, buttons: make(map[string]*widget.Clickable), invalidate: func() {}, endpoint: "本机"}
}

func TestNotificationCenter(t *testing.T) {
	d := noticeDesktop()
	p := Notification()
	if p.ID != "apla.notification" || p.Title != "通知中心" {
		t.Fatal("incorrect notification page")
	}
	ctx := C{Ops: new(op.Ops), Now: time.Now(), Constraints: layout.Exact(image.Pt(360, 490))}
	draw := func() { ctx.Ops.Reset(); p.Draw(ctx, d) }
	draw()
	d.notify("已连接", false)
	d.notify("测试错误", true)
	n := &d.notices
	if items := n.visible(); len(items) != 2 || items[0].message != "测试错误" || items[0].at.Before(ctx.Now) || d.unread() != 2 {
		t.Fatal("expected two timestamped, newest-first notices")
	}
	draw()
	d.buttons["notify:filter:错误"].Click()
	draw()
	if items := n.visible(); len(items) != 1 || !items[0].failed {
		t.Fatal("failed to filter errors")
	}
	n.history[1].mark.Click()
	draw()
	if d.unread() != 1 || !n.history[1].read {
		t.Fatal("expected a single read item")
	}
	d.buttons["notify:filter:普通"].Click()
	draw()
	if items := n.visible(); len(items) != 1 || items[0].failed {
		t.Fatal("failed to filter general notices")
	}
	d.buttons["notify:read"].Click()
	draw()
	if d.unread() != 0 {
		t.Fatal("read-all left unread entries")
	}
	d.busy = true
	d.progress = "读取插件列表"
	ctx.Ops.Reset()
	p.Side(ctx, d)
	d.buttons["notify:clear"].Click()
	draw()
	if len(n.history) > 0 || !n.until.IsZero() {
		t.Fatal("clear left entries or a toast")
	}
	for range 101 {
		d.notify("状态变化", false)
	}
	if d.unread() != 100 || len(n.history) != 100 {
		t.Fatal("unbounded notification history")
	}
}

func TestToastLifecycle(t *testing.T) {
	d := noticeDesktop()
	ctx := C{Ops: new(op.Ops), Now: time.Now(), Constraints: layout.Exact(image.Pt(920, 530))}
	visible := func() bool { ctx.Ops.Reset(); return d.toast(ctx).Size != (image.Point{}) }
	if visible() {
		t.Fatal("empty toast occupied space")
	}
	d.notify("已完成", false)
	if !visible() {
		t.Fatal("missing toast")
	}
	d.buttons["notify:dismiss"].Click()
	visible()
	if visible() || d.unread() != 1 {
		t.Fatal("dismiss should only hide the toast")
	}
	d.notify("错误", true)
	ctx.Now = d.notices.until
	if visible() {
		t.Fatal("toast did not expire")
	}
	d.prefs.Mute = true
	d.notify("已静音", false)
	d.prefs.Mute = false
	if visible() || d.unread() != 3 {
		t.Fatal("muting should suppress new toasts without losing history")
	}
}

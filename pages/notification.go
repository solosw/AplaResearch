package pages

import (
	"fmt"
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type notice struct {
	message      string
	at           time.Time
	failed, read bool
	mark         widget.Clickable
}

type notificationState struct {
	history []*notice
	filter  string
	list    widget.List
	until   time.Time
}

func Notification() Page {
	return Page{ID: "apla.notification", Title: "通知中心", Description: "查看操作进度、完成提示和错误记录。", Draw: notificationCenter, Side: notificationSummary}
}

// Only the window goroutine publishes messages, including completed background operations.
func (d *Desktop) notify(message string, failed bool) {
	n := &d.notices
	now := time.Now()
	n.history = append(n.history, &notice{message: message, failed: failed, at: now})
	if len(n.history) > 100 {
		n.history[0] = nil
		n.history = n.history[1:]
	}
	n.list.Position = layout.Position{}
	n.until = time.Time{}
	if !d.prefs.Mute {
		n.until = now.Add(4 * time.Second)
	}
	d.invalidate()
}

func (d *Desktop) unread() int {
	count := 0
	for _, item := range d.notices.history {
		if !item.read {
			count++
		}
	}
	return count
}

func (n *notificationState) visible() []*notice {
	items := make([]*notice, 0, len(n.history))
	for i := len(n.history) - 1; i >= 0; i-- {
		item := n.history[i]
		if (n.filter == "错误" && !item.failed) || (n.filter == "普通" && item.failed) {
			continue
		}
		items = append(items, item)
	}
	return items
}

func notificationCenter(g C, d *Desktop) D {
	n := &d.notices
	n.list.Axis = layout.Vertical
	if n.filter == "" {
		n.filter = "全部"
	}
	filter := func(name string) layout.FlexChild {
		return fixed(d.action("notify:filter:"+name, name, n.filter == name, true, func() { n.filter = name; n.list.Position = layout.Position{} }))
	}
	return col(14,
		fixed(row(6, grow(d.title("通知中心")),
			fixed(d.action("notify:read", "全部已读", false, d.unread() > 0, func() {
				for _, item := range n.history {
					item.read = true
				}
			})),
			fixed(d.action("notify:clear", "清空", false, len(n.history) > 0, func() { n.history = nil; n.until = time.Time{}; n.list.Position = layout.Position{} })),
		)),
		fixed(row(6, filter("全部"), filter("普通"), filter("错误"))),
		fixed(rule),
		grow(func(g C) D {
			items := n.visible()
			if len(items) == 0 {
				return layout.Center.Layout(g, d.sub("暂无通知"))
			}
			return material.List(d.Theme, &n.list).Layout(g, len(items), func(g C, i int) D {
				item := items[i]
				kind, c := "普通", teal
				if item.failed {
					kind, c = "错误", rust
				}
				if item.mark.Clicked(g) {
					item.read = true
					d.invalidate()
				}
				state := d.sub("已读")
				if !item.read {
					state = func(g C) D {
						return material.Clickable(g, &item.mark, inset(4, 5, d.label("标为已读", 12, teal, true)))
					}
				}
				g.Constraints.Min.X = g.Constraints.Max.X
				return col(8,
					fixed(row(8, fixed(d.label(kind, 13, c, true)), grow(d.sub(item.at.Format("01-02 15:04:05"))), fixed(state))),
					fixed(d.label(item.message, 14, ink, !item.read)),
					fixed(inset(0, 6, rule)),
				)(g)
			})
		}),
	)(g)
}

func notificationSummary(g C, d *Desktop) D {
	n := &d.notices
	failed := 0
	for _, item := range n.history {
		if item.failed {
			failed++
		}
	}
	status, color := "已连接", teal
	if d.disconnected {
		status, color = "已断开", rust
	}
	activity := d.sub("暂无后台操作")
	if d.busy {
		progress := d.progress
		if progress == "" {
			progress = "正在处理…"
		}
		activity = row(10, fixed(material.Loader(d.Theme).Layout), grow(d.label(progress, 14, ink, false)))
	}
	return col(14,
		fixed(d.title("运行状态")), fixed(rule),
		fixed(row(8, grow(d.label(d.endpoint, 14, ink, true)), fixed(d.label(status, 13, color, false)))),
		fixed(box(paper, 9, inset(12, 14, activity))),
		fixed(d.sub("本次会话")),
		fixed(d.label(fmt.Sprintf("%d 条通知  ·  %d 条未读  ·  %d 条错误", len(n.history), d.unread(), failed), 14, ink, false)),
		fixed(d.sub("仅保留最近 100 条通知，退出后清空。")),
	)(g)
}

func (d *Desktop) toast(g C) D {
	n := &d.notices
	if len(n.history) == 0 || d.prefs.Mute || !g.Now.Before(n.until) {
		n.until = time.Time{}
		return D{}
	}
	g.Execute(op.InvalidateCmd{At: n.until})
	item := n.history[len(n.history)-1]
	bg := ink
	if item.failed {
		bg = rust
	}
	g.Constraints.Min = image.Point{}
	g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(440))
	label := material.Label(d.Theme, 14, item.message)
	label.MaxLines = 2
	label.Color = white
	return layout.Inset{Bottom: 14}.Layout(g, box(bg, 10, inset(14, 8, row(12,
		grow(label.Layout), fixed(d.action("notify:dismiss", "关闭", false, true, func() { n.until = time.Time{} })),
	))))
}

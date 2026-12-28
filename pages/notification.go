package pages

import (
	"fmt"
	"image"
	"image/color"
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
	filter := func(name, label string) layout.FlexChild {
		return fixed(d.action("notify:filter:"+name, label, n.filter == name, true, func() { n.filter = name; n.list.Position = layout.Position{} }))
	}
	return col(14,
		fixed(row(6, grow(d.title(d.tr("通知中心", "Notifications"))),
			fixed(d.action("notify:read", d.tr("全部已读", "Mark all read"), false, d.unread() > 0, func() {
				for _, item := range n.history {
					item.read = true
				}
			})),
			fixed(d.action("notify:clear", d.tr("清空", "Clear"), false, len(n.history) > 0, func() { n.history = nil; n.until = time.Time{}; n.list.Position = layout.Position{} })),
		)),
		fixed(row(6, filter("全部", d.tr("全部", "All")), filter("普通", d.tr("普通", "Info")), filter("错误", d.tr("错误", "Errors")))),
		fixed(d.rule),
		grow(func(g C) D {
			items := n.visible()
			if len(items) == 0 {
				return layout.Center.Layout(g, d.sub(d.tr("暂无通知", "No notifications")))
			}
			return d.themedList(&n.list).Layout(g, len(items), func(g C, i int) D {
				item := items[i]
				kind, c := d.tr("普通", "Info"), d.color("notificationsInfoIcon.foreground", d.colors.Accent)
				if item.failed {
					kind, c = d.tr("错误", "Error"), d.color("notificationsErrorIcon.foreground", d.colors.Danger)
				}
				if item.mark.Clicked(g) {
					item.read = true
					d.invalidate()
				}
				secondary := d.color("notifications.foreground", d.colors.Muted)
				state := d.label(d.tr("已读", "Read"), 13, secondary, false)
				if !item.read {
					state = func(g C) D {
						return material.Clickable(g, &item.mark, inset(4, 5, d.label(d.tr("标为已读", "Mark as read"), 12, d.color("notificationsLink.foreground", d.colors.Accent), true)))
					}
				}
				g.Constraints.Min.X = g.Constraints.Max.X
				stamp := d.label(item.at.Format("01-02 15:04:05"), 13, secondary, false)
				return box(d.color("notifications.background", d.colors.Surface), 6, col(8,
					fixed(row(8, fixed(d.label(kind, 13, c, true)), grow(stamp), fixed(state))),
					fixed(d.label(item.message, 14, d.color("notifications.foreground", d.colors.Text), !item.read)),
					fixed(inset(0, 6, d.rule)),
				))(g)
			})
		}),
	)(g)
}

func (d *Desktop) activityLabel() string {
	switch d.progress {
	case "正在连接…":
		return d.tr(d.progress, "Connecting…")
	case "正在连接 SSH…":
		return d.tr(d.progress, "Connecting via SSH…")
	case "正在检测远端系统和架构…":
		return d.tr(d.progress, "Checking remote OS and architecture…")
	case "正在校验远端 apla-core…":
		return d.tr(d.progress, "Verifying remote apla-core…")
	case "正在上传远端 apla-core…":
		return d.tr(d.progress, "Uploading apla-core…")
	case "正在启动远端 apla-core…":
		return d.tr(d.progress, "Starting remote apla-core…")
	case "正在同步远端插件信息…":
		return d.tr(d.progress, "Syncing remote plugins…")
	}
	return d.progress
}

func notificationSummary(g C, d *Desktop) D {
	n := &d.notices
	failed := 0
	for _, item := range n.history {
		if item.failed {
			failed++
		}
	}
	status, color := d.tr("已连接", "Connected"), d.colors.Accent
	if d.disconnected {
		status, color = d.tr("已断开", "Offline"), d.colors.Danger
	}
	activity := d.sub(d.tr("暂无后台操作", "No background tasks"))
	if d.busy {
		progress := d.activityLabel()
		if progress == "" {
			progress = d.tr("正在处理…", "Working…")
		}
		activity = row(10, fixed(material.Loader(d.Theme).Layout), grow(d.label(progress, 14, d.colors.Text, false)))
	}
	return col(14,
		fixed(d.title(d.tr("运行状态", "Status"))), fixed(d.rule),
		fixed(row(8, grow(d.label(d.connectionLabel(d.endpoint), 14, d.colors.Text, true)), fixed(d.label(status, 13, color, false)))),
		fixed(box(d.colors.Panel, 9, inset(12, 14, activity))),
		fixed(d.sub(d.tr("本次会话", "This session"))),
		fixed(d.label(fmt.Sprintf(d.tr("%d 条通知  ·  %d 条未读  ·  %d 条错误", "Total %d  ·  Unread %d  ·  Errors %d"), len(n.history), d.unread(), failed), 14, d.colors.Text, false)),
		fixed(d.sub(d.tr("仅保留最近 100 条通知，退出后清空。", "The last 100 notifications are kept until you quit."))),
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
	bg := d.colors.Text
	if item.failed {
		bg = d.colors.Danger
	}
	g.Constraints.Min = image.Point{}
	g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(440))
	label := material.Label(d.Theme, 14, item.message)
	label.MaxLines = 2
	label.Font = d.textFont(label.Font)
	label.Color = d.color("notifications.foreground", d.colors.Surface)
	bg = d.color("notifications.background", bg)
	var parts []layout.FlexChild
	if item.failed {
		if tint := d.color("notificationsErrorIcon.foreground", color.NRGBA{}); tint.A != 0 {
			parts = append(parts, fixed(d.label(d.tr("错误", "Error"), 13, tint, true)))
		}
	}
	dismiss := d.action("notify:dismiss", d.tr("关闭", "Dismiss"), false, true, func() { n.until = time.Time{} })
	parts = append(parts, grow(label.Layout), fixed(dismiss))
	return layout.Inset{Bottom: 14}.Layout(g, box(bg, 10, inset(14, 8, row(12, parts...))))
}

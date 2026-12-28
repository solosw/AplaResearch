package pages

import (
	"context"
	"fmt"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/layout"
)

// Keep replies and confirmations local to the connection and installation
// that produced the list, even if the next host has the same plugin and PIDs.
type processView struct {
	workspace     *workspaceSession
	bound         context.Context
	plugin        link.Plugin
	focus, serial uint64
	cancel        context.CancelFunc
	done          chan processResult
	confirm       string
	processResult
}

type processResult struct {
	items []link.ProcessInfo
	err   error
}

func (v *processView) current(d *Desktop) bool {
	return !d.disconnected && d.active == v.workspace && d.client == v.workspace.client &&
		v.bound.Err() == nil && d.focusVersion == v.focus && d.packageSerial == v.serial && d.current() == v.plugin &&
		(!v.plugin.Enabled || v.workspace.currentUISource(v.bound, v.plugin.ID))
}

func (v *processView) load(d *Desktop, stop string) {
	if v.done != nil || !v.current(d) {
		return
	}
	ctx, cancel := context.WithTimeout(v.workspace.ctx, 15*time.Second)
	done := make(chan processResult, 1)
	v.cancel, v.done, v.confirm = cancel, done, ""
	v.processResult = processResult{}
	client, plugin, invalidate := v.workspace.client, v.plugin.ID, d.invalidate
	go func() {
		defer cancel()
		var result processResult
		if stop != "" {
			result.err = client.StopProcess(ctx, plugin, stop)
		}
		if result.err == nil {
			result.items, result.err = client.Processes(ctx, plugin)
		}
		done <- result
		invalidate()
	}()
}

func (m *pluginManager) processPage(g C, d *Desktop, p link.Plugin, ready bool) D {
	if m.processes != nil && !m.processes.current(d) {
		m.selectSection("processes")
	}
	if d.disconnected || d.client == nil || d.active == nil || d.active.client != d.client || d.active.ctx.Err() != nil {
		return d.sub(d.tr("内核已断开，请先恢复连接。", "Reconnect to the core first."))(g)
	}
	if m.processes == nil {
		bound := d.active.bind(d.active.ctx)
		if p.Enabled && !d.active.currentUISource(bound, p.ID) {
			return d.sub(d.tr("请重新扫描插件。", "Rescan plugins to continue."))(g)
		}
		m.processes = &processView{workspace: d.active, bound: bound, plugin: p, focus: d.focusVersion, serial: d.packageSerial}
		m.processes.load(d, "")
	}
	v := m.processes
	select {
	case v.processResult = <-v.done:
		v.done = nil
	default:
	}
	ready = ready && v.done == nil
	live := 0
	var rows []W
	for _, info := range v.items {
		if info.ExitedAt.IsZero() {
			live++
		}
		rows = append(rows, v.processRow(d, info, ready))
	}
	status := fmt.Sprintf(d.tr("运行中 %d · 已退出 %d", "%d active · %d exited"), live, len(v.items)-live)
	switch {
	case v.done != nil:
		status = d.tr("正在更新进程列表…", "Updating processes…")
	case v.err != nil:
		status = d.tr("更新失败", "Update failed")
		rows = append(rows, d.label(v.err.Error(), 13, d.colors.Danger, false))
	case len(rows) == 0:
		status = d.tr("暂无进程记录", "No process records")
	}
	refresh := d.action("plugin.process.refresh", d.tr("刷新", "Refresh"), false, ready, func() {
		m.detailBody.Position = layout.Position{}
		v.load(d, "")
	})
	return col(6, fixed(row(6, grow(d.sub(status)), fixed(refresh))), grow(func(g C) D { return m.rows(g, d, rows) }))(g)
}

func (v *processView) processRow(d *Desktop, info link.ProcessInfo, ready bool) W {
	kind := info.Kind
	switch kind {
	case "rpc":
		kind = "RPC"
	case "poll":
		kind = d.tr("轮询", "Polling")
	case "window":
		kind = d.tr("独立窗口", "Window")
	case "terminal":
		kind = d.tr("终端", "Terminal")
	case "acp":
		kind = d.tr("ACP 对话", "ACP chat")
	}
	state := info.State
	switch state {
	case "starting":
		state = d.tr("启动中", "Starting")
	case "running":
		state = d.tr("运行中", "Running")
	case "busy":
		state = d.tr("忙碌", "Busy")
	case "stopping":
		state = d.tr("停止中", "Stopping")
	case "failed":
		state = d.tr("异常退出", "Failed")
	case "exited":
		state = d.tr("已退出", "Exited")
	}
	titleText := kind + " · " + state
	if info.PID > 0 {
		titleText = fmt.Sprintf("%s · PID %d · %s", kind, info.PID, state)
	}
	title := d.label(titleText, 13, d.colors.Text, true)
	canStop := info.CanStop && info.ID != "" && info.ExitedAt.IsZero() && info.Plugin == v.plugin.ID &&
		(info.Kind == "window" || info.Kind == "terminal" || info.Kind == "acp") && (info.State == "running" || info.State == "busy")
	confirm := canStop && v.confirm == info.ID
	if canStop && !confirm {
		stop := d.action("plugin.process.stop:"+info.ID, d.tr("停止", "Stop"), false, ready, func() {
			// Discard a queued click from an earlier confirmation for the same ID.
			delete(d.buttons, "plugin.process.confirm:"+info.ID)
			v.confirm = info.ID
		})
		title = row(6, grow(title), fixed(stop))
	}
	lines := []layout.FlexChild{fixed(title)}
	if info.Workspace != "" {
		lines = append(lines, fixed(d.sub(info.Workspace)))
	}
	const stamp = "2006-01-02 15:04:05"
	details := d.tr("启动 ", "Started ") + info.StartedAt.Local().Format(stamp)
	if info.ChildPID > 0 {
		details += fmt.Sprintf(d.tr(" · 子 PID %d", " · Child PID %d"), info.ChildPID)
	}
	if info.ChildExit != "" {
		details += d.tr(" · 子进程退出 ", " · Child exit ") + info.ChildExit
	} else if info.ChildRSSBytes > 0 {
		details += fmt.Sprintf(d.tr(" · 子进程内存 %.1f MiB", " · Child RSS %.1f MiB"), float64(info.ChildRSSBytes)/(1<<20))
	}
	if info.RSSBytes > 0 {
		details += fmt.Sprintf(d.tr(" · 驻留内存 %.1f MiB", " · RSS %.1f MiB"), float64(info.RSSBytes)/(1<<20))
	}
	if !info.ExitedAt.IsZero() {
		details += d.tr(" · 退出 ", " · Exited ") + info.ExitedAt.Local().Format(stamp)
	}
	lines = append(lines, fixed(d.sub(details)))
	if info.ExitError != "" {
		lines = append(lines, fixed(d.label(info.ExitError, 13, d.colors.Danger, false)))
	}
	if confirm {
		warning := fmt.Sprintf(d.tr("停止 PID %d 会中断当前任务，未保存的内容可能丢失。", "Stopping PID %d interrupts the task. Unsaved work may be lost."), info.PID)
		cancel := d.action("plugin.process.cancel:"+info.ID, d.tr("取消", "Cancel"), false, true, func() { v.confirm = "" })
		label := d.tr("确认停止", "Confirm stop")
		commit := d.pluginButton("plugin.process.confirm:"+info.ID, label, ready, inset(10, 7, d.label(label, 13, d.colors.Danger, true)), func() {
			if v.confirm == info.ID {
				v.load(d, info.ID)
			}
		})
		lines = append(lines, fixed(d.label(warning, 13, d.colors.Danger, false)), fixed(row(6, fixed(cancel), fixed(commit))))
	}
	return box(d.colors.Panel, 8, inset(12, 9, col(4, lines...)))
}

package pages

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"github.com/hashicorp/yamux"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

func attachProcessClient(t *testing.T, u *pluginSourceUI, host string) *yamux.Session {
	t.Helper()
	client, server := sidebarClient(t)
	p := link.Plugin{ID: "demo", Name: "Demo", Version: "1", Protocol: "jsonrpc", Persistent: true, Enabled: true}
	u.d.attach(host, client, &link.Snapshot{Plugins: []link.Plugin{p}, OpenWorkspaces: []string{}})
	for i, p := range u.d.pages {
		if p.ID == "apla.plugins" {
			u.d.pages[i].Draw = u.m.draw
		}
	}
	return server
}

func processRequest(t *testing.T, server *yamux.Session, op, path string) *yamux.Stream {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s, err := server.AcceptStreamWithContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.SetDeadline(time.Now().Add(3 * time.Second))
	var req link.Request
	if err := link.Read(s, &req); err != nil || req.ID != "demo" || req.Op != op || req.Path != path {
		t.Fatalf("request = %+v, %v", req, err)
	}
	return s
}

func processReply(t *testing.T, u *pluginSourceUI, server *yamux.Session, items ...link.ProcessInfo) {
	t.Helper()
	s := processRequest(t, server, "processes", "")
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	if err := link.Write(s, link.Reply{Result: data}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	waitProcessView(t, u)
	if err := u.m.processes.err; err != nil {
		t.Fatal(err)
	}
}

func waitProcessView(t *testing.T, u *pluginSourceUI) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for u.m.processes.done != nil {
		select {
		case <-u.wake:
			u.frame()
		case <-deadline:
			t.Fatal("no process list update")
		}
	}
}

func TestPluginProcessesErrorAndLeave(t *testing.T) {
	u := newPluginSourceUI(t)
	server := attachProcessClient(t, u, sshPrefix+"one")
	u.frame()
	u.click("plugin.pick:demo")
	u.click("plugin.processes")
	s := processRequest(t, server, "processes", "")
	if err := link.Write(s, link.Reply{Error: "core unavailable"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	waitProcessView(t, u)
	u.frame()
	u.expect("更新失败", "core unavailable")
	if u.m.processes.done != nil {
		t.Fatal("spontaneous retry")
	}
	u.click("plugin.process.refresh")
	pending := processRequest(t, server, "processes", "")
	u.d.plugins = append(u.d.plugins, link.Plugin{ID: "other", Name: "Other", Protocol: "jsonrpc"})
	u.d.selected = "other"
	u.frame()
	if u.m.processes != nil || u.m.detail != "" {
		t.Fatal("old host or plugin retained")
	}
	if _, err := pending.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("plugin switch didn't cancel request: %v", err)
	}
	pending.Close()
}

func TestPluginProcesses(t *testing.T) {
	u := newPluginSourceUI(t)
	server := attachProcessClient(t, u, sshPrefix+"one")
	u.frame()
	u.click("plugin.pick:demo")
	u.click("plugin.processes")
	u.expect("正在更新进程列表")
	now := time.Now()
	item := link.ProcessInfo{Info: pluginworker.Info{ID: "worker", Plugin: "demo", Workspace: "/project", PID: 123, ChildPID: 456, State: "busy", Kind: "custom-task", StartedAt: now, RSSBytes: 8 << 20}, CanStop: true}
	other := item
	other.ID, other.CanStop = "other", false
	processReply(t, u, server, item, other)
	u.expect("custom-task", "PID 123", "忙碌", "/project", "子 PID 456", "驻留内存 8.0 MiB", now.Format("2006-01-02"))
	if u.d.buttons["plugin.process.stop:other"] != nil {
		t.Fatal("foreign worker has stop control")
	}
	u.click("plugin.process.stop:worker")
	u.expect("停止 PID 123", "确认停止", "取消")
	u.click("plugin.process.cancel:worker")
	if u.m.processes.confirm != "" || u.m.processes.done != nil {
		t.Fatal("cancel submitted stop")
	}
	u.click("plugin.process.stop:worker")
	u.click("plugin.process.confirm:worker")
	s := processRequest(t, server, "process.stop", "worker")
	if err := link.Write(s, link.Reply{}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	item.ExitedAt, item.State, item.ExitError = now, "failed", "exit status 9"
	processReply(t, u, server, item)
	u.expect("异常退出", "exit status 9")
	if u.d.buttons["plugin.process.stop:worker"] != nil {
		t.Fatal("stop available after exit")
	}
	u.d.prefs.Language = "en"
	u.click("plugin.process.refresh")
	item.Kind, item.State, item.Workspace, item.ExitedAt, item.ExitError = "window", "running", strings.Repeat("/workspace", 10), time.Time{}, ""
	processReply(t, u, server, item)
	u.expect("Processes", "Window", "Running", "Child PID 456", "RSS 8.0 MiB", "Refresh")
	u.click("plugin.process.stop:worker")
	for _, lang := range []string{"en", "zh-CN"} {
		u.d.prefs.Language = lang
		u.ops.Reset()
		size := image.Pt(280, 630)
		window := clip.Rect{Max: size}.Push(&u.ops)
		semantic.DescriptionOp("window").Add(&u.ops)
		g := C{Ops: &u.ops, Source: u.router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		if got := u.m.draw(g, u.d).Size; got != size {
			t.Fatalf("narrow size %v", got)
		}
		window.Pop()
		u.router.Frame(&u.ops)
		u.expect(u.d.tr("确认停止", "Confirm stop"), u.d.tr("刷新", "Refresh"))
		for _, n := range u.router.AppendSemantics(nil) {
			if n.Desc.Class == semantic.Button && (n.Desc.Bounds.Min.X < 0 || n.Desc.Bounds.Max.X > size.X || n.Desc.Bounds.Dx() == 0) {
				t.Errorf("button clipped: %+v", n)
			}
		}
	}
	u.click("plugin.usage")
	if u.m.processes != nil {
		t.Fatal("process view retained after leaving section")
	}
}

func TestPluginProcessesSwitch(t *testing.T) {
	u := newPluginSourceUI(t)
	first := attachProcessClient(t, u, sshPrefix+"one")
	u.frame()
	u.click("plugin.pick:demo")
	u.click("plugin.processes")
	pending := processRequest(t, first, "processes", "")
	second := attachProcessClient(t, u, sshPrefix+"two")
	u.frame()
	if _, err := pending.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("old request was not cancelled: %v", err)
	}
	pending.Close()
	item := link.ProcessInfo{Info: pluginworker.Info{ID: "worker", Plugin: "demo", Kind: "terminal", PID: 789, State: "running", StartedAt: time.Now()}, CanStop: true}
	processReply(t, u, second, item)
	u.click("plugin.process.stop:worker")
	u.d.buttons["plugin.process.confirm:worker"].Click()
	third := attachProcessClient(t, u, sshPrefix+"three")
	u.frame()
	processReply(t, u, third, item)
	if u.m.processes.confirm != "" {
		t.Fatal("stale confirmation")
	}
	u.click("plugin.process.stop:worker")
	u.expect("确认停止")
	if u.m.processes.done != nil {
		t.Fatal("queued confirmation crossed hosts")
	}
	u.d.plugins[0].Enabled = false
	u.frame()
	item.ExitedAt, item.State = time.Now(), "exited"
	processReply(t, u, third, item)
	u.expect("已退出")
	u.d.plugins[0].Persistent = false
	u.frame()
	if u.m.processes != nil || u.m.section != "settings" {
		t.Fatal("stale process tab on legacy plugin")
	}
}

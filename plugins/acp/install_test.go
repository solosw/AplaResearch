package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/pluginworker"
	"aplaresearch/internal/rpc"
	"aplaresearch/internal/store"
)

// The opt-in native smoke test creates one real AppKit window with a local
// test peer. No installed user configuration or external model is used.
func TestNativeWindowWorker(t *testing.T) {
	bin := os.Getenv("ACP_TEST_WINDOW")
	if !nativeWindow || bin == "" {
		t.Skip("set ACP_TEST_WINDOW to a built macOS ACP binary")
	}
	data := t.TempDir()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agents, err := json.Marshal([]profile{{"Test", exe, []string{"-test.run=^TestChatPeer$", "--", filepath.Base(workspace)}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(data, configFile), agents, 0600); err != nil {
		t.Fatal(err)
	}
	launcher, err := rpc.Start(t.Context(), bin, data, filepath.Join(data, "plugin.log"), workspace, "window-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer launcher.Close()
	defer pluginworker.StopAll(t.Context(), data)
	if err = launcher.Call(t.Context(), "chat.open", params{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	launcher.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		items, err := pluginworker.List(data)
		if err != nil || len(items) != 1 || items[0].Owner != "window-owner" || items[0].Kind != "window" || !items[0].ExitedAt.IsZero() {
			t.Fatal(items, err)
		}
		if items[0].ChildPID > 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("window did not start the isolated test peer", items)
		case <-time.After(80 * time.Millisecond):
		}
	}
	if err = pluginworker.StopOwner(ctx, data, "window-owner"); err != nil {
		t.Fatal(err)
	}
	items, err := pluginworker.List(data)
	if err != nil || len(items) != 1 || items[0].State != "exited" || items[0].ExitedAt.IsZero() {
		t.Fatal(items, err)
	}
}

// Test a separately built package with the real installer and stripped RPC environment.
func TestPackage(t *testing.T) {
	if os.Getenv("ACP_TEST_PACKAGE") == "" {
		t.Skip("build plugin package first")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("ACP_TEST_PACKAGE")
	if path == "1" {
		path, err = os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Install(path); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("acp", true); err != nil {
		t.Fatal(err)
	}
	plugin, release, err := s.Acquire("acp")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if plugin.Sidebar == nil || !plugin.Sidebar.Folders || len(plugin.Sidebar.Buttons) != 1 || plugin.Sidebar.Buttons[0].ID != "chat" {
		t.Fatal(plugin.Sidebar)
	}
	workspace := filepath.Join(home, "work")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	call := func(method string, args any, out any) {
		t.Helper()
		if err := rpc.Call(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, method, args, out); err != nil {
			t.Fatal(err)
		}
	}
	var info struct {
		Workspace string
		Agents    []profile
	}
	call("chat.info", map[string]any{}, &info)
	if info.Workspace != workspace || len(info.Agents) < 2 {
		t.Fatal(info)
	}
	resident, err := rpc.Start(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "desktop-A")
	if err != nil {
		t.Fatal(err)
	}
	defer resident.Close()
	// Repeating a sidebar request must reuse the original source and panel.
	var first, draft, originalSource string
	for _, region := range []string{"right", "bottom", "tab", "right"} {
		method := "chat.open"
		args := params{Region: region}
		if region == "right" {
			method = "sidebar.activate"
			args = params{Kind: "button", ID: "chat", Folder: workspace}
		}
		called := false
		err := resident.Call(t.Context(), method, args, nil,
			func(_ context.Context, name string, raw json.RawMessage) (json.RawMessage, error) {
				var reg struct {
					ID, Region, Source string
					Open               bool
				}
				if called || name != "apla.layout.registerPage" || json.Unmarshal(raw, &reg) != nil || reg.Region != region || !reg.Open || reg.Source != source("acp-workbench-"+reg.ID, region) {
					return nil, errors.New("unexpected panel registration")
				}
				if region == "right" {
					if reg.ID != "chat-right" || first != "" && first != reg.Source {
						return nil, errors.New("recreated panel")
					}
					first = reg.Source
				} else {
					id := strings.TrimPrefix(reg.ID, "chat-")
					if !validThread(id) || len(reg.ID) > 64 || len("acp-workbench-"+reg.ID) > 64 {
						return nil, errors.New("bad panel id")
					}
					if region == "tab" {
						draft, originalSource = id, reg.Source
					}
				}
				called = true
				return json.RawMessage(`{"ok":true}`), nil
			})
		if err != nil || !called {
			t.Fatalf("%s: called=%t, err=%v", region, called, err)
		}
	}
	// Each panel owns a different agent, even across separate invocations.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := params{Window: "acp-workbench-chat-" + draft, Draft: draft, Instance: strings.Repeat("a", 32), Agent: profile{"Test", exe, []string{"-test.run=^TestChatPeer$", "--", "work"}}, Text: "first\n第一轮"}
	call("chat.save", p, nil)
	checkWorkers := func(n int) {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(plugin.DataPath, ".chat-*"))
		if err != nil || len(files) != n {
			t.Fatalf("want %d relay endpoints, got %d (%v)", n, len(files), err)
		}
	}
	unknown := p
	unknown.Agent.Name = "not configured"
	if err := rpc.Call(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "chat.send", unknown, nil); err == nil {
		t.Fatal("unknown agent accepted")
	}
	var alive bool
	call("chat.ping", p, &alive)
	if alive {
		t.Fatal("ping created a worker")
	}
	checkWorkers(0)
	refreshes := 0
	send := func(q params) {
		t.Helper()
		var sent struct {
			Thread   string
			Revision int
		}
		q.Refresh = true
		retitled := false
		err := resident.Call(t.Context(), "chat.send", q, &sent,
			func(_ context.Context, name string, raw json.RawMessage) (json.RawMessage, error) {
				if name == "apla.layout.updatePage" {
					var page struct{ ID, Title string }
					if json.Unmarshal(raw, &page) != nil || page.ID != "chat-"+draft || page.Title != "first 第一轮" {
						t.Errorf("incorrect first title %s", raw)
					}
					retitled = true
					return json.RawMessage(`{"ok":true}`), nil
				}
				if name != "apla.workspace.refreshItems" || string(raw) != "{}" {
					return nil, errors.New("invalid refresh")
				}
				refreshes++
				if refreshes == 2 {
					return nil, errors.New("older host")
				}
				return json.RawMessage(`{"ok":true}`), nil
			})
		if err != nil || retitled != (q.Revision == 0) || sent.Thread != draft || sent.Revision != q.Revision+1 || q.Thread != "" && sent.Thread != q.Thread {
			t.Fatal(sent, err)
		}
		p.Thread, p.Revision, p.Draft = sent.Thread, sent.Revision, ""
	}
	send(p)
	if refreshes != 1 {
		t.Fatal("no sidebar refresh")
	}
	defer call("chat.reset", p, nil)
	probe := p
	probe.After = 777
	call("chat.ping", probe, &alive)
	if !alive {
		t.Fatal("active worker did not respond to ping")
	}
	workers, err := pluginworker.List(plugin.DataPath)
	if err != nil || len(workers) < 1 || workers[0].State == "exited" || workers[0].Owner != "desktop-A" || workers[0].Kind != "acp" || workers[0].Workspace != workspace {
		t.Fatal(workers, err)
	}
	resident.Close()
	resident, err = rpc.Start(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "desktop-B")
	if err != nil {
		t.Fatal(err)
	}
	defer resident.Close()
	if err = resident.Call(t.Context(), "chat.ping", probe, &alive, nil); err != nil || !alive {
		t.Fatal("worker did not survive reconnection", err)
	}
	resumed, err := pluginworker.List(plugin.DataPath)
	if err != nil || len(resumed) < 1 || resumed[0].ID != workers[0].ID || resumed[0].PID != workers[0].PID || resumed[0].ChildPID <= 0 || resumed[0].Owner != "desktop-B" {
		t.Fatal(resumed, err)
	}
	expired, err := rpc.Start(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "desktop-A")
	if err != nil {
		t.Fatal(err)
	}
	defer expired.Close()
	for _, action := range []string{"chat.ping", "chat.reset"} {
		if err := expired.Call(t.Context(), action, p, nil, nil); err == nil {
			t.Fatal("former connection regained access", action)
		}
	}
	focused := false
	err = rpc.CallWithHost(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "sidebar.activate", params{Kind: "item", Folder: workspace, ID: draft}, nil, func(_ context.Context, name string, raw json.RawMessage) (json.RawMessage, error) {
		var reg struct {
			ID, Region, Source string
			Open               bool
		}
		focused = name == "apla.layout.registerPage" && json.Unmarshal(raw, &reg) == nil && reg.ID == "chat-"+draft && reg.Region == "tab" && reg.Open && reg.Source == originalSource
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil || !focused {
		t.Fatal("history did not focus mounted tab", err)
	}
	other := p
	other.Window = "acp-workbench-chat-bottom"
	other.Thread, other.Revision = "", 0
	other.Text = "cancel"
	var running struct {
		Thread   string
		Revision int
	}
	call("chat.send", other, &running)
	defer call("chat.reset", other, nil)
	// The second page has its own worker but must not acquire a turn while
	// the original worker is waiting on permission for this conversation.
	conflict := other
	conflict.Thread, conflict.Revision = running.Thread, running.Revision
	conflict.Instance = strings.Repeat("f", 32)
	err = rpc.Call(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "chat.send", conflict, nil)
	if err == nil || !strings.Contains(err.Error(), "正在回复") {
		t.Fatal("concurrent worker acquired turn", err)
	}
	checkWorkers(2)
	// Reuse the same window, instance and agent on a different workspace,
	// and on a second host with an identical absolute workspace path.
	for _, target := range []struct{ data, folder string }{
		{plugin.DataPath, filepath.Join(home, "second", "work")},
		{t.TempDir(), workspace},
	} {
		if err := os.MkdirAll(target.folder, 0700); err != nil {
			t.Fatal(err)
		}
		remote := func(method string, out any) {
			t.Helper()
			if err := rpc.Call(t.Context(), plugin.Executable, target.data, plugin.LogPath, target.folder, method, other, out); err != nil {
				t.Fatal(err)
			}
		}
		remote("chat.save", nil)
		remote("chat.send", nil)
		defer remote("chat.reset", nil)
		remote("chat.reset", nil)
		var stillRunning struct{ Busy bool }
		call("chat.poll", other, &stillRunning)
		if !stillRunning.Busy {
			t.Fatal("another workspace or host interrupted this worker")
		}
	}
	checkWorkers(2)
	duplicate := p
	duplicate.Instance = strings.Repeat("b", 32)
	call("chat.reset", duplicate, nil)
	checkWorkers(2)
	call("chat.reset", other, nil)
	checkWorkers(1)
	var interrupted struct {
		Messages []event
		Busy     bool
	}
	call("chat.read", conflict, &interrupted)
	if interrupted.Busy || len(interrupted.Messages) != 2 || interrupted.Messages[1].Kind != "notice" {
		t.Fatal("unsafe interrupted turn", interrupted)
	}
	deadline := time.Now().Add(8 * time.Second)
	var text string
	for time.Now().Before(deadline) {
		var r struct {
			Events     []event
			After      int
			Busy, Dead bool
		}
		p.Refresh = true
		notified := false
		err := rpc.CallWithHost(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, workspace, "chat.poll", p, &r, func(_ context.Context, name string, raw json.RawMessage) (json.RawMessage, error) {
			if name != "apla.workspace.refreshItems" || string(raw) != "{}" {
				return nil, errors.New("invalid final refresh")
			}
			notified = true
			return json.RawMessage(`{"ok":true}`), nil
		})
		p.Refresh = false
		if err != nil || notified == r.Busy {
			t.Fatal("expected refresh on final poll only", err, notified, r.Busy)
		}
		p.After = r.After
		for _, e := range r.Events {
			if e.Kind == "text" {
				text += e.Text
			}
			if e.Kind == "error" {
				t.Fatal(e.Text)
			}
		}
		if !r.Busy {
			if r.Dead || text != "你好" {
				t.Fatalf("unexpected reply %+v %q", r, text)
			}
			call("chat.reset", p, nil)
			checkWorkers(0)
			var record struct {
				Messages []event
				Revision int
				Agent    string
			}
			call("chat.read", p, &record)
			if record.Revision != 1 || record.Agent != "Test" || len(record.Messages) != 3 || record.Messages[2].Text != "你好" {
				t.Fatal(record)
			}
			p.After = 0
			p.Text = "继续测试"
			p.Instance = strings.Repeat("c", 32)
			send(p)
			defer call("chat.reset", p, nil)
			var notice bool
			for time.Now().Before(deadline) {
				var next struct {
					Events     []event
					After      int
					Busy, Dead bool
				}
				call("chat.poll", p, &next)
				p.After = next.After
				for _, e := range next.Events {
					if e.Kind == "error" {
						t.Fatal(e.Text)
					}
					if e.Kind == "notice" {
						notice = true
					}
				}
				if !next.Busy {
					break
				}
			}
			call("chat.reset", p, nil)
			checkWorkers(0)
			call("chat.read", p, &record)
			if !notice || refreshes != 2 || record.Revision != 2 || len(record.Messages) != 5 || record.Messages[3].Text != "继续测试" {
				t.Fatal(notice, refreshes, record)
			}
			return
		}
	}
	t.Fatal("no reply from worker")
}

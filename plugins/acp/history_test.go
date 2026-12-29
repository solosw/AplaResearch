package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConversationHistory(t *testing.T) {
	t.Chdir(t.TempDir())
	work, other := t.TempDir(), t.TempDir()
	p := params{Text: "初次提问\npassword=HIDDEN", Agent: profile{Name: "Demo", Command: "SECRET_CMD", Args: []string{"SECRET_ARG"}}}
	l, _, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	id := l.id
	p.Thread, p.Revision = id, 1
	if _, _, err := beginTurn(work, p); err == nil {
		t.Fatal("overlapping writer")
	}
	if _, err := readChat(other, id, 0); err == nil {
		t.Fatal("crossed workspace")
	}
	if _, err := readChat(work, "../../agents.json", 0); err == nil {
		t.Fatal("bad id")
	}
	if r, err := readChat(work, id, 0); err != nil || r.(map[string]any)["busy"] != true {
		t.Fatal(r, err)
	}
	for _, e := range []event{
		{Kind: "thought", Text: "PRIVATE"}, {Kind: "permission", Text: "AUTH", Options: []option{{ID: "YES"}}},
		{Kind: "tool", ID: "TOOL_ID", Text: "Read --key TOOL_KEY", Status: "pending"},
		{Kind: "tool", ID: "TOOL_ID", Status: "completed"},
		{Kind: "text", Text: "这是答复 "}, {Kind: "text", Text: "Authorization: Bearer XYZSECRET"},
		{Kind: "error", Text: "PRIVATE_ERROR"},
	} {
		if err := l.record(e); err != nil {
			t.Fatal(err)
		}
	}
	l.close()
	r, err := readChat(work, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	result := r.(map[string]any)
	events := result["messages"].([]event)
	if len(events) != 4 || events[0].Kind != "user" || events[1].Text != "读取文件" || events[1].Status != "completed" || !strings.HasPrefix(events[2].Text, "这是答复") || events[3].Kind != "notice" || result["busy"] != false {
		t.Fatal(events)
	}
	path := filepath.Join(historyDir(work), "history.db")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"HIDDEN", "SECRET_CMD", "SECRET_ARG", "PRIVATE", "AUTH", "YES", "TOOL_ID", "TOOL_KEY", "XYZSECRET"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("private data on disk", secret)
		}
	}
	if runtime.GOOS != "windows" {
		for _, file := range []string{historyDir(work), path} {
			fi, err := os.Stat(file)
			if err != nil || fi.Mode().Perm()&0077 != 0 {
				t.Fatal("unsafe permissions", file)
			}
		}
	}
	p.Text = "继续"
	l, resume, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resume.Context, "这是答复") || strings.Contains(resume.Context, "读取文件") || strings.Contains(resume.Context, "XYZSECRET") {
		t.Fatal(resume.Context)
	}
	l.close() // Simulate a worker exit before it could emit its terminal event.
	if _, _, err := beginTurn(work, p); err == nil {
		t.Fatal("stale document overwrote latest turn")
	}
	r, err = readChat(work, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	events = r.(map[string]any)["messages"].([]event)
	if !strings.Contains(events[len(events)-1].Text, "中断") {
		t.Fatal(events)
	}
}

func TestHistoryUsage(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	p := params{Text: "first", Agent: profile{Name: "Demo"}}
	log, _, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Thread, p.Revision = log.id, 1
	check := func(id, want string) {
		t.Helper()
		r, err := readChat(work, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		page := r.(map[string]any)
		if data, err := json.Marshal(page["usage"]); err != nil || string(data) != want {
			t.Fatalf("usage = %s, want %s (%v)", data, want, err)
		}
		for _, row := range page["messages"].([]event) {
			if row.Kind == "usage" || strings.Contains(row.Text, "HIDDEN") {
				t.Fatal("usage leaked into transcript", row)
			}
		}
	}
	record := func(e event) {
		t.Helper()
		if err := log.record(e); err != nil {
			t.Fatal(err)
		}
	}
	for i := int64(100); i >= 0; i-- {
		record(event{Kind: "usage", Used: i, Size: 200, Text: "HIDDEN", Detail: "HIDDEN"})
	}
	record(event{Kind: "usage", ParentID: "other", Used: 10, Size: 20})
	record(event{Kind: "usage", Used: -1, Size: 300})
	record(event{Kind: "usage", Used: 8})
	check(log.id, "null")
	done := event{Kind: "done", Text: "end_turn"}
	record(done)
	log.close()
	const zero = `{"size":200,"used":0}`
	check(log.id, zero)
	fork, err := changeChat(work, params{ID: log.id, Action: "fork"})
	if err != nil {
		t.Fatal(err)
	}
	check(fork["id"], "null")
	log, _, err = beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	record(done)
	log.close()
	check(p.Thread, zero)
	p.Revision++
	log, _, err = beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	record(event{Kind: "usage", Used: 12, Size: 300})
	record(event{Kind: "error"})
	log.close()
	check(p.Thread, `{"size":300,"used":12}`)
	check(fork["id"], "null")
	db, err := historyDB(work)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	late := contextUsage{used: 22, size: 300}
	late.save(db, p.Thread, log.revision)
	check(p.Thread, `{"size":300,"used":22}`)
	if _, err := changeChat(work, params{ID: p.Thread, Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	late.save(db, p.Thread, log.revision)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM chat_usage").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestUsageFailureDoesNotAbortTurn(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	log, _, err := beginTurn(work, params{Agent: profile{Name: "Demo"}, Text: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer log.close()
	if _, err := log.db.Exec("CREATE TRIGGER reject_usage BEFORE INSERT ON chat_usage BEGIN SELECT RAISE(FAIL, 'usage unavailable'); END"); err != nil {
		t.Fatal(err)
	}
	for _, e := range []event{{Kind: "usage", Used: 8, Size: 10}, {Kind: "text", Text: "ok"}, {Kind: "done", Text: "end_turn"}} {
		if err := log.record(e); err != nil {
			t.Fatal(err)
		}
	}
	r, err := readChat(work, log.id, 0)
	if err != nil {
		t.Fatal(err)
	}
	page := r.(map[string]any)
	if msgs := page["messages"].([]event); page["usage"] != nil || page["busy"] != false || len(msgs) != 2 || msgs[1].Text != "ok" {
		t.Fatal(page)
	}
}

func TestProgressHistory(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	p := params{Text: "开始", Agent: profile{Name: "Demo"}}
	l, _, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	record := func(events ...event) {
		t.Helper()
		for _, e := range events {
			if err := l.record(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan := planEntry{Content: "验证规划", Status: "completed", Priority: "high"}
	record(
		event{Kind: "text", Text: "准备"},
		event{Kind: "plan", Entries: []planEntry{{Content: "旧任务", Status: "pending"}}},
		event{Kind: "subagent", ID: "alpha", Text: "检查代码", Status: "in_progress", Detail: "第一段"},
		event{Kind: "subagent", ID: "beta", ParentID: "alpha", Text: "检查文档", Detail: "单独的会话"},
		event{Kind: "text", Text: "完成"},
		event{Kind: "plan", Entries: []planEntry{plan}},
		event{Kind: "subagent", ID: "alpha", Detail: "第二段"},
		event{Kind: "subagent", ID: "alpha", Status: "completed"},
		event{Kind: "done", Text: "end_turn"},
	)
	p.Thread, p.Revision, p.Text = l.id, 1, "继续"
	l.close()
	var resume *agentResume
	l, resume, err = beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	if strings.Contains(resume.Context, "第一段") || strings.Contains(resume.Context, plan.Content) {
		t.Fatal("progress leaked into the prompt", resume.Context)
	}
	record(
		event{Kind: "plan", Entries: []planEntry{{Content: "临时计划"}}},
		event{Kind: "plan"},
		event{Kind: "subagent", ID: "alpha", Detail: "新的一轮"},
		event{Kind: "done", Text: "end_turn"},
	)
	r, err := readChat(work, p.Thread, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows := r.(map[string]any)["messages"].([]event)
	if len(rows) != 8 || rows[1].Text != "准备" || rows[2].Kind != "plan" || len(rows[2].Entries) != 1 || rows[2].Entries[0] != plan || rows[5].Text != "完成" {
		t.Fatal(rows)
	}
	if a := rows[3]; a.Kind != "subagent" || a.ID != "alpha" || a.Text != "检查代码" || a.Status != "completed" || a.Detail != "第一段第二段" {
		t.Fatal(a)
	}
	if rows[4].ID != "beta" || rows[4].ParentID != "alpha" || rows[4].Detail != "单独的会话" || rows[7].ID != "alpha" || rows[7].Detail != "新的一轮" || rows[7].Status != "" {
		t.Fatal(rows)
	}
}

func TestProgressHistoryBoundsAndRedaction(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	l, _, err := beginTurn(work, params{Text: "开始", Agent: profile{Name: "Demo"}})
	if err != nil {
		t.Fatal(err)
	}
	entries := []planEntry{{Content: "token=HIDDEN", Status: "secret=HIDDEN", Priority: "密码：HIDDEN"}}
	for range 100 {
		entries = append(entries, planEntry{Content: strings.Repeat("中", 500)})
	}
	for _, e := range []event{
		{Kind: "plan", Entries: entries, Detail: "HIDDEN"},
		{Kind: "subagent", ID: "token=HIDDEN", ParentID: "password=HIDDEN", Text: "password=HIDDEN", Status: "secret=HIDDEN", Detail: "api_"},
		{Kind: "subagent", ID: "token=HIDDEN", Detail: "key=HIDDEN"},
		{Kind: "subagent", ID: "child", Detail: strings.Repeat("长", 5000)},
		{Kind: "subagent", ID: "child", Detail: "x"},
		{Kind: "subagent", ID: "child", Status: "completed"},
		{Kind: "subagent", ID: "password=HIDDEN", Detail: "另一条记录"},
		{Kind: "tool", ID: "child", Text: "read", Detail: "HIDDEN"},
		{Kind: "thought", Detail: "HIDDEN"},
		{Kind: "done", Text: "end_turn"},
	} {
		if err := l.record(e); err != nil {
			t.Fatal(err)
		}
	}
	l.close()
	if entries[0].Content != "token=HIDDEN" {
		t.Fatal("mutated live plan")
	}
	r, err := readChat(work, l.id, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows := r.(map[string]any)["messages"].([]event)
	if len(rows) != 6 || rows[2].ID == rows[4].ID || rows[2].ParentID != rows[4].ID || len(rows[1].Entries) == 0 || len(rows[1].Entries) >= len(entries) || eventSize(rows[1]) > 20<<10 || rows[2].Detail != "[已隐藏凭据]" {
		t.Fatal("unexpected archived progress")
	}
	if child := rows[3]; len(child.Detail) > 8<<10 || strings.Contains(child.Detail, "�") || !strings.HasSuffix(child.Detail, "…") || child.Status != "completed" {
		t.Fatal("subagent limit lost status or damaged UTF-8")
	}
	raw, err := os.ReadFile(filepath.Join(historyDir(work), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("HIDDEN")) {
		t.Fatal("private progress data on disk")
	}
}

func TestHistoryPagingAndSidebar(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	t.Setenv("APLA_WORKSPACE", work)
	var ids []string
	for i := 0; i < 24; i++ {
		l, _, err := beginTurn(work, params{Agent: profile{Name: "Demo"}, Text: fmt.Sprintf("会话 %02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, l.id)
		if i == 23 {
			for j := 0; j < 10; j++ {
				if err := l.record(event{Kind: "text", Text: strings.Repeat("中", 30000)}); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := l.record(event{Kind: "done", Text: "end_turn"}); err != nil {
			t.Fatal(err)
		}
		l.close()
	}
	offset := int64(0)
	size := 0
	for {
		r, err := readChat(work, ids[23], offset)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(r)
		if len(b) > 800<<10 {
			t.Fatal("page too large")
		}
		result := r.(map[string]any)
		for _, e := range result["messages"].([]event) {
			if e.Kind == "text" {
				size += len(e.Text)
			}
		}
		offset = result["before"].(int64)
		if offset == 0 {
			break
		}
	}
	if size != 900000 {
		t.Fatal(size)
	}
	list, err := listChats(work, 20, 20, false)
	if err != nil || len(list) != 4 || list[3].ID != ids[0] {
		t.Fatal(list, err)
	}
	call := func(method string, p params) string {
		t.Helper()
		msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 2, "method": method, "params": p})
		var out bytes.Buffer
		if err := serve(strings.NewReader(string(msg)+"\n"+`{"jsonrpc":"2.0","id":"open-page","result":{"ok":true}}`), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	out := call("sidebar.items", params{Folder: work})
	var res struct {
		Result struct{ Items []struct{ ID, Title string } }
	}
	json.NewDecoder(strings.NewReader(out)).Decode(&res)
	items := res.Result.Items
	if len(items) != 12 || items[0].ID != "new" || items[1].ID != ids[23] || items[11].ID != "history" {
		t.Fatal(items)
	}
	for _, id := range []string{"new", ids[20], "history"} {
		out := call("sidebar.activate", params{Folder: work, Kind: "item", ID: id})
		var req struct {
			Params struct {
				ID, Source, Region string
				Open               bool
			}
		}
		if json.NewDecoder(strings.NewReader(out)).Decode(&req) != nil || !validThread(strings.TrimPrefix(req.Params.ID, "chat-")) || !req.Params.Open || req.Params.Region != "right" || req.Params.Source != source("acp-workbench-"+req.Params.ID, "right") || validThread(id) && req.Params.ID != "chat-"+id {
			t.Fatal("invalid activation", id)
		}
	}
	if strings.Contains(call("sidebar.activate", params{Folder: t.TempDir(), Kind: "item", ID: ids[0]}), "registerPage") {
		t.Fatal("foreign workspace selected")
	}
	action := params{Kind: "item", Folder: work, ID: ids[0], Action: "pin", Value: "ignored"}
	if out := call("sidebar.activate", action); !strings.Contains(out, "已置顶") || strings.Contains(out, "apla.layout") {
		t.Fatal(out)
	}
	var menu struct {
		Result struct {
			Items []struct {
				ID, Title, TitleEn, DoubleClick, Menu, Placement string
				UpdatedAt                                        int64
				Pinned                                           bool
				Actions                                          []struct{ ID, Title, TitleEn, Input, Confirm, ConfirmEn, Icon, InlineIcon, Copy, Style string }
			}
		}
	}
	if err := json.NewDecoder(strings.NewReader(call("sidebar.items", params{Folder: work}))).Decode(&menu); err != nil {
		t.Fatal(err)
	}
	row := menu.Result.Items[1]
	if row.ID != ids[0] || row.Title != "会话 00" || !row.Pinned || row.UpdatedAt <= 0 || row.DoubleClick != "rename" || row.Menu != "custom" || len(row.Actions) != 7 ||
		row.Actions[0].ID != "rename" || row.Actions[0].Input != row.Title || row.Actions[1].ID != "unpin" || row.Actions[1].InlineIcon != "bookmark" ||
		row.Actions[2].ID != "fork" || row.Actions[3].ID != "archive" || row.Actions[4].Copy != "id" || row.Actions[5].Copy != "title" ||
		row.Actions[6].Style != "danger" || !strings.Contains(row.Actions[6].Confirm, row.Title) || !strings.Contains(row.Actions[6].ConfirmEn, row.Title) ||
		menu.Result.Items[0].Placement != "workspaceMenu" || menu.Result.Items[0].TitleEn != "New chat" || menu.Result.Items[11].TitleEn != "More chats…" ||
		len(menu.Result.Items[0].Actions) != 0 || len(menu.Result.Items[11].Actions) != 0 {
		t.Fatal(row)
	}
	action.Action = "unpin"
	if out := call("chat.action", action); !strings.Contains(out, "已取消置顶") || !strings.Contains(out, "apla.workspace.refreshItems") {
		t.Fatal(out)
	}
	if list, err := listChats(work, 0, 1, false); err != nil || list[0].ID != ids[23] {
		t.Fatal(list, err)
	}
	action.Action, action.Value = "rename", "更新标题"
	if out := call("sidebar.activate", action); !strings.Contains(out, "apla.layout.updatePage") || !strings.Contains(out, "chat-"+ids[0]) || !strings.Contains(out, "更新标题") || !strings.Contains(out, "已重命名") {
		t.Fatal(out)
	}
	action.Action = "delete"
	foreign := action
	foreign.Folder = t.TempDir()
	for _, method := range []string{"chat.action", "sidebar.activate"} {
		if out := call(method, foreign); !strings.Contains(out, "工作区不匹配") || strings.Contains(out, "unregister") {
			t.Fatal(out)
		}
	}
	if out := call("sidebar.activate", action); !strings.Contains(out, "apla.layout.unregister") || !strings.Contains(out, "chat-"+ids[0]) || !strings.Contains(out, "已删除") {
		t.Fatal(out)
	}
}

func TestHistoryForkIsolation(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	p := params{Agent: profile{Name: "Demo"}, Text: "原始问题"}
	log, _, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	fork := params{ID: log.id, Action: "fork"}
	if _, err = changeChat(work, fork); err == nil {
		t.Fatal("branched mid-turn")
	}
	if _, err = log.db.Exec("UPDATE chats SET session='original' WHERE id=?", log.id); err != nil {
		t.Fatal(err)
	}
	snap, err := beginChanges(work, log.id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = snap.finish(); err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	result, err := changeChat(work, fork)
	if err != nil {
		t.Fatal(err)
	}
	p.Thread, p.Revision, p.Text = result["id"], 1, "分支问题"
	if !validThread(p.Thread) || p.Thread == log.id {
		t.Fatal(result)
	}
	if _, err = readChanges(work, p); err == nil || !strings.Contains(err.Error(), "没有文件快照") {
		t.Fatal(err)
	}
	if _, err = readChanges(work, params{Thread: log.id}); err != nil {
		t.Fatal(err)
	}
	branch, resume, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	defer branch.close()
	if resume.SessionID != "" || !strings.Contains(resume.Context, "原始问题") {
		t.Fatal(resume)
	}
	p.Thread = log.id
	original, resume, err := beginTurn(work, p)
	if err != nil {
		t.Fatal(err)
	}
	defer original.close()
	if resume.SessionID != "original" || strings.Contains(resume.Context, "分支问题") {
		t.Fatal(resume)
	}
}

func TestHistoryActionsDuringTurns(t *testing.T) {
	t.Chdir(t.TempDir())
	work, other := t.TempDir(), t.TempDir()
	id, err := reservePage(work, "bottom", false)
	if err != nil {
		t.Fatal(err)
	}
	first := params{Draft: id, Agent: profile{Name: "Demo"}, Text: "测试"}
	if _, _, err := beginTurn(other, first); err == nil {
		t.Fatal("draft crossed workspace")
	}
	log, _, err := beginTurn(work, first)
	if err != nil {
		t.Fatal(err)
	}
	if log.id != id {
		t.Fatal(log.id)
	}
	deleteItem := params{ID: id, Action: "delete"}
	if _, err := changeChat(work, deleteItem); err == nil || !strings.Contains(err.Error(), "正在回复") {
		t.Fatal(err)
	}
	// Independent connections serialize short mutations without blocking an agent turn.
	errs := make(chan error, 3)
	for _, action := range []string{"pin", "rename"} {
		go func() {
			_, err := changeChat(work, params{ID: id, Action: action, Value: "  新标题  "})
			errs <- err
		}()
	}
	go func() { errs <- log.record(event{Kind: "tool", ID: "1", Text: "Read"}) }()
	for range 3 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	for _, bad := range []params{{ID: id, Action: "rename"}, {ID: id, Action: "rename", Value: "一\n二"}, {ID: id, Action: "rename", Value: strings.Repeat("名", 49)}, {ID: id, Action: "rename", Value: "token=not-a-real-secret"}, {ID: id, Action: "other"}, {ID: "new", Action: "delete"}, {ID: "../agents.json", Action: "pin"}} {
		if _, err := changeChat(work, bad); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := changeChat(other, deleteItem); err == nil {
		t.Fatal("delete crossed workspace")
	}
	if _, _, err := beginTurn(work, first); err == nil {
		t.Fatal("duplicate first send")
	}
	next := params{Thread: id, Revision: 1, Agent: first.Agent, Text: "继续"}
	log, _, err = beginTurn(work, next)
	if err != nil {
		t.Fatal(err)
	}
	if err = log.record(event{Kind: "done", Text: "end_turn"}); err != nil {
		t.Fatal(err)
	}
	log.close()
	state, err := chatState(work, id)
	if err != nil || state.Title != "新标题" || state.Region != "bottom" {
		t.Fatal(state, err)
	}
	if rows, err := listChats(work, 0, 20, false); err != nil || len(rows) != 1 || rows[0].Title != "新标题" || !rows[0].Pinned {
		t.Fatal(rows, err)
	}
	if _, err := changeChat(work, deleteItem); err != nil {
		t.Fatal(err)
	}
	next.Revision = 2
	for _, stale := range []params{first, next} {
		if _, _, err := beginTurn(work, stale); err == nil {
			t.Fatal("revived deleted chat")
		}
	}
	if _, err := changeChat(work, params{ID: id, Action: "pin"}); err == nil {
		t.Fatal("pinned deleted chat")
	}
	if _, err := chatState(work, id); err == nil {
		t.Fatal("page not deleted")
	}
	if _, err := readChat(work, id, 0); err == nil {
		t.Fatal("chat not deleted")
	}
	db, err := historyDB(work)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM messages WHERE chat=?", id).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/nativevue"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// Mirror the plugin's component assembly, without building or running its executable.
func acpVueSource(t *testing.T, settings bool) string {
	t.Helper()
	dir := filepath.Join("..", "plugins", "acp")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Skip("ACP plugin sources not present")
	} else if err != nil {
		t.Fatal(err)
	}
	join := func(names ...string) string {
		t.Helper()
		parts := make([]string, len(names))
		for i, name := range names {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			parts[i] = string(data)
		}
		return strings.Join(parts, "\n")
	}
	if settings {
		css, _ := json.Marshal(join("settings.css"))
		return fmt.Sprintf("const language = %q, css = %s\n", "zh", css) + join("agent_removal.js", "settings.js")
	}
	css, _ := json.Marshal(join("chat.css", "attachments.css", "transcript.css"))
	return fmt.Sprintf("const windowID = %q, region = %q, css = %s\n", "acp-workbench-native", "right", css) +
		join("markdown/markdown.min.js", "attachments.js", "transcript.js", "editing.js", "agent_removal.js", "page.js", "tool_groups.js")
}

type acpVueRequest struct {
	Window, Instance, Folder, Text, Thread, Region string
	After                                          int
	Agent                                          struct {
		Name, Command string
		Args          []string
	}
}

// Only the bridge replies are simulated. All edits go through Vue's event handlers.
func acpVueRPC(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
	var p acpVueRequest
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	switch method {
	case "chat.info":
		return json.RawMessage(`{"workspace":"/work","preferred":"Local","agents":[{"name":"Local","command":"local-agent","args":["--acp"]}]}`), nil
	case "chat.state", "chat.extensions", "chat.gateway", "chat.changes":
		return json.RawMessage("{}"), nil
	case "chat.ping", "chat.reset":
		return json.RawMessage("true"), nil
	case "chat.connect":
		if p.Agent.Name == "Local" {
			return json.RawMessage(`{"after":0}`), nil
		}
	case "chat.poll":
		switch {
		case p.After == 0:
			return json.RawMessage(`{"events":[{"kind":"ready","text":"Local"}],"after":1,"busy":false}`), nil
		case p.After == 1 && p.Thread == "0123456789abcdef0123456789abcdef":
			return json.RawMessage(`{"events":[{"kind":"text","text":"模拟回复"},{"kind":"done","text":"end_turn"}],"after":3,"busy":false}`), nil
		default:
			return json.Marshal(map[string]any{"events": []any{}, "after": p.After, "busy": false})
		}
	case "chat.send":
		if p.Window == "acp-workbench-native" && len(p.Instance) == 32 && p.Folder == "/work" &&
			p.Agent.Name == "Local" && p.After == 1 && p.Text == "你好，原生 Vue" {
			return json.RawMessage(`{"thread":"0123456789abcdef0123456789abcdef","after":1,"revision":1}`), nil
		}
	case "chat.save":
		if p.Folder == "/work" && p.Agent.Name == "测试助手" && p.Agent.Command == "test-agent" &&
			slices.Equal(p.Agent.Args, []string{"--acp", "--example"}) {
			return json.RawMessage(`{"agents":[{"name":"Local","command":"local-agent"},{"name":"测试助手","command":"test-agent","args":["--acp","--example"]}]}`), nil
		}
	}
	return nil, fmt.Errorf("unexpected %s request: %s", method, raw)
}

type acpVuePanel struct {
	*nativevue.Engine
	wake   chan struct{}
	opened chan string
}

func acpVueMount(t *testing.T, settings bool) *acpVuePanel {
	t.Helper()
	return acpVueMountWithRPC(t, settings, acpVueRPC)
}

func acpVueMountWithRPC(t *testing.T, settings bool, rpc func(context.Context, string, json.RawMessage) (json.RawMessage, error)) *acpVuePanel {
	t.Helper()
	source := acpVueSource(t, settings)
	methods := []string{"chat.info", "chat.save", "chat.deleteAgents"}
	if !settings {
		methods = append(methods, "chat.state", "chat.gateway", "chat.extensions", "chat.changes", "chat.connect", "chat.send", "chat.poll", "chat.ping", "chat.reset", "chat.open")
	}
	opened := make(chan string, 1)
	page, err := vuepage.OpenNative(source, methods, func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == "chat.open" {
			var req acpVueRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			select {
			case opened <- req.Region:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return json.RawMessage("true"), nil
		}
		return rpc(ctx, method, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(page.Close)
	wake := make(chan struct{}, 1)
	engine := nativevue.Start(t.Context(), page, source, func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	t.Cleanup(engine.Close)
	return &acpVuePanel{engine, wake, opened}
}

func acpVueFind(n *nativevue.Node, attr, value string) *nativevue.Node {
	if n.Attr[attr] == value {
		return n
	}
	for _, child := range n.Children {
		if found := acpVueFind(child, attr, value); found != nil {
			return found
		}
	}
	return nil
}

func acpVueText(n *nativevue.Node) string {
	var b strings.Builder
	b.WriteString(n.Text)
	for _, c := range n.Children {
		b.WriteString(acpVueText(c))
	}
	return b.String()
}

func (p *acpVuePanel) acpVueWait(t *testing.T, desc string, ready func(*nativevue.Node) bool) {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	var root *nativevue.Node
	for {
		if frame := p.Frame(); frame != nil {
			if frame.Err != nil {
				t.Fatalf("%s: %v", desc, frame.Err)
			}
			root = frame.Tree
			if ready(root) {
				return
			}
		}
		select {
		case <-p.wake:
		case <-deadline.C:
			if root == nil {
				t.Fatalf("%s: no Vue frame", desc)
			}
			t.Fatalf("%s: timed out, rendered text: %.1000s", desc, acpVueText(root))
		}
	}
}

func (p *acpVuePanel) acpVueEvent(t *testing.T, attr, value, kind, text string) {
	t.Helper()
	var target *nativevue.Node
	p.acpVueWait(t, kind+" "+value, func(root *nativevue.Node) bool {
		target = acpVueFind(root, attr, value)
		if target == nil {
			return false
		}
		_, disabled := target.Attr["disabled"]
		return !disabled && target.Events[kind]
	})
	p.Send(nativevue.Event{ID: target.ID, Type: kind, Value: text})
}

func TestNativeVueACPChat(t *testing.T) {
	p := acpVueMount(t, false)
	p.acpVueWait(t, "chat.connect", func(root *nativevue.Node) bool { return strings.Contains(acpVueText(root), "已连接 Local") })
	p.acpVueEvent(t, "aria-label", "消息", "input", "你好，原生 Vue")
	p.acpVueEvent(t, "title", "发送 · Enter", "click", "")
	p.acpVueWait(t, "chat.send and chat.poll", func(root *nativevue.Node) bool {
		input := acpVueFind(root, "aria-label", "消息")
		text := acpVueText(root)
		return input != nil && input.Attr["value"] == "" && strings.Contains(text, "你好，原生 Vue") && strings.Contains(text, "模拟回复")
	})
}

func TestNativeVueACPDisclosures(t *testing.T) {
	p := acpVueMountWithRPC(t, false, func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		var req acpVueRequest
		if method == "chat.poll" && json.Unmarshal(raw, &req) == nil && req.After == 1 && req.Thread != "" {
			return json.RawMessage(`{"events":[
				{"kind":"tool","id":"1","status":"completed","text":"读取文件","detail":"读取成功"},
				{"kind":"thought","text":"核对数据"},
				{"kind":"tool","id":"2","status":"completed","text":"检查配置"},
				{"kind":"subagent","id":"a","status":"in_progress","text":"代码检查","detail":"找到"},
				{"kind":"subagent","id":"a","status":"completed","detail":"问题"},
				{"kind":"tool","id":"3","status":"failed","text":"执行测试","detail":"缺少依赖"},
				{"kind":"text","text":"检查结束\n\n<details>\n<summary>补充说明</summary>\n\n检查结果\n\n</details>"},{"kind":"done","text":"end_turn"}],"after":9,"busy":false}`), nil
		}
		return acpVueRPC(ctx, method, raw)
	})
	p.Resize(image.Pt(800, 600))
	p.acpVueWait(t, "ready", func(n *nativevue.Node) bool { return strings.Contains(acpVueText(n), "已连接 Local") })
	p.acpVueEvent(t, "aria-label", "消息", "input", "你好，原生 Vue")
	p.acpVueEvent(t, "title", "发送 · Enter", "click", "")
	ui := nativePluginTest{Engine: p.Engine, t: t, wake: p.wake, theme: material.NewTheme()}
	ui.text("检查结束")
	for _, label := range []string{"已完成 2 个工具步骤", "执行测试", "代码检查"} {
		if n := ui.node("button", "aria-label", label); n.Attr["aria-expanded"] != "false" {
			t.Fatalf("%s not collapsed", label)
		}
	}
	if text := acpVueText(p.Frame().Tree); strings.Contains(text, "读取文件") || strings.Contains(text, "读取成功") || strings.Contains(text, "找到问题") || strings.Contains(text, "缺少依赖") {
		t.Fatalf("leaked collapsed details: %s", text)
	}
	toggle := func(name, detail string) {
		t.Helper()
		ui.click(ui.node("button", "aria-label", name))
		ui.text(detail)
		ui.click(ui.node("button", "aria-label", name))
		p.acpVueWait(t, "close "+name, func(n *nativevue.Node) bool { return !strings.Contains(acpVueText(n), detail) })
	}
	toggle("补充说明", "检查结果")
	toggle("代码检查", "找到问题")
	toggle("执行测试", "缺少依赖")
	ui.click(ui.node("button", "aria-label", "已完成 2 个工具步骤"))
	toggle("读取文件", "读取成功")
	toggle("思考过程", "核对数据")
	ui.click(ui.node("button", "aria-label", "已完成 2 个工具步骤"))
	p.acpVueWait(t, "collapse tools", func(n *nativevue.Node) bool {
		return acpVueFind(n, "aria-label", "已完成 2 个工具步骤").Attr["aria-expanded"] == "false" && acpVueFind(n, "aria-label", "读取文件") == nil
	})
}

func TestNativeVueACPLayout(t *testing.T) {
	p := acpVueMount(t, false)
	p.acpVueWait(t, "chat.connect", func(root *nativevue.Node) bool { return strings.Contains(acpVueText(root), "已连接 Local") })
	for _, width := range []int{340, 560} {
		var view nativevue.View
		var router input.Router
		size := image.Pt(width, 640)
		p.Resize(size)
		p.acpVueEvent(t, "aria-label", "消息", "input", fmt.Sprint(width))
		p.acpVueWait(t, "draft", func(root *nativevue.Node) bool {
			return acpVueFind(root, "aria-label", "消息").Attr["value"] == fmt.Sprint(width)
		})
		g := layout.Context{Ops: new(op.Ops), Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		view.Layout(g, material.NewTheme(), p.Frame().Tree, nil)
		router.Frame(g.Ops)
		labels := map[string]image.Rectangle{}
		for _, n := range router.AppendSemantics(nil) {
			if n.Desc.Class == semantic.Button || n.Desc.Class == semantic.Editor {
				labels[n.Desc.Label] = n.Desc.Bounds.Intersect(image.Rectangle{Max: size})
			}
		}
		if labels["消息"].Dy() > 100 {
			t.Fatal("editor is not clipped", labels["消息"])
		}
		for _, want := range []string{"消息", "发送 · Enter", "工具与扩展"} {
			if labels[want].Empty() {
				t.Errorf("%s inaccessible at %d", want, width)
			}
		}
	}
}

func TestNativeVueACPPlacement(t *testing.T) {
	p := acpVueMount(t, false)
	p.acpVueWait(t, "connected", func(n *nativevue.Node) bool { return strings.Contains(acpVueText(n), "已连接 Local") })
	ui := nativePluginTest{Engine: p.Engine, t: t, wake: p.wake, theme: material.NewTheme()}
	ui.click(ui.node("button", "aria-label", "打开独立对话的位置"))
	ui.click(ui.text("在底部新建对话"))
	select {
	case target := <-p.opened:
		if target != "bottom" {
			t.Fatal(target)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("chat.open not called")
	}
	p.acpVueWait(t, "placement closed", func(n *nativevue.Node) bool { return !strings.Contains(acpVueText(n), "在底部新建对话") })
}

func TestNativeVueACPGateway(t *testing.T) {
	p := acpVueMount(t, false)
	p.acpVueWait(t, "connected", func(n *nativevue.Node) bool { return strings.Contains(acpVueText(n), "已连接 Local") })
	ui := nativePluginTest{Engine: p.Engine, t: t, wake: p.wake, theme: material.NewTheme()}
	ui.click(ui.node("button", "title", "工具与扩展"))
	ui.click(ui.node("button", "class", "gateway-link"))
	ui.node("input", "name", "providerName")
	ui.click(ui.node("button", "title", "关闭模型网关"))
	p.acpVueWait(t, "gateway closed", func(n *nativevue.Node) bool { return acpVueFind(n, "title", "关闭模型网关") == nil })
}

func TestNativeVueACPSettings(t *testing.T) {
	p := acpVueMount(t, true)
	p.acpVueWait(t, "chat.info", func(root *nativevue.Node) bool {
		name := acpVueFind(root, "name", "name")
		return name != nil && name.Attr["value"] == "Local"
	})
	p.acpVueEvent(t, "class", "add", "click", "")
	p.acpVueWait(t, "new profile", func(root *nativevue.Node) bool {
		name := acpVueFind(root, "name", "name")
		return name != nil && name.Attr["value"] == "" && acpVueFind(root, "aria-current", "true") == nil
	})
	p.acpVueEvent(t, "name", "name", "input", "测试助手")
	p.acpVueEvent(t, "name", "command", "input", "test-agent")
	p.acpVueEvent(t, "name", "args", "input", "--acp\n--example")
	p.acpVueEvent(t, "class", "primary", "click", "")
	p.acpVueWait(t, "chat.save", func(root *nativevue.Node) bool {
		profile := acpVueFind(root, "aria-current", "true")
		status := acpVueFind(root, "role", "status")
		return profile != nil && strings.Contains(acpVueText(profile), "测试助手") && status != nil && acpVueText(status) == "已保存"
	})
}

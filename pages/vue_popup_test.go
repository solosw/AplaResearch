package pages

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/nativevue"
	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestNativeVueACPPanelPopups(t *testing.T) {
	for _, size := range []image.Point{image.Pt(340, 600), image.Pt(800, 230), image.Pt(560, 600)} {
		t.Run(size.String(), func(t *testing.T) {
			source := acpVueSource(t, false)
			methods := []string{"chat.info", "chat.state", "chat.gateway", "chat.extensions", "chat.changes", "chat.connect", "chat.send", "chat.poll", "chat.ping", "chat.reset", "chat.history", "chat.permission", "chat.configure"}
			answers := make(chan string, 1)
			config := make(chan string, 1)
			page, err := vuepage.OpenNative(source, methods, func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
				var p acpVueRequest
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				switch method {
				case "chat.configure":
					var choice struct{ ID, Value string }
					if err := json.Unmarshal(raw, &choice); err != nil {
						return nil, err
					}
					config <- choice.ID + "=" + choice.Value
					return json.RawMessage("true"), nil
				case "chat.history":
					return json.RawMessage(`[{"title":"旧消息","agent":"Local","id":"0123456789abcdef0123456789abcdef","updated":0}]`), nil
				case "chat.poll":
					if p.After == 0 {
						var options []map[string]string
						for i := 1; i <= 24; i++ {
							v := strconv.Itoa(i)
							options = append(options, map[string]string{"value": v, "name": "模型 " + v})
						}
						model := map[string]any{"id": "model", "name": "模型选择", "category": "model", "currentValue": "1", "options": options}
						return json.Marshal(map[string]any{"after": 1, "events": []any{
							map[string]any{"kind": "ready", "text": "Local"},
							map[string]any{"kind": "config", "config": []any{model}},
						}})
					}
					if p.After == 1 && p.Thread != "" {
						return json.RawMessage(`{"events":[{"kind":"permission","id":"q","text":"查看当前工作区","detail":"list","options":[{"id":"allow","name":"仅本次允许","kind":"allow_once"},{"id":"reject","name":"拒绝","kind":"reject_once"}]}],"after":2,"busy":true}`), nil
					}
					if p.After == 2 && p.Thread != "" {
						// Permission waits for a human even across repeated polls.
						return json.RawMessage(`{"events":[],"after":2,"busy":true}`), nil
					}
				case "chat.permission":
					answers <- p.Text
					return json.RawMessage("true"), nil
				}
				return acpVueRPC(ctx, method, raw)
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(page.Close)
			ui := nativePluginTest{t: t, wake: make(chan struct{}, 1), theme: material.NewTheme()}
			ui.Engine = nativevue.Start(t.Context(), page, source, func() {
				select {
				case ui.wake <- struct{}{}:
				default:
				}
			})
			t.Cleanup(ui.Close)
			ui.Resize(size)
			panel := acpVuePanel{Engine: ui.Engine, wake: ui.wake}
			panel.acpVueWait(t, "connected", func(root *nativevue.Node) bool { return strings.Contains(acpVueText(root), "已连接 Local") })
			_, click := popupControls(t, &ui, size)
			click("模型 1，会话设置")
			click("模型选择")
			click("模型 2")
			click("确认")
			select {
			case got := <-config:
				if got != "model=2" {
					t.Fatal(got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("model selection not submitted")
			}
			panel.acpVueWait(t, "configuration finished", func(root *nativevue.Node) bool {
				model := acpVueFind(root, "class", "model")
				if model == nil {
					return false
				}
				_, disabled := model.Attr["disabled"]
				return !disabled && acpVueFind(root, "class", "menu card session-options choosing") == nil
			})
			click("工具与扩展")
			click("模型网关")
			click("模型用途")
			ui.node("select", "name", "chat")
			click("取消")
			click("工具与扩展")
			click("提示词、命令与 MCP")
			click("MCP")
			ui.text("添加服务")
			click("关闭扩展")
			if size.X <= 340 {
				click("对话操作")
			}
			click("Agent 设置")
			click("关闭设置")
			if size.X <= 340 {
				click("对话操作")
			}
			click("对话历史")
			ui.node("button", "title", "关闭历史")
			click("对话操作")
			click("重命名")
			ui.node("input", "aria-label", "对话标题")
			click("取消")
			ui.node("button", "class", "icon-btn record-more")
			click("关闭历史")
			panel.acpVueEvent(t, "aria-label", "消息", "input", "你好，原生 Vue")
			ui.node("button", "title", "发送 · Enter")
			click("发送 · Enter")
			ui.text("list")
			click("操作详情")
			panel.acpVueWait(t, "collapsed", func(root *nativevue.Node) bool { return !strings.Contains(acpVueText(root), "list") })
			click("仅本次允许")
			ui.node("button", "class", "primary")
			click("确认")
			select {
			case got := <-answers:
				if got != "allow" {
					t.Fatal(got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("missing permission")
			}
		})
	}
}

func popupControls(t *testing.T, ui *nativePluginTest, size image.Point) (func() map[string]image.Rectangle, func(string)) {
	draw := func() map[string]image.Rectangle {
		f := ui.Frame()
		if f.Err != nil {
			t.Fatal("native render failed")
		}
		ui.ops.Reset()
		g := layout.Context{Ops: &ui.ops, Source: ui.router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
		ui.view.Layout(g, ui.theme, f.Tree, func(e nativevue.Event) { ui.Send(e) })
		ui.router.Frame(&ui.ops)
		labels := map[string]image.Rectangle{}
		for _, s := range ui.router.AppendSemantics(nil) {
			if s.Desc.Class == semantic.Button || s.Desc.Class == semantic.Editor || s.Desc.Class == semantic.CheckBox {
				labels[s.Desc.Label] = s.Desc.Bounds
			}
		}
		return labels
	}
	click := func(label string) {
		t.Helper()
		deadline := time.After(4 * time.Second)
		for {
			labels := draw()
			box := labels[label]
			if !box.Empty() && box.In(image.Rectangle{Max: size}) {
				pos := box.Min.Add(box.Max).Div(2)
				at := f32.Pt(float32(pos.X), float32(pos.Y))
				ui.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Position: at, Buttons: pointer.ButtonPrimary}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
				draw()
				draw()
				return
			}
			select {
			case <-ui.wake:
			case <-deadline:
				t.Fatalf("waiting for %q at %v", label, size)
			}
		}
	}

	return draw, click
}

func TestNativeVueACPMessageShortcuts(t *testing.T) {
	p := acpVueMount(t, false)
	size := image.Pt(340, 600)
	p.Resize(size)
	p.acpVueWait(t, "connected", func(n *nativevue.Node) bool { return strings.Contains(acpVueText(n), "已连接 Local") })
	ui := nativePluginTest{Engine: p.Engine, t: t, wake: p.wake, theme: material.NewTheme()}
	draw, click := popupControls(t, &ui, size)
	click("消息")
	draft := func(want string) {
		t.Helper()
		p.acpVueWait(t, "draft", func(root *nativevue.Node) bool {
			return acpVueFind(root, "aria-label", "消息").Attr["value"] == want
		})
		draw()
	}
	press := func(name key.Name, extra key.Modifiers) {
		t.Helper()
		ui.router.Queue(key.Event{Name: name, Modifiers: key.ModShortcut | extra, State: key.Press})
		draw()
		root := p.Frame().Tree
		if acpVueFind(root, "aria-label", "编辑操作") != nil || acpVueFind(root, "role", "dialog") != nil || acpVueFind(root, "role", "alert") != nil {
			t.Fatal("unexpected popup during editing")
		}
		if ui.router.ClipboardRequested() != (name == "V") {
			t.Fatalf("unexpected clipboard request state after %s", name)
		}
	}
	const text = "待编辑的消息"
	ui.router.Queue(key.EditEvent{Text: text})
	draw()
	draft(text)
	press("A", 0)
	for _, name := range []key.Name{"C", "X"} {
		press(name, 0)
		if _, data, ok := ui.router.WriteClipboard(); !ok || string(data) != text {
			t.Fatalf("%s did not copy the selected draft", name)
		}
	}
	draft("")
	press("V", 0)
	const pasted = "粘贴内容\n第二行"
	ui.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(pasted)) }})
	draw()
	draft(pasted)
	press("Z", 0)
	draft("")
	press("Z", key.ModShift)
	draft(pasted)
}

func TestNativeVueACPGatewayInput(t *testing.T) {
	source := acpVueSource(t, false)
	const base = "https://upstream.invalid/v1/messages"
	secret := "sk-" + strings.Repeat("example", 40)
	type provider struct {
		ID, Name, BaseURL, APIKey string
		Models                    []struct{ ID string }
	}
	fetched, saved := make(chan bool, 1), make(chan bool, 1)
	methods := []string{"chat.info", "chat.state", "chat.connect", "chat.poll", "chat.changes", "chat.gateway", "chat.ping", "chat.reset", "chat.gatewayModels", "chat.saveGateway"}
	page, err := vuepage.OpenNative(source, methods, func(ctx context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		switch m {
		case "chat.gateway":
			return json.RawMessage(`{"enabled":false,"providers":[]}`), nil
		case "chat.gatewayModels", "chat.saveGateway":
			var req struct{ Value string }
			var payload struct {
				Provider  provider
				Providers []provider
				Enabled   bool
				Chat      struct{ Provider, Model string }
			}
			if json.Unmarshal(raw, &req) != nil || json.Unmarshal([]byte(req.Value), &payload) != nil {
				return nil, context.Canceled
			}
			valid := func(p provider) bool {
				return p.APIKey == secret && p.BaseURL == base && p.Name == "测试上游" && p.ID != ""
			}
			if m == "chat.gatewayModels" {
				fetched <- valid(payload.Provider)
				return json.RawMessage(`{"models":["demo-chat"]}`), nil
			}
			ok := payload.Enabled && len(payload.Providers) == 1
			if ok {
				p := payload.Providers[0]
				ok = valid(p) && len(p.Models) == 1 && p.Models[0].ID == "demo-chat" && payload.Chat.Provider == p.ID && payload.Chat.Model == "demo-chat"
			}
			saved <- ok
			return json.RawMessage(`{}`), nil
		}
		return acpVueRPC(ctx, m, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(page.Close)
	ui := nativePluginTest{t: t, wake: make(chan struct{}, 1), theme: material.NewTheme()}
	ui.Engine = nativevue.Start(t.Context(), page, source, func() {
		select {
		case ui.wake <- struct{}{}:
		default:
		}
	})
	t.Cleanup(ui.Close)
	size := image.Pt(340, 600)
	ui.Resize(size)
	panel := acpVuePanel{Engine: ui.Engine, wake: ui.wake}
	panel.acpVueWait(t, "connected", func(n *nativevue.Node) bool { return strings.Contains(acpVueText(n), "已连接 Local") })
	draw, click := popupControls(t, &ui, size)
	click("工具与扩展")
	click("模型网关")
	click("启用模型网关")
	click("添加提供商")
	ui.node("input", "value", "提供商 2")
	click("删除提供商")
	click("确认删除")
	ui.node("input", "value", "提供商 1")
	// Leave the automatic first row untouched when configuring a new provider.
	click("添加提供商")
	ui.node("input", "value", "提供商 2")
	click("提供商名称")
	ui.router.Queue(key.Event{Name: "A", Modifiers: key.ModShortcut, State: key.Press})
	draw()
	ui.router.Queue(key.EditEvent{Text: "测试上游", Range: key.Range{End: 5}})
	draw()
	ui.node("input", "value", "测试上游")
	ui.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(170, 300), Scroll: f32.Pt(0, 295)})
	draw()
	draw()
	click("上游 Base URL")
	ui.router.Queue(key.EditEvent{Text: base + "/"})
	draw()
	ui.node("input", "value", base+"/")
	click("上游密钥")
	ui.router.Queue(key.Event{Name: "V", Modifiers: key.ModShortcut, State: key.Press})
	draw()
	if !ui.router.ClipboardRequested() {
		t.Fatal("paste not requested")
	}
	ui.router.Queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("  " + secret + " \n")) }})
	draw()
	for _, s := range ui.router.AppendSemantics(nil) {
		if strings.Contains(s.Desc.Label, secret) || strings.Contains(s.Desc.Description, secret) {
			t.Fatal("password exposed in semantics")
		}
	}
	check := func(action string, c chan bool) {
		t.Helper()
		end := time.After(4 * time.Second)
		for {
			select {
			case ok := <-c:
				if !ok {
					t.Fatalf("%s sent incorrect settings", action)
				}
				return
			case <-ui.wake:
				f := ui.Frame()
				if f.Err != nil {
					t.Fatalf("native renderer failed during %s", action)
				}
			case <-end:
				t.Fatalf("missing %s RPC", action)
			}
		}
	}
	click("拉取模型")
	check("fetch", fetched)
	ui.node("input", "name", "selectedModel")
	ui.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(170, 300), Scroll: f32.Pt(0, 250)})
	draw()
	draw()
	click("demo-chat")
	click("保存")
	check("save", saved)
}

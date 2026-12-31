// Command acp registers chat panels and runs their isolated Agent sessions.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

//go:embed markdown/markdown.min.js
var markdownJS string

//go:embed page.js
var pageJS string

//go:embed chat.css
var style string

//go:embed attachments.js
var attachmentJS string

//go:embed transcript.js
var transcriptJS string

//go:embed editing.js
var editingJS string

//go:embed tool_groups.js
var toolGroupsJS string

//go:embed transcript.css
var transcriptCSS string

//go:embed attachments.css
var attachmentCSS string

//go:embed agent_removal.js
var agentRemovalJS string

//go:embed settings.js
var settingsJS string

//go:embed settings.css
var settingsCSS string

var rpcMethods = []string{"chat.info", "chat.save", "chat.deleteAgents", "chat.history", "chat.read", "chat.state", "chat.action", "chat.open", "chat.connect", "chat.configure", "chat.extensions", "chat.saveExtensions", "chat.gateway", "chat.saveGateway", "chat.gatewayModels", "chat.changes", "chat.reviewChange", "chat.references", "chat.media", "chat.path", "chat.send", "chat.queue", "chat.poll", "chat.ping", "chat.cancel", "chat.permission", "chat.reset"}

var methods = append(slices.Clone(rpcMethods), "workspace.openEditor", "workspace.openURL")

func source(id, region string) string {
	css, _ := json.Marshal(style + "\n" + attachmentCSS + "\n" + transcriptCSS)
	return fmt.Sprintf("const windowID = %q, region = %q, css = %s\n", id, region, css) + markdownJS + "\n" + attachmentJS + "\n" + transcriptJS + "\n" + editingJS + "\n" + agentRemovalJS + "\n" + pageJS + "\n" + toolGroupsJS
}

func settingsPage(language string) map[string]any {
	title := "Agent 设置"
	if language == "en" {
		title = "Agent settings"
	}
	css, _ := json.Marshal(settingsCSS)
	return map[string]any{
		"id": "preferences", "title": title, "region": "settings", "entry": "settings.js",
		"source":  fmt.Sprintf("const language = %q, css = %s\n", language, css) + agentRemovalJS + "\n" + settingsJS,
		"methods": []string{"chat.info", "chat.save", "chat.deleteAgents"},
	}
}

func main() {
	var err error
	if len(os.Args) == 3 && os.Args[1] == "--session" {
		err = serveSession(os.Args[2])
	} else {
		err = serve(os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Keep workspace and worker ownership metadata out of the Agent environment.
// Use the current account's home for agents with local sign-in.
func agentEnv(bin string) []string {
	u, _ := user.Current()
	var env, dirs []string
	if bin != "" {
		dirs = append(dirs, bin)
	}
	if u != nil {
		env = append(env, "HOME="+u.HomeDir, "USER="+u.Username)
		for _, sub := range []string{".local/bin", ".solcode/bin", ".bun/bin"} {
			dirs = append(dirs, filepath.Join(u.HomeDir, sub))
		}
		if runtime.GOOS == "windows" {
			env = append(env, "USERPROFILE="+u.HomeDir, "APPDATA="+filepath.Join(u.HomeDir, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(u.HomeDir, "AppData", "Local"))
			dirs = append(dirs, filepath.Join(u.HomeDir, "AppData", "Local", "solcode", "bin"), filepath.Join(u.HomeDir, "AppData", "Roaming", "npm"))
		}
	}
	if runtime.GOOS == "windows" {
		dirs = append(dirs, filepath.Join(os.Getenv("SystemRoot"), "System32"))
	} else {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	}
	return append(env, "LANG=en_US.UTF-8", "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
}

func openPage(in *bufio.Scanner, out *json.Encoder, workspace string, p params) error {
	region, selection := p.Region, p.ID
	if selection == "" || selection == "new" || selection == "history" {
		if region == "" {
			region = "tab"
		}
		id, err := reservePage(workspace, region, selection == "history")
		if err != nil {
			return err
		}
		title := "新对话 · " + id[:4]
		if selection == "history" {
			title = "对话历史"
		}
		return registerChat(in, out, "chat-"+id, title, region)
	}
	state, err := chatState(workspace, selection)
	if err != nil {
		return err
	}
	if state.Title == "" {
		return errors.New("当前工作区找不到此对话")
	}
	return registerChat(in, out, "chat-"+selection, state.Title, state.Region)
}

func registerChat(in *bufio.Scanner, out *json.Encoder, id, title, region string) error {
	const callback = "open-page"
	// Keep title and initial navigation out of the module. An exact source
	// match allows the host to reuse the mounted document and its draft.
	module := source("acp-workbench-"+id, region)
	page := map[string]any{
		"id": id, "title": title, "entry": "page.js", "source": module, "methods": methods, "open": true,
	}
	if region != "" {
		page["background"] = true
		if id == "chat-right" {
			page["titleEn"] = "AI chat"
		}
		page["region"] = region
	}
	err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": callback, "method": "apla.layout.registerPage", "params": page})
	if err != nil {
		return err
	}
	var ack struct {
		JSONRPC, ID string
		Result      struct{ OK bool }
		Error       *struct {
			Code    int
			Message string
		}
	}
	if !in.Scan() || json.Unmarshal(in.Bytes(), &ack) != nil || ack.JSONRPC != "2.0" || ack.ID != callback {
		return errors.New("页面注册响应无效")
	}
	if ack.Error != nil {
		// Older desktop versions reject unknown fields. Retry only parameter
		// errors, never permissions, lifecycle failures or malformed replies.
		if region != "" && (ack.Error.Code == -32602 || strings.Contains(ack.Error.Message, "无效的插件界面参数") || strings.Contains(ack.Error.Message, `unknown field "region"`)) {
			return registerChat(in, out, id, title, "")
		}
		return errors.New(ack.Error.Message)
	}
	if !ack.Result.OK {
		return errors.New("宿主未确认页面注册")
	}
	return nil
}

// Publish only the selected, already redacted diff through the editor's public
// registration. Never forward page-supplied text, undo metadata or session IDs.
func previewChange(in *bufio.Scanner, out *json.Encoder, p params, view changeOverview) bool {
	if view.Detail == nil || view.Revision != p.Revision || p.Window == "" {
		return false
	}
	group := sha256.Sum256([]byte(p.Window + "\x00" + p.Instance + "\x00" + p.Thread))
	patch := map[string]any{"kind": "patch", "group": fmt.Sprintf("%x", group[:12]), "path": p.Value,
		"diff": view.Detail["diff"], "truncated": view.Detail["truncated"], "binary": view.Detail["binary"]}
	args := map[string]any{"plugin": "files", "id": "files", "params": patch}
	// Escaping source code can expand the message beyond the registration limit.
	if data, err := json.Marshal(args); err != nil || len(data) > 127<<10 {
		return false
	}
	const callback = "preview-change"
	if out.Encode(map[string]any{"jsonrpc": "2.0", "id": callback, "method": "apla.plugins.registerTab", "params": args}) != nil {
		return false
	}
	var reply struct {
		JSONRPC, ID string
		Result      struct{ OK bool }
		Error       json.RawMessage
	}
	return in.Scan() && json.Unmarshal(in.Bytes(), &reply) == nil && reply.JSONRPC == "2.0" && reply.ID == callback && reply.Error == nil && reply.Result.OK
}

func pollFinished(result any) bool {
	raw, ok := result.(json.RawMessage)
	var page struct{ Busy bool }
	return ok && json.Unmarshal(raw, &page) == nil && !page.Busy
}

// Once a mutation commits, a rejected UI callback must not cause a retry.
func notifyHost(in *bufio.Scanner, out *json.Encoder, method string, args map[string]string) {
	if out.Encode(map[string]any{"jsonrpc": "2.0", "id": "notify", "method": method, "params": args}) == nil {
		in.Scan()
	}
}

func refreshItems(in *bufio.Scanner, out *json.Encoder) {
	notifyHost(in, out, "apla.workspace.refreshItems", map[string]string{})
}

func syncPage(in *bufio.Scanner, out *json.Encoder, workspace, id string) {
	state, err := chatState(workspace, id)
	if err == nil && state.Title != "" {
		notifyHost(in, out, "apla.layout.updatePage", map[string]string{"id": "chat-" + id, "title": state.Title})
	}
}

func serve(r io.Reader, w io.Writer) error {
	in := bufio.NewScanner(r)
	in.Buffer(nil, 1<<20)
	out := json.NewEncoder(w)
	workspace := os.Getenv("APLA_WORKSPACE")
	for in.Scan() {
		var req struct {
			JSONRPC, Method string
			ID, Params      json.RawMessage
		}
		var result any
		var err error
		code := -32000
		var p params
		switch {
		case json.Unmarshal(in.Bytes(), &req) != nil || req.JSONRPC != "2.0" || req.Method == "" || (len(req.ID) > 0 && strings.ContainsAny(string(req.ID[0]), "[{tf")):
			req.ID = nil
			code = -32600
			err = errors.New("无效的 JSON-RPC 请求")
		case req.ID == nil:
			continue
		case req.Method == "plugin.initialize":
			result = map[string]any{"methods": append([]string{"sidebar.activate", "sidebar.items", "settings.page"}, rpcMethods...)}
		case req.Params != nil && json.Unmarshal(req.Params, &p) != nil:
			code = -32602
			err = errors.New("请求参数无效")
		case !filepath.IsAbs(workspace):
			err = errors.New("请先打开工作区文件夹")
		case (p.Folder != "" || req.Method == "sidebar.items" || req.Method == "sidebar.activate") && p.Folder != workspace:
			code, err = -32602, errors.New("工作区不匹配")
		case req.Method == "settings.page":
			var options struct{ Language string }
			if json.Unmarshal(req.Params, &options) != nil || (options.Language != "zh-CN" && options.Language != "en") {
				code, err = -32602, errors.New("language must be zh-CN or en")
				break
			}
			result = settingsPage(options.Language)
		case req.Method == "sidebar.items":
			result, err = sidebarChats(workspace)
		case req.Method == "chat.action" || req.Method == "sidebar.activate" && p.Kind == "item" && p.Action != "":
			var changed map[string]string
			changed, err = changeChat(workspace, p)
			result = changed
			if err == nil {
				if req.Method == "chat.action" {
					refreshItems(in, out)
				}
				if p.Action == "delete" {
					notifyHost(in, out, "apla.layout.unregister", map[string]string{"id": "chat-" + p.ID})
				} else if p.Action == "fork" && req.Method == "sidebar.activate" {
					err = openPage(in, out, workspace, params{ID: changed["id"]})
				} else if p.Action == "rename" {
					syncPage(in, out, workspace, p.ID)
				}
			}
		case req.Method == "sidebar.activate":
			switch {
			case p.Kind == "item" && p.ID != "":
				p.Region = "right"
				err = openPage(in, out, workspace, p)
			case p.Kind == "button" && p.ID == "chat" && p.Action == "":
				err = registerChat(in, out, "chat-right", "AI 对话", "right")
			default:
				code, err = -32602, errors.New("无效的对话入口")
			}
			result = map[string]string{"title": "工作区对话", "text": "已打开对话。"}
		case req.Method == "chat.path":
			result, err = readPath(workspace, p.Value, p.Action)
		case req.Method == "chat.open":
			switch p.Region {
			case "", "right", "bottom", "tab":
				err = openPage(in, out, workspace, p)
				result = map[string]string{"title": "AI 对话", "text": "已打开对话。"}
			default:
				code, err = -32602, errors.New("对话位置须为 right、bottom 或 tab")
			}
		case req.Method == "chat.changes" && p.Kind == "conversation" && p.Action == "preview":
			var view changeOverview
			view, err = conversationChanges(workspace, p)
			if err == nil && previewChange(in, out, p, view) {
				view.Detail["opened"] = true
				delete(view.Detail, "diff")
			}
			result = view
		case !slices.Contains(rpcMethods, req.Method):
			code = -32601
			err = errors.New("未知方法")
		case req.Method == "chat.connect" || req.Method == "chat.configure" || req.Method == "chat.send" || req.Method == "chat.queue" || req.Method == "chat.poll" || req.Method == "chat.ping" || req.Method == "chat.permission" || req.Method == "chat.reset" || req.Method == "chat.cancel":
			result, err = relay(workspace, req.Method, p)
			if err == nil && p.Refresh && (req.Method == "chat.send" || req.Method == "chat.poll" && pollFinished(result)) {
				if req.Method == "chat.send" && p.Thread == "" && p.Draft != "" {
					syncPage(in, out, workspace, p.Draft)
				}
				refreshItems(in, out)
			}
		default:
			result, err = (&chat{workspace: workspace}).call(context.Background(), req.Method, p)
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if err != nil {
			reply["error"] = map[string]any{"code": code, "message": err.Error()}
		} else {
			reply["result"] = result
		}
		if err = out.Encode(reply); err != nil {
			return err
		}
	}
	return in.Err()
}

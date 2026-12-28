// Command acp registers Vue chat panels and can also open standalone windows.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"aplaresearch/internal/vuepage"
)

//go:embed page.js
var pageJS string

//go:embed chat.css
var style string

//go:embed attachments.js
var attachmentJS string

//go:embed attachments.css
var attachmentCSS string

//go:embed settings.js
var settingsJS string

//go:embed settings.css
var settingsCSS string

var methods = []string{"chat.info", "chat.save", "chat.history", "chat.read", "chat.state", "chat.action", "chat.open", "chat.connect", "chat.configure", "chat.extensions", "chat.saveExtensions", "chat.changes", "chat.reviewChange", "chat.references", "chat.send", "chat.poll", "chat.cancel", "chat.permission", "chat.reset"}

func source(id, region string) string {
	css, _ := json.Marshal(style + "\n" + attachmentCSS)
	return fmt.Sprintf("const windowID = %q, region = %q, css = %s\n", id, region, css) + attachmentJS + "\n" + pageJS
}

func settingsPage(language string) map[string]any {
	title := "Agent 设置"
	if language == "en" {
		title = "Agent settings"
	}
	css, _ := json.Marshal(settingsCSS)
	return map[string]any{
		"id": "preferences", "title": title, "region": "settings", "entry": "settings.js",
		"source":  fmt.Sprintf("const language = %q, css = %s\n", language, css) + settingsJS,
		"methods": []string{"chat.info", "chat.save"},
	}
}

func init() { runtime.LockOSThread() }

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "--window":
		err = window()
	case len(os.Args) == 3 && os.Args[1] == "--session":
		runtime.UnlockOSThread()
		err = serveSession(os.Args[2])
	default:
		runtime.UnlockOSThread()
		err = serve(os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const maxWindowTheme = 128 << 10

// An independent window has no desktop event stream. Only pass the current
// palette to its private input pipe, never through the agent environment.
func windowTheme(r io.Reader) vuepage.Theme {
	var snapshot struct {
		Kind   string
		Colors map[string]string
	}
	if json.NewDecoder(io.LimitReader(r, maxWindowTheme)).Decode(&snapshot) != nil || len(snapshot.Colors) == 0 {
		return vuepage.Theme{}
	}
	return vuepage.NewTheme(snapshot.Kind, snapshot.Colors)
}

func window() error {
	c := &chat{workspace: os.Getenv("APLA_WORKSPACE")}
	defer c.close()
	page, err := vuepage.Open(source(rand.Text(), ""), methods, func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		var result any
		var err error
		if method == "chat.open" {
			err = startChild(p.Theme, "--window")
		} else {
			result, err = c.call(ctx, method, p)
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(result)
	})
	if err != nil {
		return err
	}
	defer page.Close()
	page.SetTheme(windowTheme(os.Stdin))
	ready()
	return showWindow(page.URL())
}

// The core closes the plugin's pipes after each RPC. The child must never
// inherit them. Its own startup pipe reports errors before the RPC returns.
func startChild(theme json.RawMessage, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	if len(theme) > 0 && len(theme) <= maxWindowTheme {
		cmd.Stdin = bytes.NewReader(theme)
	}
	cmd.Env = agentEnv("")
	cmd.Env = append(cmd.Env, "APLA_WORKSPACE="+os.Getenv("APLA_WORKSPACE"))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	_ = in.(*os.File).SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil || line != "ready\n" {
		cmd.Process.Kill()
		cmd.Wait()
		return errors.New("对话进程启动失败，请检查插件日志")
	}
	go cmd.Wait()
	return nil
}

func ready() { fmt.Fprintln(os.Stdout, "ready"); os.Stdout.Close() }

// The plugin process receives only APLA_WORKSPACE. Use a small, deterministic
// search path and the current account's home for agents with local sign-in.
func agentEnv(bin string) []string {
	u, _ := user.Current()
	var env, dirs []string
	if bin != "" {
		dirs = append(dirs, bin)
	}
	if u != nil {
		env = append(env, "HOME="+u.HomeDir, "USER="+u.Username)
		for _, sub := range []string{".local/bin", ".opencode/bin", ".bun/bin"} {
			dirs = append(dirs, filepath.Join(u.HomeDir, sub))
		}
		if runtime.GOOS == "windows" {
			env = append(env, "USERPROFILE="+u.HomeDir, "APPDATA="+filepath.Join(u.HomeDir, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(u.HomeDir, "AppData", "Local"))
			dirs = append(dirs, filepath.Join(u.HomeDir, "AppData", "Roaming", "npm"))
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
	if selection == "" && region == "" && nativeWindow {
		return startChild(p.Theme, "--window")
	}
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
			result = map[string]any{"methods": append([]string{"sidebar.activate", "sidebar.items", "settings.page"}, methods...)}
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
		case req.Method == "chat.open":
			switch p.Region {
			case "", "right", "bottom", "tab":
				err = openPage(in, out, workspace, p)
				result = map[string]string{"title": "AI 对话", "text": "已打开对话。"}
			default:
				code, err = -32602, errors.New("对话位置须为 right、bottom 或 tab")
			}
		case !slices.Contains(methods, req.Method):
			code = -32601
			err = errors.New("未知方法")
		case req.Method == "chat.connect" || req.Method == "chat.configure" || req.Method == "chat.send" || req.Method == "chat.poll" || req.Method == "chat.permission" || req.Method == "chat.reset" || req.Method == "chat.cancel":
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

// Command terminal opens a new shell in a center tab of the current workspace.
package main

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/solosw/AplaResearch/sdk/gopage"
)

//go:embed page.js
var pageJS string

//go:embed build.json
var buildJSON []byte

var webMethods = []string{"terminal.start", "terminal.poll", "terminal.input", "terminal.resize", "terminal.ping", "terminal.close"}
var methods = slices.Concat(webMethods, []string{panelConfig.Method, panelConfig.Poll})

type params struct {
	Folder     string
	Session    string
	Cols, Rows int
	After      int64
	Data       []byte
	Panel      *gopage.Request `json:",omitempty"`
}

func main() {
	workspace := os.Getenv("APLA_WORKSPACE")
	var err error
	if len(os.Args) == 2 && os.Args[1] == "--shell" {
		err = runSession(workspace)
	} else {
		err = serve(os.Stdin, os.Stdout, workspace, module)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func module() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	// The packager places the executable in bin/<platform>/.
	return loadModule(filepath.Join(filepath.Dir(exe), "..", ".."))
}

func loadModule(dir string) (string, error) {
	var build struct{ AssetsSHA256 map[string]string }
	if err := json.Unmarshal(buildJSON, &build); err != nil {
		return "", errors.New("终端资源校验清单无效，请重新安装完整的终端插件包")
	}
	var source string
	for _, asset := range []string{"xterm.js", "addon-fit.js", "xterm.css"} {
		path := filepath.Join(dir, asset)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return "", fmt.Errorf("终端资源 %s 缺失或无效，请重新安装完整的终端插件包", asset)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("无法读取终端资源 %s，请检查文件权限或重新安装终端插件", asset)
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != build.AssetsSHA256[asset] {
			return "", fmt.Errorf("终端资源 %s 的 SHA-256 校验失败，请重新安装完整的终端插件包", asset)
		}
		if asset == "xterm.css" {
			css, _ := json.Marshal(string(data))
			source += "const xtermCSS = " + string(css) + "\n"
		} else {
			// UMD bundles expect the global object as top-level this.
			source += ";(function(){\n" + string(data) + "\n}).call(globalThis)\n"
		}
	}
	return source + pageJS, nil
}

func register(in *bufio.Scanner, out *json.Encoder, load func() (string, error)) error {
	// Layout belongs to the requesting desktop, even when multiple desktops
	// share the same remote plugin. Ask on every open before touching web assets.
	if err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": "layout", "method": "apla.layout.get", "params": struct{}{}}); err != nil {
		return err
	}
	var layout struct {
		JSONRPC, ID string
		Result      struct{ GoPage, CellGrid bool }
		Error       *struct {
			Code    int
			Message string
		}
	}
	if !in.Scan() || json.Unmarshal(in.Bytes(), &layout) != nil || layout.JSONRPC != "2.0" || layout.ID != "layout" {
		return errors.New("终端布局查询响应无效")
	}
	if layout.Error != nil && layout.Error.Code != -32601 {
		return errors.New(layout.Error.Message)
	}
	page := map[string]any{
		"id": "shell-" + rand.Text(), "title": filepath.Base(shellExecutable()), "region": "tab", "open": true, "background": true,
	}
	if layout.Error == nil && layout.Result.GoPage && layout.Result.CellGrid {
		page["kind"], page["goPage"] = "go", panelConfig
		page["methods"] = []string{panelConfig.Method, panelConfig.Poll, panelConfig.Ping, panelConfig.Close, "terminal.badge"}
	} else {
		source, err := load()
		if err != nil {
			return err
		}
		page["entry"], page["source"] = "page.js", source
		page["methods"] = append(slices.Clone(webMethods), "terminal.badge")
	}
	if err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": "tab", "method": "apla.layout.registerPage", "params": page}); err != nil {
		return err
	}
	var ack struct {
		JSONRPC, ID string
		Result      struct{ OK bool }
		Error       *struct{ Message string }
	}
	if !in.Scan() || json.Unmarshal(in.Bytes(), &ack) != nil || ack.JSONRPC != "2.0" || ack.ID != "tab" {
		return errors.New("终端标签注册响应无效")
	}
	if ack.Error != nil {
		return errors.New(ack.Error.Message)
	}
	if !ack.Result.OK {
		return errors.New("未能打开终端标签")
	}
	return nil
}

func serve(r io.Reader, w io.Writer, workspace string, load func() (string, error)) error {
	in := bufio.NewScanner(r)
	in.Buffer(nil, 1<<20)
	out := json.NewEncoder(w)
	for in.Scan() {
		var req struct {
			JSONRPC, Method string
			ID, Params      json.RawMessage
		}
		var p params
		var result any
		var err error
		code := -32000
		switch {
		case json.Unmarshal(in.Bytes(), &req) != nil || req.JSONRPC != "2.0" || req.Method == "":
			code, err = -32600, errors.New("无效的 JSON-RPC 请求")
		case req.ID == nil:
			continue
		case req.Method == "plugin.initialize":
			result = map[string]any{"methods": append([]string{"terminal.open"}, methods...)}
		case req.Method != "terminal.open" && !slices.Contains(methods, req.Method):
			code, err = -32601, errors.New("未知终端方法")
		case !filepath.IsAbs(workspace):
			err = errors.New("请先打开工作区文件夹")
		case req.Method == "terminal.open":
			var args map[string]json.RawMessage
			if req.Params != nil && (json.Unmarshal(req.Params, &args) != nil || len(args) != 0) {
				code, err = -32602, errors.New("terminal.open 无需参数")
			} else {
				err = register(in, out, load)
				result = map[string]bool{"ok": true}
			}
		case req.Method == panelConfig.Method || req.Method == panelConfig.Poll:
			var event struct {
				gopage.Request
				Folder string
			}
			if json.Unmarshal(req.Params, &event) != nil || event.Folder != "" && event.Folder != workspace || !validPanelEvent(req.Method, event.Request) {
				code, err = -32602, errors.New("无效的终端操作或工作区")
			} else {
				result, err = handlePanel(workspace, req.Method, event.Request)
			}
		case json.Unmarshal(req.Params, &p) != nil || p.Panel != nil || p.Folder != "" && p.Folder != workspace:
			code, err = -32602, errors.New("无效的参数或工作区")
		case !validParams(req.Method, p):
			code, err = -32602, errors.New("无效的终端参数")
		case req.Method == "terminal.start":
			result, err = launch(p)
		case req.Method == "terminal.ping":
			_, err = forward(workspace, req.Method, p)
			result = err == nil
			if errors.Is(err, errSessionGone) {
				err = nil
			}
		default:
			result, err = forward(workspace, req.Method, p)
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if err == nil {
			reply["result"] = result
		} else {
			reply["error"] = map[string]any{"code": code, "message": err.Error()}
		}
		if err := out.Encode(reply); err != nil {
			return err
		}
	}
	return in.Err()
}

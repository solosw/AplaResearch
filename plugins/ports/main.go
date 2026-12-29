// Command ports connects two loopback TCP endpoints over an authenticated plugin channel.
package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

//go:embed page.js
var pageJS string

var rpcMethods = []string{"ports.open", "ports.list", "ports.start", "ports.stop", "ports.browse", "ports.ping", "ports.close", "ports.sshInfo", "ports.saved", "ports.forget"}
var methods = append(slices.Clone(rpcMethods), "ports.take")

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--apla-peer" {
		if servePeer(os.Getenv("APLA_PEER_REQUEST"), tcpRelayPipe{os.Stdin, os.Stdout, os.Stdin}) != nil {
			os.Exit(1)
		}
		return
	}
	var err error
	if len(os.Args) == 2 && os.Args[1] == "--panel" {
		// The host renews the lease every 30 seconds, including hidden views.
		err = pluginworker.Run("ports", "ports", pluginworker.Lease{Idle: 90 * time.Second}, runPanel)
	} else {
		err = serve(os.Stdin, os.Stdout, os.Getenv("APLA_WORKSPACE"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func register(in *bufio.Scanner, out *json.Encoder, draft *registration) error {
	page := map[string]any{
		"id": "ports", "title": "端口", "titleEn": "Ports", "region": "tab", "open": true, "background": true,
		"entry": "page.js", "source": pageJS, "methods": methods, "sshMethod": "ports.start",
	}
	if draft != nil {
		page["data"] = draft
	}
	raw, err := hostCall(in, out, "apla.layout.registerPage", page)
	if err != nil {
		return err
	}
	var ack struct{ OK bool }
	if json.Unmarshal(raw, &ack) != nil || !ack.OK {
		return errors.New("桌面未确认打开端口映射面板")
	}
	return nil
}

func serve(r io.Reader, w io.Writer, workspace string) error {
	in, out := bufio.NewScanner(r), json.NewEncoder(w)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		var req struct {
			JSONRPC, Method string
			ID, Params      json.RawMessage
		}
		var p struct{ ID, Kind, Folder, Session string }
		var result any
		var err error
		code := -32000
		switch {
		case json.Unmarshal(in.Bytes(), &req) != nil || req.JSONRPC != "2.0" || req.Method == "":
			req.ID, code, err = nil, -32600, errors.New("无效的 JSON-RPC 请求")
		case req.ID == nil:
			continue
		case req.Method == "plugin.initialize":
			result = map[string]any{"methods": append([]string{"sidebar.activate", "ports.register"}, rpcMethods...)}
		case req.Method != "sidebar.activate" && req.Method != "ports.register" && !slices.Contains(rpcMethods, req.Method):
			code, err = -32601, errors.New("未注册此方法")
		case !filepath.IsAbs(workspace):
			err = errors.New("请先打开工作区文件夹")
		case json.Unmarshal(req.Params, &p) != nil || p.Folder != "" && p.Folder != workspace:
			code, err = -32602, errors.New("端口映射参数或工作区无效")
		case req.Method == "sidebar.activate":
			if p.Kind != "button" || p.ID != "ports" || p.Folder != workspace {
				code, err = -32602, errors.New("端口映射入口无效")
			} else {
				err = register(in, out, nil)
				result = map[string]string{"title": "端口映射", "text": "已打开端口映射面板。"}
			}
		case req.Method == "ports.register":
			var draft registration
			if err = draft.decode(req.Params); err != nil {
				code = -32602
				break
			}
			err = register(in, out, &draft)
			result = map[string]bool{"pending": true}
		case req.Method == "ports.sshInfo":
			result, err = hostCall(in, out, "apla.connection.sshInfo", struct{}{})
		case req.Method == "ports.open":
			var info panelInfo
			err = pluginworker.Start(nil, nil, &info, "--panel")
			result = info
		case !sessionID.MatchString(p.Session):
			code, err = -32602, errors.New("端口映射会话标识无效")
		default:
			var args map[string]json.RawMessage
			if req.Method == "ports.start" {
				if !exactObject(req.Params, &args, "session", "connectionId", "target", "sshPort", "reverse", "localPort", "remotePort", "ssh") {
					code, err = -32602, errors.New("端口映射参数无效")
					break
				}
			} else if json.Unmarshal(req.Params, &args) != nil {
				code, err = -32602, errors.New("端口映射参数无效")
				break
			}
			if req.Method == "ports.browse" {
				if len(args) != 2 || args["session"] == nil || args["id"] == nil || p.ID == "" {
					code, err = -32602, errors.New("仅接受会话和端口映射 ID")
					break
				}
				remote, e := remoteWorkspace(in, out)
				if e != nil || remote {
					err = errors.New("仅可在已确认的本机工作区打开浏览器")
					break
				}
			}
			delete(args, "session")
			if req.Method == "ports.start" {
				if err = prepareStart(in, out, args); err != nil {
					break
				}
			}
			result, err = sendPanel(workspace, p.Session, req.Method, args)
		}
		response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if err != nil {
			response["error"] = map[string]any{"code": code, "message": err.Error()}
		} else {
			response["result"] = result
		}
		if err := out.Encode(response); err != nil {
			return err
		}
	}
	return in.Err()
}

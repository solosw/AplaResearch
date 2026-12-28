package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
)

// Exercise the host callbacks over the real plugin transport. Keep storage
// values raw so a null or a large integer survives the round trip.
func system(line []byte, workspace string, call func(any, string, string) json.RawMessage) (any, map[string]any) {
	var request struct {
		Method string
		Params map[string]json.RawMessage
	}
	if json.Unmarshal(line, &request) != nil || request.Params == nil {
		return nil, map[string]any{"code": -32602, "message": "Invalid params"}
	}
	var failure map[string]any
	query := func(method, params string) json.RawMessage {
		if failure != nil {
			return nil
		}
		var reply struct {
			JSONRPC, ID string
			Result      json.RawMessage
			Error       *struct {
				Code    int
				Message string
			}
		}
		if json.Unmarshal(call(method, method, params), &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != method || (reply.Result == nil) == (reply.Error == nil) {
			panic("invalid callback reply")
		}
		if e := reply.Error; e != nil {
			failure = map[string]any{"code": -32000, "message": fmt.Sprintf("apla.%s: RPC error %d: %s", method, e.Code, e.Message)}
		}
		return reply.Result
	}
	params := request.Params
	var action string
	if raw := params["action"]; raw != nil && json.Unmarshal(raw, &action) != nil {
		panic("invalid fixture action")
	}
	var result any = map[string]bool{"ok": true}
	switch request.Method {
	case "info":
		result = runtime.Version()
	case "hostInfo":
		ws := query("workspace.current", "{}")
		result = map[string]json.RawMessage{"workspace": ws, "layout": query("layout.get", "{}")}
	case "storageDemo":
		if params["value"] != nil {
			data, _ := json.Marshal(params)
			query("storage.set", string(data))
			delete(params, "value")
		}
		data, _ := json.Marshal(params)
		result = query("storage.get", string(data))
	case "folderDemo", "sidebar.items":
		switch action {
		case "remove":
			query("workspace.unregister", `{"id":"workspaceInfo"}`)
		case "clear":
			query("workspace.clear", "{}")
		default:
			query("workspace.registerAction", `{"id":"check","title":"检查目录","method":"sidebar.activate"}`)
			query("workspace.registerItem", `{"id":"workspaceInfo","title":"工作区信息"}`)
			query("workspace.registerItem", `{"id":"environment","title":"运行环境","parent":"workspaceInfo","method":"sidebar.activate"}`)
			query("workspace.registerItem", `{"id":"path","title":"工作区路径","parent":"workspaceInfo","method":"sidebar.activate"}`)
		}
		if request.Method == "sidebar.items" {
			result = json.RawMessage(`{"items":[]}`)
		}
	case "sidebar.activate":
		var title, text string
		switch string(params["id"]) {
		case `"environment"`:
			title, text = "运行环境", runtime.Version()
		case `"path"`:
			title, text = "工作区路径", workspace
		case `"check"`:
			entries, err := os.ReadDir(workspace)
			if err != nil {
				panic(err)
			}
			title, text = "检查目录", fmt.Sprintf("直接子项共 %d 个", len(entries))
		}
		result = map[string]string{"title": title, "text": text}
	case "uiDemo":
		if action == "remove" {
			for _, id := range []string{"show", "status", "tab", "summary", "display"} {
				query("layout.unregister", fmt.Sprintf(`{"id":%q}`, id))
			}
			break
		}
		query("settings.registerSection", `{"id":"display","title":"显示选项","fields":[{"id":"showGo","title":"显示 Go 版本","type":"toggle","default":"true"}]}`)
		var option struct{ Value string }
		value := query("settings.getValue", `{"id":"display","field":"showGo"}`)
		if failure == nil && (json.Unmarshal(value, &option) != nil || option.Value != "true" && option.Value != "false") {
			panic("invalid toggle value")
		}
		summary := fmt.Sprintf("GOMAXPROCS %d", runtime.GOMAXPROCS(0))
		if option.Value == "true" {
			summary += " Go  " + runtime.Version()
		}
		query("layout.registerTab", `{"id":"tab","title":"系统信息","text":"运行环境"}`)
		query("layout.registerBottomPanel", fmt.Sprintf(`{"id":"summary","title":"摘要","text":%q}`, summary))
		query("layout.registerSidebarButton", `{"id":"show","title":"系统信息","target":"tab"}`)
		query("layout.registerStatusItem", `{"id":"status","title":"显示摘要","target":"summary"}`)
	default:
		panic("unexpected fixture method: " + request.Method)
	}
	return result, failure
}

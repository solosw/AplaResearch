// Command system is the standalone system information plugin for AplaResearch.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
)

func queryHost(in *bufio.Scanner, out *json.Encoder, id, method string, params any) (json.RawMessage, error) {
	if err := out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	if !in.Scan() {
		if err := in.Err(); err != nil {
			return nil, err
		}
		return nil, io.ErrUnexpectedEOF
	}
	var msg struct {
		Version string          `json:"jsonrpc"`
		ID      string          `json:"id"`
		Method  json.RawMessage `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(in.Bytes(), &msg) != nil || msg.Version != "2.0" || msg.ID != id ||
		msg.Method != nil || msg.Params != nil || (msg.Result == nil) == (msg.Error == nil) {
		return nil, fmt.Errorf("invalid host response to %s", method)
	}
	if msg.Error != nil {
		var remote struct {
			Code    *int
			Message *string
		}
		if json.Unmarshal(msg.Error, &remote) != nil || remote.Code == nil || remote.Message == nil {
			return nil, fmt.Errorf("invalid host error from %s", method)
		}
		return nil, fmt.Errorf("%s: RPC error %d: %s", method, *remote.Code, *remote.Message)
	}
	return msg.Result, nil
}

func handle(line []byte, in *bufio.Scanner, out *json.Encoder) any {
	var req struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": nil}
	fail := func(code int, message string) any {
		reply["error"] = map[string]any{"code": code, "message": message}
		return reply
	}
	if !json.Valid(line) {
		return fail(-32700, "Parse error")
	}
	if json.Unmarshal(line, &req) != nil || req.Version != "2.0" || req.Method == "" {
		return fail(-32600, "Invalid Request")
	}
	if req.ID == nil {
		return nil
	}
	switch req.ID[0] {
	case '{', '[', 't', 'f':
		return fail(-32600, "Invalid Request")
	}
	reply["id"] = req.ID
	if req.Method == "storageDemo" {
		var params map[string]json.RawMessage
		if json.Unmarshal(req.Params, &params) != nil || params == nil {
			return fail(-32602, "Invalid params")
		}
		if _, write := params["value"]; write {
			if _, err := queryHost(in, out, "save", "apla.storage.set", params); err != nil {
				return fail(-32000, err.Error())
			}
			delete(params, "value")
		}
		value, err := queryHost(in, out, "read", "apla.storage.get", params)
		if err != nil {
			return fail(-32000, err.Error())
		}
		reply["result"] = value
		return reply
	}
	var args map[string]string
	if req.Params != nil && (json.Unmarshal(req.Params, &args) != nil || args == nil) {
		return fail(-32602, "Invalid params")
	}
	if (req.Method == "plugin.initialize" || req.Method == "info" || req.Method == "hostInfo") && len(args) != 0 {
		return fail(-32602, "Invalid params")
	}
	switch req.Method {
	case "plugin.initialize":
		reply["result"] = map[string]any{"methods": []string{"info", "sidebar.items", "sidebar.activate", "hostInfo", "storageDemo"}}
	case "info":
		reply["result"] = map[string]any{
			"os": runtime.GOOS, "arch": runtime.GOARCH, "go": runtime.Version(), "cpus": runtime.NumCPU(),
		}
	case "hostInfo":
		workspace, err := queryHost(in, out, "ws-1", "apla.workspace.current", struct{}{})
		if err != nil {
			return fail(-32000, err.Error())
		}
		layout, err := queryHost(in, out, "layout-1", "apla.layout.get", struct{}{})
		if err != nil {
			return fail(-32000, err.Error())
		}
		reply["result"] = map[string]json.RawMessage{"workspace": workspace, "layout": layout}
	case "sidebar.items":
		if len(args) != 1 || args["folder"] == "" {
			return fail(-32602, "Invalid params")
		}
		reply["result"] = map[string]any{"items": []map[string]string{{"id": "environment", "title": "运行环境"}}}
	case "sidebar.activate":
		folder, ok := args["folder"]
		if !ok || len(args) != 3 {
			return fail(-32602, "Invalid params")
		}
		var title string
		switch {
		case args["kind"] == "item" && args["id"] == "environment" && folder != "":
			title = "运行环境"
		case args["kind"] == "button" && args["id"] == "info":
			title = "系统信息"
		default:
			return fail(-32602, "Invalid params")
		}
		text := fmt.Sprintf("系统  %s\n架构  %s\n逻辑处理器  %d\nGo  %s", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version())
		if folder != "" {
			text += "\n工作区  " + folder
		}
		reply["result"] = map[string]string{"title": title, "text": text}
	default:
		return fail(-32601, "Method not found")
	}
	return reply
}

func serve(in io.Reader, out io.Writer) error {
	scanner, encoder := bufio.NewScanner(in), json.NewEncoder(out)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		if response := handle(scanner.Bytes(), scanner, encoder); response != nil {
			if err := encoder.Encode(response); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func main() {
	if err := serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

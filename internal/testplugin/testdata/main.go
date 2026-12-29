// One binary serves the test protocols, selected by executable name.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var version string

func main() {
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	workspace, ok := os.LookupEnv("APLA_WORKSPACE")
	if !ok {
		workspace = "unset"
	}
	in := bufio.NewScanner(os.Stdin)
	switch name {
	case "blocked":
		os.WriteFile("pid", []byte(fmt.Sprint(os.Getpid())), 0600)
		time.Sleep(time.Minute)
	case "ready", "cat":
		if name == "ready" {
			fmt.Print("ready")
		}
		io.Copy(os.Stdout, os.Stdin)
	case "workspace":
		fmt.Print(workspace)
		in.Scan()
	case "wait":
		in.Scan()
	case "echo":
		for in.Scan() {
			fmt.Println(workspace + ":" + in.Text())
		}
	case "pid":
		fmt.Println(os.Getpid())
		for in.Scan() {
			fmt.Println(os.Getpid(), workspace, in.Text())
		}
	case "noop":
	case "fail":
		os.Exit(1)
	case "resident":
		out := json.NewEncoder(os.Stdout)
		for in.Scan() {
			var req struct {
				ID     int
				Method string
			}
			if json.Unmarshal(in.Bytes(), &req) != nil {
				os.Exit(14)
			}
			var result any = map[string]any{"pid": os.Getpid(), "workspace": workspace, "sequence": req.ID}
			switch req.Method {
			case "plugin.initialize":
				result = map[string]any{"methods": []string{"probe", "probe.poll", "crash"}}
			case "crash":
				os.Exit(42)
			}
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
	case "test", "ok", "where", "info", "inspect", "system", "tabs":
		if name == "test" {
			if os.Getenv("APLA_TEST_SECRET") != "" {
				os.Exit(9)
			}
			os.WriteFile("received", []byte(workspace), 0600)
		}
		rpc(in, name, workspace)
	default:
		os.WriteFile("ran", []byte(version), 0600)
	}
}

func rpc(in *bufio.Scanner, name, workspace string) {
	out := json.NewEncoder(os.Stdout)
	if !in.Scan() {
		return
	}
	methods := []string{name}
	if name == "tabs" {
		methods = []string{"requestTab", "tool.register", "sidebar.activate"}
	}
	if name == "system" {
		methods = []string{"info", "hostInfo", "storageDemo", "sidebar.items", "sidebar.activate", "folderDemo", "uiDemo"}
	}
	out.Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"methods": methods}})
	if !in.Scan() {
		return
	}
	call := func(id any, method, params string) json.RawMessage {
		out.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": "apla." + method, "params": json.RawMessage(params)})
		if !in.Scan() {
			os.Exit(1)
		}
		return json.RawMessage(in.Text())
	}
	var result any = 42
	switch name {
	case "tabs":
		var req struct {
			Method string
			Params json.RawMessage
		}
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			panic(err)
		}
		if req.Method == "requestTab" {
			result = call(3, "plugins.registerTab", string(req.Params))
			break
		}
		if req.Method == "tool.register" {
			var p struct{ Params struct{ Action string } }
			if err := json.Unmarshal(req.Params, &p); err != nil {
				panic(err)
			}
			if p.Params.Action == "fail" {
				out.Encode(map[string]any{"jsonrpc": "2.0", "id": 2, "error": map[string]any{"code": -32000, "message": "target refused"}})
				return
			}
			if p.Params.Action == "again" {
				result = call(4, "plugins.registerTab", `{"plugin":"caller","id":"caller","params":{}}`)
				break
			}
		}
		result = map[string]any{"workspace": workspace, "request": req.Params, "page": call(5, "layout.registerPage", `{"region":"tab","id":"tool","title":"Tool","open":true,"entry":"demo.js","source":"export default {}","methods":["requestTab"]}`)}
	case "system":
		var failure map[string]any
		result, failure = system(in.Bytes(), workspace, call)
		if failure != nil {
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": 2, "error": failure})
			return
		}
	case "info":
		result = []json.RawMessage{call(11, "workspace.current", `{"id":"other"}`), call(12, "workspace.current", "{}")}
	case "where":
		result = map[string]any{"env": workspace, "host": call(3, "workspace.current", "{}")}
	case "inspect":
		var replies []json.RawMessage
		for _, method := range []string{"workspace.current", "layout.get", "settings.get", "plugins.list", "connection.status", "notification.show"} {
			params := "{}"
			if method == "notification.show" {
				params = `{"message":"hello"}`
			}
			replies = append(replies, call(method, method, params))
		}
		result = replies
	}
	out.Encode(map[string]any{"jsonrpc": "2.0", "id": 2, "result": result})
}

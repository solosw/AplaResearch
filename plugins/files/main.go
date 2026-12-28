// Command files provides the workspace editor over newline-delimited JSON-RPC.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"unicode/utf8"
)

const maxMessage = 1 << 20

var methods = []string{"sidebar.activate", "files.list", "files.read", "files.write", "files.create", "files.copy", "files.rename", "files.delete", "files.search"}

func registerPage(in *bufio.Scanner, out io.Writer) error {
	const id = "files-page"
	err := json.NewEncoder(out).Encode(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "apla.layout.registerPage",
		"params": map[string]any{"id": "files", "title": "文件", "kind": "editor", "open": true},
	})
	if err != nil || !in.Scan() {
		return errors.New("注册文件页时与宿主的连接中断")
	}
	var reply struct {
		Version                string `json:"jsonrpc"`
		ID                     string
		Method, Params, Result json.RawMessage
		Error                  *struct{ Message string }
	}
	var result struct{ OK bool }
	if json.Unmarshal(in.Bytes(), &reply) == nil && reply.Version == "2.0" && reply.ID == id && reply.Method == nil && reply.Params == nil {
		if reply.Error != nil && reply.Result == nil {
			return fmt.Errorf("注册文件页失败：%s", reply.Error.Message)
		}
		if reply.Error == nil && json.Unmarshal(reply.Result, &result) == nil && result.OK {
			return nil
		}
	}
	return errors.New("宿主未确认文件页注册成功")
}

type params struct {
	Path, To, Revision, Query string
	Text                      *string
	Dir                       *bool
	ID, Kind                  string
	Folder                    *string
}

// encoding/json replaces unpaired UTF-16 surrogates with U+FFFD. Reject
// those escapes before decoding to avoid silently changing paths or edits.
func validJSONText(line []byte) bool {
	if !utf8.Valid(line) || !json.Valid(line) {
		return false
	}
	for {
		i := bytes.IndexByte(line, '\\')
		if i < 0 {
			return true
		}
		line = line[i+1:]
		if line[0] != 'u' {
			line = line[1:]
			continue
		}
		code, _ := strconv.ParseUint(string(line[1:5]), 16, 16)
		line = line[5:]
		if code < 0xd800 || code > 0xdfff {
			continue
		}
		if code >= 0xdc00 || len(line) < 6 || line[0] != '\\' || line[1] != 'u' {
			return false
		}
		low, _ := strconv.ParseUint(string(line[2:6]), 16, 16)
		if low < 0xdc00 || low > 0xdfff {
			return false
		}
		line = line[6:]
	}
}

func handle(line []byte, in *bufio.Scanner, out io.Writer) []byte {
	var req struct {
		Version string `json:"jsonrpc"`
		ID      json.RawMessage
		Method  string
		Params  json.RawMessage
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": nil}
	fail := func(code int, message string) []byte {
		delete(reply, "result")
		reply["error"] = map[string]any{"code": code, "message": message}
		b, _ := json.Marshal(reply)
		if len(b) >= maxMessage {
			reply["error"] = map[string]any{"code": code, "message": "错误信息超过 1 MiB，无法完整返回。"}
			b, _ = json.Marshal(reply)
		}
		return b
	}
	if !validJSONText(line) {
		return fail(-32700, "请求必须是有效的 UTF-8 JSON")
	}
	if json.Unmarshal(line, &req) != nil || req.Version != "2.0" || req.Method == "" {
		return fail(-32600, "无效的 JSON-RPC 请求")
	}
	if req.ID == nil {
		return nil
	}
	if len(req.ID) > 128 || req.ID[0] == '{' || req.ID[0] == '[' || req.ID[0] == 't' || req.ID[0] == 'f' {
		return fail(-32600, "无效的请求编号")
	}
	reply["id"] = req.ID
	if req.Method != "plugin.initialize" && !slices.Contains(methods, req.Method) {
		return fail(-32601, "未注册此方法")
	}
	var p params
	if req.Params != nil && (req.Params[0] != '{' || json.Unmarshal(req.Params, &p) != nil) {
		return fail(-32602, "参数格式错误")
	}
	workspace := os.Getenv("APLA_WORKSPACE")
	switch req.Method {
	case "plugin.initialize":
		reply["result"] = map[string]any{"methods": methods}
	case "sidebar.activate":
		if p.ID != "files" || p.Kind != "button" || p.Folder == nil || *p.Folder != workspace {
			return fail(-32602, "无效的文件按钮或工作区")
		}
		if err := registerPage(in, out); err != nil {
			return fail(-32000, err.Error())
		}
		reply["result"] = map[string]string{"title": "文件", "text": "已打开文件编辑器。"}
	default:
		if !filepath.IsAbs(workspace) {
			return fail(-32000, "请先打开工作目录，再使用文件功能。")
		}
		root, err := os.OpenRoot(workspace)
		if err != nil {
			return fail(-32000, "无法打开工作目录，请检查路径和权限。")
		}
		defer root.Close()
		result, err := execute(root, req.Method, p)
		if err != nil {
			return fail(-32000, err.Error())
		}
		reply["result"] = result
	}
	b, err := json.Marshal(reply)
	if err != nil || len(b) >= maxMessage {
		return fail(-32000, "结果编码后超过 1 MiB，无法完整返回。")
	}
	return b
}

func serve(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	// Incoming text may expand sixfold during JSON escaping in the host.
	scanner.Buffer(nil, 4<<20)
	for scanner.Scan() {
		if reply := handle(scanner.Bytes(), scanner, out); reply != nil {
			if _, err := out.Write(append(reply, '\n')); err != nil {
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

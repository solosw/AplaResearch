package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"aplaresearch/internal/state"
)

// The core supplies the caller and path. A plugin can only choose the scope
// of its own state on the machine where its process runs.
func pluginStorage(ctx context.Context, dir, id, workspace, method string, params json.RawMessage) (json.RawMessage, error) {
	var args map[string]json.RawMessage
	if json.Unmarshal(params, &args) != nil {
		return nil, errors.New("存储参数必须是 JSON 对象")
	}
	var scope, key string
	if json.Unmarshal(args["scope"], &scope) != nil || (scope != "global" && scope != "workspace") {
		return nil, errors.New("scope 必须是 global 或 workspace")
	}
	if scope == "global" {
		workspace = ""
	} else if workspace == "" {
		return nil, errors.New("请先打开工作区，或使用 global 存储")
	}
	if method == "apla.storage.keys" {
		if len(args) != 1 {
			return nil, errors.New("keys 只接受 scope")
		}
		keys, err := state.Keys(ctx, dir, id, workspace)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string][]string{"keys": keys})
	}
	if json.Unmarshal(args["key"], &key) != nil || strings.TrimSpace(key) == "" || len(key) > 256 || strings.ContainsRune(key, 0) {
		return nil, errors.New("key 必须是 1 至 256 字节的非空白字符串，不能包含空字符")
	}
	if method != "apla.storage.set" && len(args) != 2 {
		return nil, errors.New("只接受 scope 和 key")
	}
	switch method {
	case "apla.storage.get":
		value, found, err := state.Get(ctx, dir, id, workspace, key)
		if err != nil {
			return nil, err
		}
		if !found {
			return json.RawMessage(`{"found":false}`), nil
		}
		return json.Marshal(map[string]any{"found": true, "value": value})
	case "apla.storage.set":
		value := args["value"]
		if len(args) != 3 || len(value) == 0 || len(value) > 256<<10 {
			return nil, errors.New("set 只接受 scope、key 和不超过 256 KiB 的 JSON value")
		}
		if err := state.Set(ctx, dir, id, workspace, key, value); err != nil {
			return nil, err
		}
	case "apla.storage.delete":
		if err := state.Delete(ctx, dir, id, workspace, key); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("未知的插件存储方法")
	}
	return json.RawMessage(`{"ok":true}`), nil
}

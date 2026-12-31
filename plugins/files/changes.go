package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	"github.com/solosw/AplaResearch/sdk"
)

//go:embed seti.css
var setiCSS string

//go:embed changes.js
var changesPage string

var changesJS = func() string {
	css, _ := json.Marshal(setiCSS)
	return "const setiCSS = " + string(css) + ";\n" + changesPage
}()

// Keep externally supplied patches separate from the workspace Git view.
// These pages receive data only and have no filesystem or Git methods.
func openChanges(in *bufio.Scanner, out io.Writer, method string, raw json.RawMessage) (any, error) {
	invalid := errors.New("文件变更仅接受当前工作区的相对路径")
	if method == "files.register" {
		var request struct {
			Caller string
			Params json.RawMessage
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if len(raw) > 128<<10 || dec.Decode(&request) != nil || !sdk.ValidPluginID(request.Caller) || request.Caller == "files" {
			return nil, invalid
		}
		raw = request.Params
		var kind struct{ Kind string }
		if json.Unmarshal(raw, &kind) == nil && kind.Kind == "patch" {
			var patch struct {
				Kind, Group, Path string
				Diff              *string
				Binary, Truncated bool
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if dec.Decode(&patch) != nil || patch.Diff == nil || !validGitPath(patch.Path) || len(patch.Group) != 24 || patch.Binary && *patch.Diff != "" {
				return nil, errors.New("无效的只读差异")
			}
			if _, err := hex.DecodeString(patch.Group); err != nil {
				return nil, errors.New("无效的差异分组")
			}
			digest := sha256.Sum256([]byte(request.Caller + "/" + patch.Group))
			data := map[string]any{"caller": request.Caller, "path": patch.Path, "diff": *patch.Diff, "binary": patch.Binary, "truncated": patch.Truncated}
			return registerChanges(in, out, map[string]any{
				"id": "patch-" + hex.EncodeToString(digest[:12]), "title": "差异快照 · " + patch.Group[:6], "titleEn": "Diff snapshot · " + patch.Group[:6],
				"source": "const snapshotMode = true;\n" + changesJS, "methods": []string{"files.take"}, "data": data,
			})
		}
	}
	if len(raw) > 8192 {
		return nil, invalid
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil || args == nil {
		return nil, invalid
	}
	if method == "files.register" {
		var kind string
		if json.Unmarshal(args["kind"], &kind) != nil || kind != "changes" {
			return nil, invalid
		}
		delete(args, "kind")
	}
	var path string
	if len(args) > 0 && (len(args) != 1 || string(args["path"]) == "null" || json.Unmarshal(args["path"], &path) != nil || path != "" && !validGitPath(path)) {
		return nil, invalid
	}
	return registerChanges(in, out, map[string]any{
		"id": "changes", "title": "文件变更", "titleEn": "File Changes",
		"source": changesJS, "methods": []string{"files.changes", "files.take"}, "data": map[string]string{"path": path},
	})
}

func registerChanges(in *bufio.Scanner, out io.Writer, page map[string]any) (any, error) {
	const register = "apla.layout.registerPage"
	page["entry"], page["region"], page["open"] = "changes.js", "tab", true
	if err := json.NewEncoder(out).Encode(map[string]any{"jsonrpc": "2.0", "id": register, "method": register, "params": page}); err != nil {
		return nil, err
	}
	var reply struct {
		JSONRPC, ID string
		Result      struct{ OK bool }
		Error       *struct{ Message string }
	}
	if !in.Scan() || json.Unmarshal(in.Bytes(), &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != register || !reply.Result.OK {
		if reply.Error != nil {
			return nil, errors.New(reply.Error.Message)
		}
		return nil, errors.New("桌面未确认打开文件变更")
	}
	return map[string]bool{"ok": true}, nil
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"aplaresearch/internal/rpc"
)

func TestSystemPlugin(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "system")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if output, err := exec.CommandContext(t.Context(), "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, output)
	}
	var got struct {
		OS, Arch, Go string
		CPUs         int
	}
	err := rpc.Call(t.Context(), exe, dir, filepath.Join(dir, "system.log"), "", "info", struct{}{}, &got)
	if err != nil {
		t.Fatal(err)
	}
	if got.OS != runtime.GOOS || got.Arch != runtime.GOARCH || got.Go != runtime.Version() || got.CPUs != runtime.NumCPU() {
		t.Fatalf("unexpected info: %+v", got)
	}
	t.Run("hostInfo", func(t *testing.T) {
		const workspace = `{"folders":["/example"]}`
		const layout = `{"left":true,"right":false}`
		var methods []string
		host := func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			methods = append(methods, method)
			if string(params) != "{}" {
				t.Errorf("%s params: %s", method, params)
			}
			switch method {
			case "apla.workspace.current":
				return json.RawMessage(workspace), nil
			case "apla.layout.get":
				return json.RawMessage(layout), nil
			default:
				return nil, errors.New("unexpected host method")
			}
		}
		var result map[string]json.RawMessage
		err := rpc.CallWithHost(t.Context(), exe, dir, filepath.Join(dir, "system.log"), "", "hostInfo", nil, &result, host)
		if err != nil || strings.Join(methods, ",") != "apla.workspace.current,apla.layout.get" {
			t.Fatalf("hostInfo: methods=%v err=%v", methods, err)
		}
		if len(result) != 2 || string(result["workspace"]) != workspace || string(result["layout"]) != layout {
			t.Fatalf("hostInfo result: %s", result)
		}
	})
	folder := filepath.Join(dir, "示例目录")
	var listing struct{ Items []struct{ ID, Title string } }
	if err := rpc.Call(t.Context(), exe, dir, filepath.Join(dir, "system.log"), "", "sidebar.items", map[string]string{"folder": folder}, &listing); err != nil || len(listing.Items) != 1 || listing.Items[0].ID != "environment" || listing.Items[0].Title != "运行环境" {
		t.Fatalf("items: %+v %v", listing, err)
	}
	for _, tc := range []struct{ kind, id, folder, title string }{
		{"button", "info", "", "系统信息"},
		{"item", listing.Items[0].ID, folder, "运行环境"},
		{"item", "info", folder, ""},
		{"item", "environment", "", ""},
	} {
		var result struct{ Title, Text string }
		params := map[string]string{"folder": tc.folder, "id": tc.id, "kind": tc.kind}
		err := rpc.Call(t.Context(), exe, dir, filepath.Join(dir, "system.log"), "", "sidebar.activate", params, &result)
		if tc.title == "" {
			if err == nil || !strings.Contains(err.Error(), "-32602") {
				t.Fatalf("invalid activation: %+v %v", tc, err)
			}
			continue
		}
		if err != nil || result.Title != tc.title || !strings.Contains(result.Text, runtime.Version()) || !strings.Contains(result.Text, tc.folder) {
			t.Fatalf("activation: %+v %v", result, err)
		}
	}
}

func TestHostInfoError(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"hostInfo"}
{"jsonrpc":"2.0","id":"ws-1","result":{}}
{"jsonrpc":"2.0","id":"layout-1","error":{"code":-32000,"message":"denied"}}
`)
	var out bytes.Buffer
	if err := serve(in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var reply struct {
		ID    int
		Error struct {
			Code    int
			Message string
		}
	}
	if len(lines) != 3 || json.Unmarshal([]byte(lines[2]), &reply) != nil || reply.ID != 2 ||
		reply.Error.Code != -32000 || !strings.Contains(reply.Error.Message, "apla.layout.get: RPC error -32000: denied") {
		t.Fatalf("responses: %s", out.String())
	}
}

func TestProtocolErrors(t *testing.T) {
	in := strings.NewReader(`invalid
{"jsonrpc":"1.0","id":1,"method":"info"}
{"jsonrpc":"2.0","id":2,"method":"unknown"}
{"jsonrpc":"2.0","id":3,"method":"info","params":{"arg":1}}
{"jsonrpc":"2.0","method":"info"}
`)
	var out bytes.Buffer
	if err := serve(in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("responses: %s", out.String())
	}
	for i, code := range []int{-32700, -32600, -32601, -32602} {
		var msg struct {
			Version string `json:"jsonrpc"`
			Error   struct{ Code int }
		}
		if err := json.Unmarshal([]byte(lines[i]), &msg); err != nil || msg.Version != "2.0" || msg.Error.Code != code {
			t.Errorf("response %d: %s", i, lines[i])
		}
	}
}

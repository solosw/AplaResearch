package main

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Test the assembled native entry with a missing executable in an existing
// runtime directory. Exercise startup, page binding and cleanup offline.
func TestPackage(t *testing.T) {
	path := os.Getenv("APLA_BROWSER_ZIP")
	if path == "" {
		t.Skip("set APLA_BROWSER_ZIP to test the assembled plugin")
	}
	platform, _, err := runtimeTarget(runtime.GOOS + "/" + runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	zipFile, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zipFile.Close()
	root := t.TempDir()
	exe := "browser"
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	f, err := zipFile.Open("bin/" + runtime.GOOS + "-" + runtime.GOARCH + "/" + exe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	binary := filepath.Join(root, exe)
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "runtime", "chrome-"+platform), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "APLA_WORKSPACE="+root)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { input.Close(); cmd.Wait() }()
	enc := json.NewEncoder(input)
	scanner := bufio.NewScanner(output)
	scanner.Buffer(nil, 1<<20)
	id := 0
	call := func(method string, args fields, out any) {
		t.Helper()
		id++
		if err := enc.Encode(fields{"jsonrpc": "2.0", "id": id, "method": method, "params": args}); err != nil {
			t.Fatal(err)
		}
		for scanner.Scan() {
			var msg struct {
				Method string
				ID     any
				Result json.RawMessage
				Error  *struct{ Message string }
			}
			if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
				t.Fatal(err)
			}
			if msg.Method == "apla.layout.registerPage" {
				enc.Encode(fields{"jsonrpc": "2.0", "id": msg.ID, "result": fields{"ok": true}})
				continue
			}
			if msg.Error != nil {
				t.Fatal(method, msg.Error.Message)
			}
			if out != nil {
				if err := json.Unmarshal(msg.Result, out); err != nil {
					t.Fatal(err)
				}
			}
			return
		}
		t.Fatal("plugin ended unexpectedly", scanner.Err())
	}
	call("plugin.initialize", fields{}, nil)
	call("browser.open", fields{}, nil)
	var start startup
	call("browser.start", fields{}, &start)
	params := fields{"session": start.Session}
	defer call("browser.close", params, nil)
	var alive bool
	call("browser.ping", params, &alive)
	if !alive {
		t.Fatal("missing worker")
	}
	var state result
	call("browser.poll", params, &state)
	// This fixture has a broken runtime. A failed launch revokes the initial permission.
	if state.Error != "" && state.Mode != "off" || state.Error == "" && state.Mode != "control" {
		t.Fatal("unexpected MCP mode", state.Mode, state.Error)
	}
	m := exec.CommandContext(ctx, start.Command, "--mcp", start.Binding)
	m.Dir = root
	m.Stderr = os.Stderr
	client, err := mcp.NewClient(&mcp.Implementation{Name: "package-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: m}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != len(browserTools) {
		t.Fatal("tools", err)
	}
	res, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "browser_reload", Arguments: fields{}})
	if err != nil || !res.IsError {
		t.Fatal("unapproved page", err)
	}
}

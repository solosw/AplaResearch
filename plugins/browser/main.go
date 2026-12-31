package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/solosw/AplaResearch/sdk"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

//go:embed page.js
var pageJS string

var pageMethods = []string{"browser.start", "browser.poll", "browser.action", "browser.ping", "browser.close"}

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "--session":
		err = pluginworker.Run("browser", "browser", pluginworker.Lease{Idle: 2 * time.Minute}, serveTab)
	case len(os.Args) == 3 && os.Args[1] == "--mcp":
		err = runMCP(os.Args[2])
	case len(os.Args) == 1:
		err = sdk.Serve(methods())
	default:
		err = errors.New("invalid browser arguments")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func methods() sdk.Methods {
	m := sdk.Methods{"browser.open": func(host *sdk.Host, _ json.RawMessage) (any, error) {
		var ack struct{ OK bool }
		err := host.Call("apla.layout.registerPage", map[string]any{
			"id": "browser-" + rand.Text(), "title": "浏览器", "entry": "page.js", "source": pageJS, "region": "tab", "open": true, "methods": pageMethods,
		}, &ack)
		if err != nil {
			return nil, err
		}
		if !ack.OK {
			return nil, &sdk.Error{Code: -32000, Message: "注册浏览器标签失败"}
		}
		return ack, nil
	}}
	for _, method := range pageMethods {
		m[method] = func(_ *sdk.Host, raw json.RawMessage) (any, error) {
			var p action
			workspace := os.Getenv("APLA_WORKSPACE")
			if !filepath.IsAbs(workspace) || json.Unmarshal(raw, &p) != nil || p.Folder != "" && p.Folder != workspace {
				return nil, &sdk.Error{Code: -32602, Message: "浏览器参数或工作区无效"}
			}
			if method == "browser.start" {
				var r startup
				if err := pluginworker.Start(os.Environ(), nil, &r, "--session"); err != nil {
					return nil, &sdk.Error{Code: -32000, Message: err.Error()}
				}
				return r, nil
			}
			resp, err := exchange(p.Session, request{Method: method, Owner: os.Getenv("APLA_OWNER"), Workspace: workspace, Params: p})
			if method == "browser.ping" {
				return err == nil, nil
			}
			if err != nil {
				return nil, &sdk.Error{Code: -32000, Message: err.Error()}
			}
			return resp, nil
		}
	}
	return m
}

// Command gitforge hosts the GitForge renderer and Git backend in AplaResearch.
package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/solosw/AplaResearch/plugins/gitforge/backend"
	"github.com/solosw/AplaResearch/sdk"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	workspace := os.Getenv("APLA_WORKSPACE")
	j := newJobs(ctx, workspace)
	err := sdk.Serve(methods(j, workspace))
	cancel()
	j.running.Wait()
	if err != nil {
		os.Exit(1)
	}
}

var pageMethods = []string{"gitforge.repositories", "gitforge.call", "gitforge.result", "gitforge.cancel"}

func failure(message string) error { return &sdk.Error{Code: -32000, Message: message} }

func methods(jobs *jobs, workspace string) sdk.Methods {
	return sdk.Methods{
		"sidebar.activate": func(host *sdk.Host, raw json.RawMessage) (any, error) {
			var p struct{ Kind, ID, Folder string }
			if json.Unmarshal(raw, &p) != nil || p.Kind != "button" || p.ID != "gitforge" || !filepath.IsAbs(workspace) || p.Folder != workspace {
				return nil, failure("请先打开工作区文件夹")
			}
			page := map[string]any{"id": "gitforge", "title": "Git", "region": "tab", "kind": "html", "open": true, "entry": "static/index.html", "methods": pageMethods}
			var ack struct{ OK bool }
			if err := host.Call("apla.layout.registerPage", page, &ack); err != nil {
				return nil, err
			}
			if !ack.OK {
				return nil, failure("工作台未打开 Git 页面")
			}
			return map[string]string{"title": "Git", "text": "已打开 GitForge"}, nil
		},
		"gitforge.repositories": func(_ *sdk.Host, raw json.RawMessage) (any, error) {
			var params map[string]json.RawMessage
			if json.Unmarshal(raw, &params) != nil || params == nil || len(params) != 0 {
				return nil, failure("仓库发现仅接受空对象")
			}
			list, err := backend.DiscoverRepositories(jobs.ctx, workspace)
			if err != nil {
				return nil, failure(err.Error())
			}
			return list, nil
		},
		"gitforge.call": func(_ *sdk.Host, raw json.RawMessage) (any, error) {
			var req backend.Request
			if json.Unmarshal(raw, &req) != nil || req.Command == "" {
				return nil, failure("Git 请求无效")
			}
			path, err := backend.RepositoryPath(workspace, req.Path)
			if err != nil {
				return nil, failure(err.Error())
			}
			return jobs.start(func(ctx context.Context) (any, error) { return backend.Call(ctx, path, req) })
		},
		"gitforge.result": jobs.result,
		"gitforge.cancel": jobs.cancel,
	}
}

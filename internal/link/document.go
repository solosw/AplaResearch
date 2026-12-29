package link

import (
	"context"
	"encoding/json"
	"errors"
)

// DocumentCopy is a desktop-only operation. Its result must never be returned
// to the requesting plugin or WebView.
func (c *Client) DocumentCopy(ctx context.Context, id, version, path string) ([]byte, error) {
	workspace, ok := WorkspaceFromContext(ctx)
	if !ok || workspace == "" || id == "" || version == "" {
		return nil, errors.New("文档请求缺少工作区或插件版本")
	}
	rep, _, err := c.exchange(ctx, Request{Op: "workspace.document", ID: id, PluginVersion: version, Workspace: &workspace, Path: path})
	if err != nil {
		return nil, err
	}
	var data []byte
	if json.Unmarshal(rep.Result, &data) != nil || data == nil {
		return nil, errors.New("远程文档响应无效")
	}
	return data, nil
}

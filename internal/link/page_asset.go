package link

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/solosw/AplaResearch/sdk/webasset"
)

const PageAssetOp = "page.asset"

// PageAsset reads a single packaged resource for the desktop's bound page.
// The independent stream carries raw bytes, not a base64 plugin RPC result.
func (c *Client) PageAsset(ctx context.Context, id, version, name string) ([]byte, error) {
	workspace, ok := WorkspaceFromContext(ctx)
	if !ok || workspace == "" || id == "" || version == "" || !webasset.Valid(name) {
		return nil, errors.New("无效的页面资源请求")
	}
	rep, stream, err := c.exchange(ctx, Request{Op: PageAssetOp, ID: id, PluginVersion: version, Workspace: &workspace, Path: name})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var size *int
	if rep.Snapshot != nil || rep.ArchiveReady || json.Unmarshal(rep.Result, &size) != nil || size == nil || *size < 0 || *size > webasset.MaxSize {
		return nil, errors.New("页面资源长度无效")
	}
	data := make([]byte, *size)
	_, err = io.ReadFull(stream, data)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

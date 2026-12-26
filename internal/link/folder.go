package link

import (
	"context"
	"encoding/json"
)

// Directory paths belong to the connected core. Parent is empty at a root.
type Directory struct {
	Path, Parent string
	Folders      []string
}

// Browse starts at the core's desktop or home if path is empty.
func (c *Client) Browse(ctx context.Context, path string) (Directory, error) {
	var dir Directory
	rep, _, err := c.exchange(ctx, Request{Op: "workspace.browse", Path: path})
	if err == nil {
		err = json.Unmarshal(rep.Result, &dir)
	}
	return dir, err
}

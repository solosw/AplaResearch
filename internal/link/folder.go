package link

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Directory paths belong to the connected core. Parent is empty at a root.
type Directory struct {
	Path, Parent string
	Folders      []string
}

// ValidWorkspaceName accepts one directory name, never a path or drive prefix.
func ValidWorkspaceName(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) &&
		strings.TrimSpace(name) == name && !strings.ContainsAny(name, "/\\:") && strings.IndexFunc(name, unicode.IsControl) == -1
}

// CreateWorkspaceFolder creates one directory without changing the active session.
func (c *Client) CreateWorkspaceFolder(ctx context.Context, parent, name string) (string, error) {
	data, err := json.Marshal(name)
	if err != nil {
		return "", err
	}
	rep, _, err := c.exchange(ctx, Request{Op: "workspace.create", Path: parent, Params: data})
	var path string
	if err == nil {
		err = json.Unmarshal(rep.Result, &path)
	}
	return path, err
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

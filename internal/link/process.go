package link

import (
	"context"
	"encoding/json"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

type ProcessInfo struct {
	pluginworker.Info
	CanStop bool
}

func (c *Client) Processes(ctx context.Context, id string) ([]ProcessInfo, error) {
	rep, _, err := c.exchange(ctx, Request{Op: "processes", ID: id})
	if err != nil {
		return nil, err
	}
	var out []ProcessInfo
	err = json.Unmarshal(rep.Result, &out)
	return out, err
}

func (c *Client) StopProcess(ctx context.Context, id, instance string) error {
	_, _, err := c.exchange(ctx, Request{Op: "process.stop", ID: id, Path: instance})
	return err
}

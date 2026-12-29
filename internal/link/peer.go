package link

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/yamux"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

func longLived(op string) bool {
	return op == "stream" || op == "pin" || op == "peer.open" || op == "peer.attach"
}

// OpenPeer starts the installed peer entry without a workspace or host callbacks.
func (c *Client) OpenPeer(ctx context.Context, id, version string, params json.RawMessage) (net.Conn, error) {
	if id == "" || version == "" || len(params) > 2048 || !utf8.Valid(params) || !json.Valid(params) {
		return nil, errors.New("对等插件请求无效")
	}
	// A JSON string preserves the approved bytes, including whitespace and escapes.
	encoded, _ := json.Marshal(string(params))
	_, conn, err := c.exchange(ctx, Request{Op: "peer.open", ID: id, PluginVersion: version, Params: encoded})
	return conn, err
}

// AttachPeer reserves a one-use IPC socket on the explicitly bound workspace's core.
func (c *Client) AttachPeer(ctx context.Context, id, version string) (net.Conn, sshchannel.Ticket, error) {
	var ticket sshchannel.Ticket
	workspace, ok := WorkspaceFromContext(ctx)
	if !ok || workspace == "" || id == "" || version == "" {
		return nil, ticket, errors.New("对等插件通道缺少工作区或插件版本")
	}
	rep, conn, err := c.exchange(ctx, Request{Op: "peer.attach", ID: id, PluginVersion: version, Workspace: &workspace})
	if err != nil {
		return nil, ticket, err
	}
	if json.Unmarshal(rep.Result, &ticket) != nil || !ticket.Valid() {
		conn.Close()
		return nil, sshchannel.Ticket{}, errors.New("对等插件通道票据无效")
	}
	return conn, ticket, nil
}

// FIN can be stuck behind unread bytes when a worker stops reading, or while
// waiting for IPC authentication. Cancel the stream's task out of band too.
func (c *Client) watchPeer(ctx context.Context, stream *yamux.Stream) func() {
	cancel := sync.OnceFunc(func() {
		stream.SetDeadline(time.Now())
		stream.Close()
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			id, _ := json.Marshal(stream.StreamID())
			c.exchange(ctx, Request{Op: "peer.cancel", Params: id})
		}()
	})
	stop := context.AfterFunc(ctx, cancel)
	return func() { stop(); cancel() }
}

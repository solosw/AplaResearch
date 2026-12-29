package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
)

func validatePeer(req link.Request, workspace string) (string, error) {
	invalid := errors.New("对等插件通道参数无效")
	if req.PluginVersion == "" || req.Method != "" || req.Path != "" || req.HostCalls || req.Enabled || len(req.Activation) != 0 {
		return "", invalid
	}
	if req.Op == "peer.attach" {
		if req.Workspace == nil || workspace == "" || *req.Workspace != workspace || string(req.Params) != "null" {
			return "", invalid
		}
		return "", nil
	}
	var raw string
	var object map[string]json.RawMessage
	if req.Workspace != nil || json.Unmarshal(req.Params, &raw) != nil || len(raw) > 2048 || json.Unmarshal([]byte(raw), &object) != nil || len(object) == 0 {
		return "", invalid
	}
	return raw, nil
}

// Stream IDs are unique within this authenticated desktop connection. No
// other session's tasks or ordinary plugin calls can be canceled this way.
func (srv *server) cancelPeer(stream net.Conn, req link.Request) error {
	var id uint32
	if json.Unmarshal(req.Params, &id) != nil || id == 0 {
		return errors.New("无效的对等插件通道标识")
	}
	srv.mu.Lock()
	for task := range srv.tasks {
		if task.peerID == id {
			task.cancel()
			break
		}
	}
	srv.mu.Unlock()
	return link.Write(stream, link.Reply{})
}

func attachPeer(ctx context.Context, stream net.Conn) error {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	ticket := sshchannel.NewTicket(ln.Addr().(*net.TCPAddr).Port)
	data, _ := json.Marshal(ticket)
	deadline := time.Now().Add(10 * time.Second)
	ln.SetDeadline(deadline)
	if link.Write(stream, link.Reply{Result: data}) != nil {
		return nil
	}
	// From this point on even error frames would corrupt the byte stream.
	conn, err := ln.AcceptTCP()
	if err != nil {
		return nil
	}
	ln.Close()
	defer conn.Close()
	interrupt := context.AfterFunc(ctx, func() { conn.Close(); stream.SetDeadline(time.Now()) })
	defer interrupt()
	conn.SetDeadline(deadline)
	if !ticket.Authenticate(conn) {
		return nil
	}
	conn.SetDeadline(time.Time{})
	stream.SetDeadline(time.Time{})
	if ctx.Err() != nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(conn, stream)
		conn.Close()
	}()
	io.Copy(stream, conn)
	stream.SetReadDeadline(time.Now())
	conn.Close()
	<-done
	return nil
}

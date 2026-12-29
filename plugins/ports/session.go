package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

type panelInfo struct {
	Session string `json:"session"`
	Host    string `json:"host"`
}

var sessionID = regexp.MustCompile("^[A-Z2-7]{26}$")

type endpoint struct {
	Port              int
	Workspace, Secret string
}

type panelRequest struct {
	Method, Secret, Owner string
	Params                json.RawMessage
}

type panelReply struct {
	Result json.RawMessage
	Error  string
}

// Resolve the private endpoint from this plugin's own data directory. Only
// the random session ID travels through the page, even after RPC recycling.
func sendPanel(workspace, session, method string, args map[string]json.RawMessage) (json.RawMessage, error) {
	var addr endpoint
	raw, err := os.ReadFile(session + ".json")
	if errors.Is(err, os.ErrNotExist) {
		if method == "ports.ping" || method == "ports.close" {
			return json.RawMessage("false"), nil
		}
		return nil, errors.New("端口映射会话已关闭，请重新打开面板")
	}
	if err != nil || json.Unmarshal(raw, &addr) != nil || addr.Workspace != workspace || !sessionID.MatchString(addr.Secret) {
		return nil, errors.New("端口映射会话无效或不属于当前工作区")
	}
	conn, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(addr.Port), time.Second)
	if err != nil {
		return nil, errors.New("端口映射会话已断开，请重新打开面板")
	}
	params, _ := json.Marshal(args)
	req := panelRequest{method, addr.Secret, os.Getenv("APLA_OWNER"), params}
	var reply panelReply
	if err := pluginworker.Exchange(conn, req, &reply, 256<<10); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	return reply.Result, nil
}

func runPanel(w *pluginworker.Worker) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	id, secret := rand.Text(), rand.Text()
	addr := endpoint{listener.Addr().(*net.TCPAddr).Port, os.Getenv("APLA_WORKSPACE"), secret}
	file, err := os.OpenFile(id+".json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := errors.Join(json.NewEncoder(file).Encode(addr), file.Close()); err != nil {
		return err
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	if err := pluginworker.Ready(panelInfo{id, host}); err != nil {
		return err
	}
	defer context.AfterFunc(w.Context(), func() { listener.Close() })()
	forwards := newPortForwards()
	forwards.savedDir = workspaceMappings(addr.Workspace)
	defer forwards.Close()
	// Mutations complete synchronously. SSH setup itself is asynchronous.
	for {
		conn, err := listener.Accept()
		if err != nil {
			if w.Context().Err() != nil {
				return nil
			}
			return err
		}
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		var req panelRequest
		if json.NewDecoder(io.LimitReader(conn, 16<<10)).Decode(&req) != nil || req.Secret != secret {
			conn.Close()
			continue
		}
		var reply panelReply
		closing := req.Method == "ports.close"
		if !w.Accept(req.Owner, closing) {
			reply.Error = "端口映射已由其他连接接管或正在关闭"
		} else if closing || req.Method == "ports.ping" {
			if closing {
				forwards.Close()
			}
			reply.Result = json.RawMessage("true")
		} else {
			reply.Result, err = forwards.Call(w.Context(), req.Method, req.Params)
			if err != nil {
				reply.Error = err.Error()
			}
		}
		json.NewEncoder(conn).Encode(reply)
		conn.Close()
		if closing && reply.Error == "" {
			return nil
		}
	}
}

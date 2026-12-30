package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

// The RPC process can be recycled. Only the document worker owns ACP pipes.
type endpoint struct {
	Port  int
	Token string
}
type request struct {
	Token, Method, Owner string
	Params               params
}
type response struct {
	Result json.RawMessage
	Error  string
}

func endpointFile(workspace, id string) string {
	return fmt.Sprintf(".chat-%x", sha256.Sum256([]byte(workspace+"\x00"+id)))
}

func relay(workspace, method string, p params) (any, error) {
	if len(p.Window) < 16 || len(p.Window) > 64 {
		return nil, errors.New("缺少对话窗口标识")
	}
	// A refreshed browser or a second workbench may have the same panel ID
	// but must not consume (or reset) another document's event cursor.
	if p.Instance != "" {
		if len(p.Instance) != 32 {
			return nil, errors.New("无效的对话实例")
		}
		if _, err := hex.DecodeString(p.Instance); err != nil {
			return nil, errors.New("无效的对话实例")
		}
		p.Window = fmt.Sprintf("%x", sha256.Sum256([]byte(p.Window+"\x00"+p.Instance)))
	}
	name := endpointFile(workspace, p.Window)
	var ep endpoint
	connect := func() (net.Conn, error) {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &ep) != nil || ep.Token == "" {
			return nil, errors.New("无效的会话地址")
		}
		return net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(ep.Port), time.Second)
	}
	conn, err := connect()
	if err != nil {
		// A timeout or unreadable endpoint does not prove the worker exited.
		// Starting a replacement would orphan it and overwrite its address.
		if !os.IsNotExist(err) && !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if method == "chat.ping" {
			return false, nil
		}
		if method == "chat.poll" {
			// Only a missing worker, not a transport error, warrants replacing
			// the connection. The page may have missed the end of a turn.
			return json.RawMessage(`{"events":[],"busy":false,"dead":true,"expired":true}`), nil
		}
		if method == "chat.reset" {
			return true, nil
		}
		if method != "chat.connect" && method != "chat.send" || p.After != 0 && !validThread(p.Thread) {
			return nil, errors.New("会话已断开，请新建对话")
		}
		// Reject missing programs before spawning a session worker. The worker
		// rechecks the saved profile at launch in case another window changed it.
		if _, _, err := configuredAgent(p.Agent.Name); err != nil {
			return nil, err
		}
		p.After = 0
		var ready bool
		if err = pluginworker.Start(agentEnv(""), nil, &ready, "--session", p.Window); err != nil {
			return nil, err
		}
		if conn, err = connect(); err != nil {
			return nil, err
		}
	}
	req := request{ep.Token, method, os.Getenv("APLA_OWNER"), p}
	var reply response
	if err = pluginworker.Exchange(conn, req, &reply, 1<<20); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	return reply.Result, nil
}

const workerIdle = 15 * time.Minute
const workerLifetimeWithoutCalls = 8 * time.Hour

func (c *chat) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running != nil && c.running.busy
}

func serveSession(id string) error {
	c := &chat{workspace: os.Getenv("APLA_WORKSPACE")}
	lease := pluginworker.Lease{Idle: workerIdle, MaxBusy: workerLifetimeWithoutCalls, Busy: c.busy}
	return pluginworker.Run("acp", "acp", lease, func(w *pluginworker.Worker) error {
		c.worker = w
		return c.serve(id)
	})
}

func (c *chat) serve(id string) error {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer listener.Close()
	ep := endpoint{listener.Addr().(*net.TCPAddr).Port, rand.Text()}
	defer c.close()
	ctx := c.worker.Context()
	defer context.AfterFunc(ctx, func() { listener.Close() })()
	file := endpointFile(c.workspace, id)
	data, _ := json.Marshal(ep)
	if err = writePrivate(file, data); err != nil {
		return err
	}
	defer func() {
		if file != "" {
			os.Remove(file)
		}
	}()
	if err = pluginworker.Ready(true); err != nil {
		return err
	}
	for {
		conn, err := listener.AcceptTCP()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		closeOnStop := context.AfterFunc(ctx, func() { conn.Close() })
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		var req request
		in := io.LimitReader(conn, 1<<20)
		if json.NewDecoder(in).Decode(&req) != nil || req.Token != ep.Token || req.Params.Window != id {
			closeOnStop()
			conn.Close()
			continue
		}
		if !c.worker.Accept(req.Owner, req.Method == "chat.reset") {
			json.NewEncoder(conn).Encode(response{Error: "对话已由其他连接接管或正在关闭"})
			closeOnStop()
			conn.Close()
			continue
		}
		result, err := c.call(ctx, req.Method, req.Params)
		reply := response{}
		if err != nil {
			reply.Error = err.Error()
		} else {
			reply.Result, _ = json.Marshal(result)
		}
		// A failed first send (for example, a missing executable) never
		// created an agent. Do not leave an idle worker for an empty page.
		retire := req.Method == "chat.reset" || req.Method == "chat.ping" && result == false ||
			(req.Method == "chat.send" || req.Method == "chat.connect") && err != nil && c.running == nil
		if retire {
			// Retire the endpoint before acknowledging, so the next turn can
			// create a fresh worker without racing this worker's cleanup.
			os.Remove(file)
			file = ""
		}
		json.NewEncoder(conn).Encode(reply)
		closeOnStop()
		conn.Close()
		if retire {
			return nil
		}
	}
}

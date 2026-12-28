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
	"time"
)

// The workbench makes one short-lived plugin invocation per call. Only
// the worker for a mounted document holds its ACP pipes.
type endpoint struct {
	Port  int
	Token string
}
type request struct {
	Token, Method string
	Params        params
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
		if method == "chat.reset" {
			return true, nil
		}
		if method != "chat.connect" && method != "chat.send" || p.After != 0 && !validThread(p.Thread) {
			return nil, errors.New("会话已断开，请新建对话")
		}
		p.After = 0
		if err = startChild(nil, "--session", p.Window); err != nil {
			return nil, err
		}
		if conn, err = connect(); err != nil {
			return nil, err
		}
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err = json.NewEncoder(conn).Encode(request{ep.Token, method, p}); err != nil {
		return nil, err
	}
	var reply response
	if err = json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&reply); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	return reply.Result, nil
}

func serveSession(id string) error {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer listener.Close()
	ep := endpoint{listener.Addr().(*net.TCPAddr).Port, rand.Text()}
	c := &chat{workspace: os.Getenv("APLA_WORKSPACE")}
	defer c.close()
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
	ready()
	// Bound idle time if the user closes a host tab without resetting it.
	for {
		idle := 15 * time.Minute
		c.mu.Lock()
		if c.running != nil && c.running.busy {
			idle = 90 * time.Second
		}
		c.mu.Unlock()
		listener.SetDeadline(time.Now().Add(idle))
		conn, err := listener.AcceptTCP()
		if err != nil {
			if os.IsTimeout(err) {
				return nil
			}
			return err
		}
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		var req request
		in := io.LimitReader(conn, 1<<20)
		if json.NewDecoder(in).Decode(&req) != nil || req.Token != ep.Token || req.Params.Window != id {
			conn.Close()
			continue
		}
		result, err := c.call(context.Background(), req.Method, req.Params)
		reply := response{}
		if err != nil {
			reply.Error = err.Error()
		} else {
			reply.Result, _ = json.Marshal(result)
		}
		// A failed first send (for example, a missing executable) never
		// created an agent. Do not leave an idle worker for an empty page.
		retire := req.Method == "chat.reset" || (req.Method == "chat.send" || req.Method == "chat.connect") && err != nil && c.running == nil
		if retire {
			// Retire the endpoint before acknowledging, so the next turn can
			// create a fresh worker without racing this worker's cleanup.
			os.Remove(file)
			file = ""
		}
		json.NewEncoder(conn).Encode(reply)
		conn.Close()
		if retire {
			return nil
		}
	}
}

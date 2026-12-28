package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
)

// Client requests are scoped to one active turn. A permission from a previous
// turn must never grant access to a later request with a reused JSON-RPC ID.
type clientRequests struct {
	ctx       context.Context
	cancel    context.CancelFunc
	terminals clientTerminals
	pending   map[string]clientRequest
	waiting   map[string]bool
	results   chan map[string]any
}

type clientRequest struct {
	id  json.RawMessage
	run func() (any, error)
}

func newClientRequests(ctx context.Context) *clientRequests {
	ctx, cancel := context.WithCancel(ctx)
	return &clientRequests{ctx: ctx, cancel: cancel, pending: make(map[string]clientRequest), waiting: make(map[string]bool), results: make(chan map[string]any, 16)}
}

func (c *clientRequests) close() {
	if c != nil {
		c.cancel()
		c.terminals.close()
	}
}

func clientError(id json.RawMessage, reason string) map[string]any {
	return map[string]any{"id": id, "error": map[string]any{"code": -32000, "message": reason}}
}

func (r clientRequest) result() map[string]any {
	result, err := r.run()
	if err != nil {
		return clientError(r.id, err.Error())
	}
	return map[string]any{"id": r.id, "result": result}
}

func (c *clientRequests) request(cwd string, msg acpMessage, autoApprove bool, emit func(event), send func(map[string]any)) {
	if c == nil || c.ctx.Err() != nil || len(c.waiting) >= 16 || c.waiting[string(msg.ID)] {
		send(clientError(msg.ID, "当前无法接受此请求"))
		return
	}
	var title, detail string
	var err error
	r := clientRequest{id: msg.ID}
	if strings.HasPrefix(msg.Method, "fs/") {
		title, detail, r.run, err = prepareClientFile(cwd, msg.Method, msg.RequestParams)
	} else {
		title, detail, r.run, err = c.terminals.prepare(c.ctx, cwd, msg.Method, msg.RequestParams)
	}
	if err != nil {
		send(clientError(msg.ID, err.Error()))
		return
	}
	if msg.Method == "terminal/wait_for_exit" {
		c.waiting[string(msg.ID)] = true
		go func() {
			select {
			case c.results <- r.result():
			case <-c.ctx.Done():
			}
		}()
		return
	}
	switch msg.Method {
	case "terminal/kill", "terminal/output", "terminal/release":
		send(r.result())
		return
	}
	if title == "" || len(title)+len(detail) > 96<<10 {
		send(clientError(msg.ID, "无法显示授权详情"))
		return
	}
	// Only prepared requests reach here. The same one-shot closure checks
	// file identity, sensitive content and terminal limits in either mode.
	if autoApprove {
		send(r.result())
		return
	}
	id := "client-" + rand.Text()
	c.waiting[string(msg.ID)] = true
	c.pending[id] = r
	emit(event{Kind: "permission", ID: id, Text: title, Detail: detail, Options: []option{{ID: "allow", Name: "允许一次", Kind: "allow_once"}, {ID: "reject", Name: "拒绝", Kind: "reject_once"}}})
}

func (c *clientRequests) answer(id, choice string, send func(map[string]any)) bool {
	if c == nil {
		return false
	}
	r, ok := c.pending[id]
	if !ok {
		return false
	}
	delete(c.pending, id)
	delete(c.waiting, string(r.id))
	if choice == "allow" && c.ctx.Err() == nil {
		send(r.result())
	} else {
		send(clientError(r.id, "用户拒绝了该请求"))
	}
	return true
}

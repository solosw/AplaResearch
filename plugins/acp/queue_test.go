package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// A background page may not make any calls, even to read output. Observe
// the worker without advancing the page cursor until all prompts have run.
func TestQueueWhileSuspended(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agent := profile{"Peer", exe, []string{"-test.run=^TestChatPeer$", "--", filepath.Base(workspace)}}
	if err := saveProfile(agent); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	c := chat{workspace: workspace}
	defer c.close()
	call := func(method string, p params, ok bool) any {
		t.Helper()
		result, err := c.call(ctx, "chat."+method, p)
		if (err == nil) != ok {
			t.Fatalf("%s %+v: %v", method, p, err)
		}
		return result
	}
	wait := func(rev int, kind, text string) {
		t.Helper()
		for {
			c.mu.Lock()
			s := c.running
			changed := s.changed
			ready := s.revision == rev && len(s.events) > 0 && s.events[len(s.events)-1].Kind == kind && s.events[len(s.events)-1].Text == text
			if s.dead || s.revision > rev || ctx.Err() != nil {
				c.mu.Unlock()
				t.Fatalf("expected turn %d %s", rev, kind)
			}
			c.mu.Unlock()
			if ready {
				return
			}
			select {
			case <-changed:
			case <-ctx.Done():
			}
		}
	}
	start := func(text string) params {
		result := call("send", params{Text: text, Agent: agent}, true).(map[string]any)
		return params{Thread: result["thread"].(string), Revision: 1, Agent: agent, Action: "add"}
	}
	turn := start("permission")
	wait(1, "permission", "Write")
	for i, text := range []string{"again", "removed", "first\n第一轮", "permission", "error", "again"} {
		p := turn
		p.QueueID = i + 1
		p.Text = text
		call("queue", p, true)
		call("queue", p, false)
		if i == 1 {
			p.Action = "remove"
			call("queue", p, true)
			call("queue", p, false)
		}
	}
	answer := func(revision int, choice string, ok bool) {
		call("permission", params{Thread: turn.Thread, Revision: revision, ID: "3", Text: choice}, ok)
	}
	answer(1, "yes", true)
	wait(1, "permission", "Delete")
	answer(1, "", true)
	wait(4, "permission", "Write")
	// The same permission ID was reused in a later turn. Never apply an
	// answer or cancellation for the previous prompt to its successor.
	answer(1, "yes", false)
	call("cancel", turn, false)
	answer(4, "yes", true)
	wait(4, "permission", "Delete")
	answer(4, "", true)
	wait(5, "error", "retry")
	p := turn
	p.Revision = 5
	p.Text = "again"
	p.QueueID = 7
	call("queue", p, false)
	for range 2 {
		batch := call("poll", params{}, true).(map[string]any)
		var ids []int
		for _, e := range batch["events"].([]event) {
			if e.Kind == "queued" {
				ids = append(ids, e.QueueID)
				if e.Revision != len(ids)+1 {
					t.Fatal("revision", e)
				}
			}
		}
		if batch["busy"] != false || !reflect.DeepEqual(ids, []int{1, 3, 4, 5}) {
			t.Fatal(batch)
		}
	}
	history := call("read", turn, true).(map[string]any)
	var texts []string
	for _, e := range history["messages"].([]event) {
		if e.Kind == "user" {
			texts = append(texts, e.Text)
		}
	}
	if !reflect.DeepEqual(texts, []string{"permission", "again", "first\n第一轮", "permission", "error"}) {
		t.Fatal(texts)
	}
	call("reset", params{}, true)
	call("queue", p, false)

	// A queued RPC can arrive immediately after the worker reported idle.
	p = start("again")
	wait(1, "done", "end_turn")
	p.QueueID = 1
	p.Text = "cancel"
	call("queue", p, true)
	wait(2, "permission", "Write")
	p.Revision = 2
	p.QueueID++
	p.Text = "again"
	call("queue", p, true)
	call("cancel", p, true)
	wait(2, "done", "cancelled")
	p.QueueID++
	call("queue", p, false)
	call("reset", params{}, true)

	p = start("permission")
	wait(1, "permission", "Write")
	p.Text = "again"
	p.QueueID = 1
	call("queue", p, true)
	call("reset", params{}, true)
	if call("ping", params{}, true) != false {
		t.Fatal("closed queue kept a session alive")
	}
}

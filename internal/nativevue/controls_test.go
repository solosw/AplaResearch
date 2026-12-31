package nativevue

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/gopage"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestControlFrames(t *testing.T) {
	page, err := vuepage.OpenControls([]string{"demo.poll"}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"session":"other"}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	c := controls{Engine: newEngine(t.Context(), func() {}), page: page, fields: map[int]string{}}
	defer c.Close()
	if _, err := c.call(t.Context(), "demo.poll", gopage.Request{Type: "poll", Session: "one"}); !errors.Is(err, errFrame) {
		t.Fatalf("foreign session: %v", err)
	}
	for _, root := range []*gopage.Node{
		{Tag: "div", Children: []*gopage.Node{{Tag: "input", ID: 1}, {Tag: "span", ID: 1}}},
		{Tag: "script"}, {Tag: "button"}, {Tag: "input", ID: 1, Attr: map[string]string{"onclick": "x"}},
		{Tag: "span", Text: "x", Children: []*gopage.Node{{Tag: "small"}}}, {Tag: "div", Children: []*gopage.Node{nil}},
	} {
		c.root = root
		if !errors.Is(c.render(), errFrame) {
			t.Fatalf("accepted %#v", root)
		}
	}
}

func TestControlsPollAndInput(t *testing.T) {
	cfg := gopage.Config{Method: "demo.panel", Poll: "demo.panel.poll", Ping: "demo.ping", Close: "demo.close"}
	root := func(text string) *gopage.Node {
		return &gopage.Node{Tag: "div", Children: []*gopage.Node{
			{Tag: "span", Text: text}, {ID: 1, Tag: "input"}, {ID: 2, Tag: "button"}, {ID: 3, Tag: "button", Attr: map[string]string{"disabled": ""}},
		}}
	}
	polls := make(chan int64, 2)
	unblock := make(chan struct{})
	submissions := make(chan gopage.Request, 3)
	closed := make(chan string, 1)
	page, err := vuepage.OpenControls([]string{cfg.Method, cfg.Poll, cfg.Ping, cfg.Close}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		var req gopage.Request
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		f := gopage.Frame{Session: "current"}
		switch method {
		case cfg.Poll:
			polls <- req.After
			if req.After != 0 {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			select {
			case <-unblock:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			f.After, f.Root, f.Revision = 9, root("stale"), 2
		case cfg.Method:
			if req.Type == "open" {
				f.Root, f.Revision = root("ready"), 1
			} else {
				submissions <- req
				f.Root, f.Revision, f.Clear = root("sent"), 3, []int{1}
			}
		case cfg.Close:
			closed <- req.Session
		}
		return json.Marshal(f)
	})
	if err != nil {
		t.Fatal(err)
	}
	e := StartControls(t.Context(), page, cfg, "", func() {})
	defer e.Close()
	deadline := time.After(4 * time.Second)
	waitPoll := func(want int64) {
		t.Helper()
		select {
		case n := <-polls:
			if n != want {
				t.Fatalf("cursor %d", n)
			}
		case <-deadline:
			t.Fatal("poll timeout")
		}
	}
	waitPoll(0)
	e.events <- Event{session: "previous", Type: "input", ID: 1, Value: "previous"}
	e.events <- Event{session: "previous", Type: "click", ID: 2}
	e.Send(Event{ID: 3, Type: "click"})
	e.Send(Event{ID: 1, Type: "input", Edit: 1, Value: "draft"})
	e.Send(Event{ID: 2, Type: "click"})
	select {
	case req := <-submissions:
		if req.Fields[1] != "draft" || req.ID != 2 || req.Session != "current" {
			t.Fatalf("submission %#v", req)
		}
	case <-deadline:
		t.Fatal("poll blocked input")
	}
	close(unblock)
	waitPoll(9)
	nodes := e.Frame().Tree.Children[0].Children
	if nodes[0].Text != "sent" || nodes[1].Attr["value"] != "" || nodes[1].Edit != 1 {
		t.Fatal("stale poll or uncleared draft")
	}
	e.Close()
	select {
	case id := <-closed:
		if id != "current" {
			t.Fatal(id)
		}
	case <-deadline:
		t.Fatal("no cleanup")
	}
}

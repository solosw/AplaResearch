package nativevue

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/gopage"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestControlGridSnapshot(t *testing.T) {
	const red = "var(--vscode-terminal-ansiRed,var(--ansiRed,#b62e3d))"
	src := &gopage.Grid{Cols: 5, Rows: 2, Mouse: true, Cursor: &gopage.Cursor{X: 4, Y: 1, Shape: "bar"}, Lines: [][]gopage.Run{{
		{Width: 1, Text: "aé", FG: red, BG: "var(--canvas)"},
		{Width: 0, Text: "e\u0301", FG: red, BG: "var(--text)"},
		{Width: 2, Text: "中", FG: "#333", Underline: true},
	}}}
	c := controls{Engine: newEngine(t.Context(), func() {}), root: &gopage.Node{Tag: "section", Children: []*gopage.Node{
		{Tag: "div", Attr: map[string]string{"style": "--canvas:#111"}, Children: []*gopage.Node{{Tag: "grid", ID: 1, Grid: src}}},
		{Tag: "grid", ID: 2, Grid: src, Attr: map[string]string{"style": "--canvas:#222;--ansiRed:#abc"}},
	}}}
	defer c.Close()
	c.sheet = parseStyles("body {--vscode-terminal-ansiRed:#def} section {--text:#444}", 800, 600)
	if err := c.render(); err != nil {
		t.Fatal(err)
	}
	first := c.targets[1].Grid
	if first == src || first.Cursor == src.Cursor || !first.Mouse || *first.Cursor != *src.Cursor || first.Lines[0][2] != src.Lines[0][2] {
		t.Fatalf("bad snapshot: %+v", first)
	}
	if line := first.Lines[0]; line[0].FG != "#def" || line[0].BG != "#111" || line[1].FG != "#def" || line[1].BG != "#444" {
		t.Fatalf("theme: %+v", line)
	}
	c.sheet = parseStyles("section {--text:#000}", 800, 600)
	if err := c.render(); err != nil {
		t.Fatal(err)
	}
	if c.targets[1].Grid.Lines[0][0].FG != "#b62e3d" || c.targets[2].Grid.Lines[0][0].FG != "#abc" || c.targets[2].Grid.Lines[0][0].BG != "#222" {
		t.Fatal("incorrect nested fallback or variable scope")
	}
	if first.Lines[0][0].FG != "#def" || src.Lines[0][0].FG != red || src.Lines[0][1].BG != "var(--text)" {
		t.Fatal("source or previously published frame mutated")
	}
}

func TestControlGridValidation(t *testing.T) {
	c := controls{Engine: newEngine(t.Context(), func() {}), sheet: parseStyles("", 800, 600)}
	defer c.Close()
	g := &gopage.Grid{Cols: 2, Rows: 1}
	n := &gopage.Node{Tag: "grid", ID: 1, Grid: g}
	for _, invalid := range []*gopage.Node{
		{Tag: "grid", Grid: g}, {Tag: "grid", ID: 1}, {Tag: "div", Grid: g},
		{Tag: "grid", ID: 1, Grid: g, Text: "bad"}, {Tag: "grid", ID: 1, Grid: g, Children: []*gopage.Node{{Tag: "span"}}},
		{Tag: "div", Children: []*gopage.Node{n, {Tag: "button", ID: 1}}},
	} {
		c.root = invalid
		if !errors.Is(c.render(), errFrame) {
			t.Fatalf("accepted node %+v", invalid)
		}
	}
	c.root = n
	for _, grid := range []gopage.Grid{
		{Cols: 1, Rows: 1}, {Cols: 321, Rows: 1}, {Cols: 2}, {Cols: 2, Rows: 141},
		{Cols: 2, Rows: 1, Cursor: &gopage.Cursor{X: -1}}, {Cols: 2, Rows: 1, Cursor: &gopage.Cursor{X: 2}},
		{Cols: 2, Rows: 1, Cursor: &gopage.Cursor{Y: 1}}, {Cols: 2, Rows: 1, Cursor: &gopage.Cursor{Shape: "other"}},
		{Cols: 2, Rows: 1, Lines: [][]gopage.Run{nil, nil}},
	} {
		n.Grid = &grid
		if !errors.Is(c.render(), errFrame) {
			t.Fatalf("accepted grid %+v", grid)
		}
	}
	n.Grid = g
	for _, line := range [][]gopage.Run{
		{{}}, {{Text: "A", Width: -1}}, {{Text: "A", Width: 3}}, {{Text: "AB"}}, {{Text: "AB", Width: 2}},
		{{Text: "ABC", Width: 1}}, {{Text: "中", Width: 2}, {Text: "A"}}, {{Text: "\n"}},
		{{Text: "A" + strings.Repeat("\u0301", 64)}}, {{Text: "X", FG: strings.Repeat("f", 257)}},
	} {
		g.Lines = [][]gopage.Run{line}
		if !errors.Is(c.render(), errFrame) {
			t.Fatalf("accepted runs %+v", line)
		}
	}
}

func TestControlGridEvents(t *testing.T) {
	cfg := gopage.Config{Method: "demo.panel", Poll: "demo.panel.poll", Ping: "demo.ping", Close: "demo.close"}
	root := func(cols int) *gopage.Node {
		return &gopage.Node{Tag: "div", Children: []*gopage.Node{
			{Tag: "grid", ID: 1, Grid: &gopage.Grid{Cols: cols, Rows: 24, Mouse: true}},
			{Tag: "input", ID: 2}, {Tag: "button", ID: 3},
			{Tag: "grid", ID: 4, Grid: &gopage.Grid{Cols: cols, Rows: 24}, Attr: map[string]string{"disabled": ""}},
		}}
	}
	polls := make(chan int64, 3)
	replies := make(chan gopage.Frame)
	actions := make(chan gopage.Request, 12)
	badges := make(chan gopage.Badge, 2)
	page, err := vuepage.OpenControls([]string{cfg.Method, cfg.Poll, cfg.Ping, cfg.Close, "demo.badge"}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		var req gopage.Request
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		f := gopage.Frame{Session: "current"}
		switch method {
		case cfg.Poll:
			polls <- req.After
			select {
			case f = <-replies:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case cfg.Method:
			if req.Type == "open" {
				f.Root, f.Revision = root(80), 1
			} else {
				if req.Type == "resize" {
					f.Root, f.Revision, f.After = root(req.X), 3, 100
				}
				actions <- req
			}
		case "demo.badge":
			var badge gopage.Badge
			if err := json.Unmarshal(params, &badge); err != nil {
				return nil, err
			}
			badges <- badge
		}
		return json.Marshal(f)
	})
	if err != nil {
		t.Fatal(err)
	}
	e := StartControls(t.Context(), page, cfg, "demo.badge", func() {})
	defer e.Close()
	deadline := time.After(4 * time.Second)
	wait := func(after int64) {
		t.Helper()
		select {
		case got := <-polls:
			if got != after {
				t.Fatalf("after %d, want %d", got, after)
			}
		case <-deadline:
			t.Fatal("poll timeout")
		}
	}
	wait(0)
	e.Send(Event{ID: 2, Type: "input", Value: "private draft"})
	for _, bad := range []Event{{ID: 2, Type: "paste"}, {ID: 3, Type: "key"}, {ID: 4, Type: "text"}, {ID: 1, Type: "click"}, {ID: 1, Type: "keydown", Key: "Enter"}} {
		e.Send(bad)
	}
	for _, ev := range []Event{
		{ID: 1, Type: "resize", X: 120, Y: 24}, {ID: 1, Type: "text", Value: "中文"}, {ID: 1, Type: "key", Key: "C", Mods: "Ctrl"},
		{ID: 1, Type: "paste", Value: "a\nb"}, {ID: 1, Type: "scroll", Y: -2}, {ID: 1, Type: "mouse", Key: "press", Value: "left", Mods: "Alt", X: 7, Y: 9},
	} {
		e.Send(ev)
		select {
		case req := <-actions:
			if req.ID != 1 || req.Session != "current" || req.Type != ev.Type || req.Value != ev.Value || req.Key != ev.Key || req.Mods != ev.Mods || req.X != int(ev.X) || req.Y != int(ev.Y) || req.Fields != nil {
				t.Fatalf("event %+v sent %+v", ev, req)
			}
		case <-deadline:
			t.Fatal("action blocked by poll")
		}
	}
	for _, rev := range []uint64{2, 3} {
		select {
		case replies <- gopage.Frame{Session: "current", Root: root(80), After: int64(rev), Revision: rev, Clear: []int{2}, Badge: &gopage.Badge{Increment: 1, Reset: true}, Done: true}:
		case <-deadline:
			t.Fatal("no pending poll")
		}
		wait(int64(rev))
		nodes := e.Frame().Tree.Children[0].Children
		if nodes[0].Grid.Cols != 120 || nodes[1].Attr["value"] != "private draft" {
			t.Fatal("late poll restored old control state")
		}
		select {
		case got := <-badges:
			if got != (gopage.Badge{Increment: 1}) {
				t.Fatalf("stale status %+v", got)
			}
		case <-deadline:
			t.Fatal("lost increment")
		}
	}
}

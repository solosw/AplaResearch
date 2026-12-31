package main

import (
	"bytes"
	"encoding/json"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
	"github.com/solosw/AplaResearch/sdk/gopage"
)

const (
	interruptID              = 1
	clearID                  = 2
	stopID                   = 3
	outputID                 = 6
	restartID                = 7
	initialCols, initialRows = 80, 24
)

var panelConfig = gopage.Config{
	Method: "terminal.panel", Poll: "terminal.panel.poll", Ping: "terminal.ping", Close: "terminal.close",
	CSS: `.panel {
 --canvas:var(--vscode-terminal-background,#fafbfc); --text:var(--vscode-terminal-foreground,#243140);
 --bar:#f1f4f7; --edge:#dce2e8; --quiet:#536376; --accent:#087961; --active:#10a47a; --danger:#b13643;
 display:flex; flex-direction:column; height:100vh; background:var(--canvas); color:var(--text)
}
.vscode-dark .panel,.vscode-high-contrast .panel {
 --canvas:var(--vscode-terminal-background,#15191f); --text:var(--vscode-terminal-foreground,#e1e7ef);
 --ansiRed:#ff858d; --ansiGreen:#71dca6; --ansiYellow:#edc67d; --ansiBlue:#82b5ff; --ansiMagenta:#d49df9; --ansiCyan:#6ed5e1;
 --bar:#1d232c; --edge:#303945; --quiet:#abb8ca; --accent:#63dfb7; --active:#43cd99; --danger:#ff9096
}
header {display:flex; align-items:center; gap:6px; padding:6px 12px; background:var(--bar)}
header {border-bottom:1px solid var(--edge); font-size:13px}
.indicator {flex:none; width:8px; height:8px; border-radius:4px; background:var(--active); margin-right:3px}
.closed {background:var(--quiet)}
.shell,.host {font-family:var(--vscode-editor-font-family); white-space:nowrap; overflow:hidden; text-overflow:ellipsis}
.shell {font-weight:600; max-width:30%}
.host {flex:1; min-width:0; margin-left:3px; color:var(--quiet); font-size:12px}
button {background:transparent; color:var(--quiet); border:0; border-radius:5px; padding:4px 8px; gap:5px; font-size:12px; line-height:1.5}
button:hover {background:var(--edge); color:var(--text)}
.interrupt {font-family:var(--vscode-editor-font-family); border:1px solid var(--edge); padding:3px 7px}
.stop:hover {color:var(--danger)}
.clear::before,.stop::before {content:''; width:14px; height:14px; background-color:currentColor}
.clear::before {mask:url('data:image/svg+xml,<svg viewBox="0 0 16 16"><path fill="none" stroke="black" d="M2 3H14 M2 7H10 M2 11H6 M10 9L15 14 M15 9L10 14"/></svg>')}
.stop::before {mask:url('data:image/svg+xml,<svg viewBox="0 0 16 16"><path fill="none" stroke="black" d="M5 3H11Q13 3 13 5V11Q13 13 11 13H5Q3 13 3 11V5Q3 3 5 3Z"/></svg>')}
.output {flex:1; min-height:0; padding:8px 12px; font-family:var(--vscode-editor-font-family); font-size:var(--vscode-editor-font-size); line-height:1.25}
.restart {background:var(--accent); color:var(--canvas); font-weight:600; padding:6px 12px; border-radius:6px}
.restart:hover {background:color-mix(in srgb,var(--accent) 85%,var(--text)); color:var(--canvas)}

.status {border-top:1px solid var(--edge); background:var(--bar); color:var(--quiet); padding:10px 14px; font-size:13px}
.error {color:var(--danger)}
@media (max-width:480px) {
 header {gap:4px; padding:5px 8px}
 .output {padding:8px 10px}
 button,.interrupt {padding:4px 5px}

 .clear::before,.stop::before {content:none}
 .shell {max-width:20%}
}
@media (max-width:340px) { .shell {display:none} .host {margin-left:0} }`,
}

func validPanelEvent(method string, e gopage.Request) bool {
	if len(e.Fields) != 0 || e.After < 0 {
		return false
	}
	empty := e.Key == "" && e.Value == "" && e.Mods == "" && e.X == 0 && e.Y == 0
	if method == panelConfig.Poll {
		return e.Type == "poll" && sessionID.MatchString(e.Session) && e.ID == 0 && empty
	}
	if method != panelConfig.Method || e.After != 0 {
		return false
	}
	if e.Type == "open" {
		return e.Session == "" && e.ID == 0 && empty
	}
	if !sessionID.MatchString(e.Session) {
		return false
	}
	if e.ID == outputID {
		return validGridEvent(e)
	}
	return e.Type == "click" && e.ID >= interruptID && e.ID <= stopID && empty
}

func handlePanel(workspace, method string, e gopage.Request) (*gopage.Frame, error) {
	if e.Type == "open" {
		r, err := launch(params{Cols: initialCols, Rows: initialRows, Panel: &e})
		return r.Panel, err
	}
	r, err := forward(workspace, method, params{Session: e.Session, Panel: &e})
	return r.Panel, err
}

type panel struct {
	session, shell, host string
	pollMu               sync.Mutex // one outstanding read and one unacknowledged frame
	last                 *gopage.Frame
	lastAfter            int64
	mu                   sync.Mutex // serializes CVT state, never held while waiting for PTY output
	v                    *cvt.Emulator
	mouse                map[ansi.Mode]bool
	partial              []byte
	lastPrint            bool
	resize               func(int, int) error
	writeFailed          atomic.Bool
	revision             uint64
	status               string
	failed               bool
}

func newPanel(r response, sh *shell) *panel {
	v := cvt.NewEmulator(initialCols, initialRows)
	v.SetScrollbackSize(2000)
	p := &panel{session: r.Session, shell: r.Name, host: r.Host, revision: 1, v: v, mouse: make(map[ansi.Mode]bool), resize: sh.Resize}
	v.SetCallbacks(cvt.Callbacks{
		EnableMode: func(m ansi.Mode) {
			switch m {
			case ansi.ModeMouseX10, ansi.ModeMouseNormal, ansi.ModeMouseHighlight, ansi.ModeMouseButtonEvent, ansi.ModeMouseAnyEvent:
				p.mouse[m] = true
			}
		},
		DisableMode: func(m ansi.Mode) { delete(p.mouse, m) },
	})
	// CVT writes both keystrokes and terminal query replies to a synchronous
	// pipe. Keep draining it even if the shell stops reading or exits.
	queue := make(chan []byte, 64)
	go func() {
		defer close(queue)
		buf := make([]byte, 16<<10)
		for {
			n, err := v.Read(buf)
			if err != nil {
				return
			}
			select {
			case queue <- bytes.Clone(buf[:n]):
			default:
				p.writeFailed.Store(true)
			}
		}
	}()
	go func() {
		for b := range queue {
			if n, err := sh.Write(b); err != nil || n != len(b) {
				p.writeFailed.Store(true)
				return
			}
		}
	}()
	return p
}

// CVT finishes a grapheme at each Write. Keep incomplete UTF-8 across PTY
// reads and attach a leading combining mark to the preceding printed cell.
func (p *panel) write(data []byte) {
	if len(p.partial) > 0 {
		data = append(p.partial, data...)
		p.partial = nil
	}
	if len(data) == 0 {
		return
	}
	start := len(data) - 1
	for start > 0 && len(data)-start < utf8.UTFMax && !utf8.RuneStart(data[start]) {
		start--
	}
	if !utf8.FullRune(data[start:]) {
		p.partial = bytes.Clone(data[start:])
		data = data[:start]
	}
	if len(data) == 0 {
		return
	}
	if p.lastPrint && data[0] >= utf8.RuneSelf {
		pos := p.v.CursorPosition()
		x := pos.X - 1
		cell := p.v.CellAt(x, pos.Y)
		if cell != nil && cell.Width == 0 {
			x--
			cell = p.v.CellAt(x, pos.Y)
		}
		if cell != nil && cell.Width > 0 && cell.Content != "" && len(cell.Content) < 128 {
			prefix := cell.Content + string(data[:min(len(data), 128)])
			cluster, width := ansi.FirstGraphemeCluster(prefix, ansi.GraphemeWidth)
			if width == cell.Width && len(cluster) > len(cell.Content) && len(cluster) < 128 {
				data = data[len(cluster)-len(cell.Content):]
				c := *cell
				c.Content = cluster
				p.v.SetCell(x, pos.Y, &c)
			}
		}
	}
	if len(data) > 0 {
		before := p.v.CursorPosition()
		_, _ = p.v.Write(data)
		p.lastPrint = data[len(data)-1] >= 0x20 && p.v.CursorPosition() != before
	}
}

func (p *panel) poll(o *output, after int64) response {
	if !p.pollMu.TryLock() {
		return response{Error: "终端正在读取输出"}
	}
	defer p.pollMu.Unlock()
	if p.last != nil && p.lastAfter == after {
		return response{Panel: p.last}
	}
	r := o.poll(after)
	if r.Error != "" {
		return r
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !r.Done && len(r.Data) == 0 {
		p.last = nil
		return response{Panel: &gopage.Frame{Session: p.session, After: after}}
	}
	var lines int
	if p.status == "" {
		p.write(r.Data)
		lines = bytes.Count(r.Data, []byte{'\n'})
		if r.Done {
			p.status = "已退出"
			if r.Status != "" {
				p.status = r.Status
				p.failed = true
			}
		}
		p.revision++
	}
	f := p.frame()
	f.After = after + int64(len(r.Data))
	if lines > 0 {
		f.Badge = &gopage.Badge{Increment: min(100, lines)}
	}
	p.lastAfter, p.last = after, f
	return response{Panel: f}
}

func (p *panel) action(e gopage.Request) response {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status != "" {
		return response{Panel: p.frame()}
	}
	v := p.v
	unchanged := response{Panel: &gopage.Frame{Session: p.session}}
	switch {
	case e.ID == stopID:
		p.status = "已关闭"
	case e.ID == clearID:
		p.lastPrint = false
		v.ClearScrollback()
		_, _ = v.WriteString("\x1b[2J\x1b[H")
	case e.Type == "resize":
		if v.Width() == e.X && v.Height() == e.Y {
			return unchanged
		}
		if err := p.resize(e.X, e.Y); err != nil {
			return response{Error: err.Error()}
		}
		p.lastPrint = false
		v.Resize(e.X, e.Y)
	case e.Type == "scroll":
		before := v.ScrollOffset()
		v.SetScrollOffset(before - e.Y)
		if before == v.ScrollOffset() {
			return unchanged
		}
	default:
		if p.writeFailed.Load() {
			return response{Error: "终端输入已中断，请重新打开终端"}
		}
		if e.ID == interruptID {
			v.SendKey(cvt.KeyPressEvent{Code: 'c', Mod: cvt.ModCtrl})
		} else {
			sendInput(v, e)
		}
		if v.ScrollOffset() == 0 || e.Type == "mouse" {
			return unchanged
		}
		v.SetScrollOffset(0)
	}
	p.revision++
	return response{Panel: p.frame()}
}

func button(id int, class, text string) *gopage.Node {
	return &gopage.Node{ID: id, Tag: "button", Text: text, Attr: map[string]string{"class": class}}
}

func (p *panel) frame() *gopage.Frame {
	indicator := &gopage.Node{Tag: "div", Attr: map[string]string{"class": "indicator", "title": "运行中"}}
	header := &gopage.Node{Tag: "header", Children: []*gopage.Node{
		indicator,
		{Tag: "span", Text: p.shell, Attr: map[string]string{"class": "shell", "title": p.shell}},
		{Tag: "span", Text: p.host, Attr: map[string]string{"class": "host", "title": p.host}},
	}}
	grid := snapshot(p.v, len(p.mouse) != 0)
	if raw, _ := json.Marshal(grid); len(raw) > 700<<10 {
		compactGrid(grid)
	}
	output := &gopage.Node{ID: outputID, Tag: "grid", Grid: grid, Attr: map[string]string{"class": "output", "aria-label": "终端", "autofocus": ""}}
	root := &gopage.Node{Tag: "section", Attr: map[string]string{"class": "panel"}, Children: []*gopage.Node{header, output}}
	f := &gopage.Frame{Session: p.session, Root: root, Revision: p.revision, Done: p.status != ""}
	if f.Done {
		grid.Cursor, grid.Mouse = nil, false
		output.Attr["disabled"] = ""
		indicator.Attr = map[string]string{"class": "indicator closed", "title": p.status}
		restart := button(restartID, "restart", "新建终端")
		restart.Attr["data-restart"] = ""
		header.Children = append(header.Children, restart)
		class, state := "status", "done"
		if p.failed {
			class += " error"
			state = "failed"
		}
		f.Badge = &gopage.Badge{State: state}
		root.Children = append(root.Children, &gopage.Node{Tag: "div", Attr: map[string]string{"class": class}, Text: p.status})
	} else {
		header.Children = append(header.Children, button(interruptID, "interrupt", "Ctrl+C"), button(clearID, "clear", "清屏"), button(stopID, "stop", "结束"))
	}
	return f
}

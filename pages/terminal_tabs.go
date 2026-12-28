package pages

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"strconv"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// The selector is local to the workspace. Only individual shells are plugin
// pages, so switching tools does not replace the WebView or its lease.
const terminalTabKey = "center:terminal"

type terminalTabs struct {
	tab      *uiEntry
	selected string
	opening  chan error
	menu     contextMenu
}

// The page bridge receives output even while another tab is selected.
// Keep just the line count and exit state, never a second scrollback buffer.
type shellActivity struct {
	sync.Mutex
	session      string
	unread       int
	done, failed bool
}

func (s *shellActivity) record(method string, params, result json.RawMessage) bool {
	if method != "terminal.poll" && method != "terminal.start" && method != "terminal.close" {
		return false
	}
	var r struct {
		Session, Status string
		Data            []byte
		Done            bool
	}
	if len(result) <= 2 || json.Unmarshal(result, &r) != nil {
		return false
	}
	s.Lock()
	defer s.Unlock()
	if method == "terminal.start" {
		s.session, s.unread, s.done, s.failed = r.Session, 0, false, false
		return true
	}
	var req struct{ Session string }
	if json.Unmarshal(params, &req) != nil || req.Session != s.session || s.done {
		return false
	}
	s.unread = min(100, s.unread+bytes.Count(r.Data, []byte{'\n'}))
	s.done, s.failed = r.Done, r.Status != ""
	return r.Done || len(r.Data) > 0
}

func (d *Desktop) shellLabel(e *uiEntry, selected bool, fg color.NRGBA) W {
	icon := shellGlyph(fg)
	if s := e.page.shell; s != nil {
		s.Lock()
		if selected {
			s.unread = 0
		}
		unread, done, failed := s.unread, s.done, s.failed
		s.Unlock()
		if done {
			color := d.colors.shade(0x668141, d.colors.Accent)
			icon = func(g C) D {
				dims := inset(2, 2, glyph(treeDoneIcon, 12, color))(g)
				ring := clip.Ellipse(image.Rectangle{Max: dims.Size}.Inset(g.Dp(1)))
				paint.FillShape(g.Ops, color, clip.Stroke{Path: ring.Path(g.Ops), Width: float32(g.Dp(1))}.Op())
				return dims
			}
		}
		if failed {
			icon = glyph(closeIcon, 16, d.colors.Danger)
		}
		if unread > 0 {
			count := strconv.Itoa(unread)
			if unread > 99 {
				count = "99+"
			}
			badge := box(d.colors.shade(0xf2c788, d.colors.Selection), 10, inset(5, 1, d.label(count, 11, d.colors.Text, true)))
			return row(6, fixed(icon), fixed(d.singleLine(e.Title, fg)), fixed(badge))
		}
	}
	return row(6, fixed(icon), fixed(d.singleLine(e.Title, fg)))
}

func (e *uiEntry) shellTab() bool {
	return e != nil && e.owner == "terminal" && e.region == UITab && e.page != nil && strings.HasPrefix(e.ID, "shell-")
}

func (d *Desktop) centerTabs(entries []*uiEntry) (tools, shells []*uiEntry) {
	if d.active == nil || d.active.terminal.tab == nil {
		return entries, nil
	}
	for _, e := range entries {
		if e.pinnedFiles() {
			tools = append(tools, e)
		}
	}
	tools = append(tools, d.active.terminal.tab)
	for _, e := range entries {
		if e.shellTab() {
			shells = append(shells, e)
		} else if !e.pinnedFiles() {
			tools = append(tools, e)
		}
	}
	return tools, shells
}

func (d *Desktop) selectedShell() *uiEntry {
	if e := d.uiEntry(d.active.terminal.selected); e.shellTab() && !e.closed {
		return e
	}
	for _, key := range d.tabs {
		if e := d.uiEntry(key); e.shellTab() && !e.closed {
			return e
		}
	}
	return nil
}

func (d *Desktop) selectTerminal() {
	if e := d.selectedShell(); e != nil {
		d.openUI(e)
		return
	}
	d.newShell()
}

func (d *Desktop) newShell() {
	w := d.active
	if w == nil || w.terminal.tab == nil || w.terminal.opening != nil || d.sessionChanging(w) {
		return
	}
	source := (*w.uiSources.Load())["terminal"]
	client, ctx, release := d.pageCall(w.ctx, w)
	method := "terminal.open"
	params := map[string]string{}
	if d.events.sources["terminal"] != nil {
		method = "sidebar.activate"
		params = map[string]string{"folder": w.path, "kind": "button", "id": "terminal"}
	}
	done := make(chan error, 1)
	w.terminal.opening = done
	go func() {
		defer release()
		done <- client.CallVersion(ctx, "terminal", source.Version, method, params, nil)
		d.invalidate()
	}()
}

func (d *Desktop) shellHeader(shells []*uiEntry, selected string) W {
	w := d.active
	strip := d.panelStrip(&d.uiBars.shells, shells, selected)
	add := d.navButton("terminal:new", d.tr("新建终端", "New terminal"), false, inset(8, 5, glyph(workspaceAdd, 20, d.colors.Text)), d.newShell)
	return box(d.color("editorGroupHeader.tabsBackground", d.colors.Background), 0, func(g C) D {
		h := min(g.Constraints.Max.Y, max(g.Dp(32), g.Sp(30)))
		g.Constraints.Min.Y, g.Constraints.Max.Y = h, h
		if d.active != w {
			return D{Size: g.Constraints.Max}
		}
		if len(shells) < 2 {
			return row(0, grow(strip), fixed(add))(g)
		}
		menu := &w.terminal.menu
		list := d.navButton("terminal:list", d.tr("切换终端", "Switch terminal"), menu.visible, inset(4, 5, glyph(downIcon, 16, d.colors.Muted)), func() {
			menu.openAt(g, image.Pt(g.Constraints.Max.X-g.Dp(222), h))
		})
		return row(0, grow(strip), fixed(list), fixed(add))(g)
	})
}

func (d *Desktop) terminalPane(shells []*uiEntry, active *uiEntry, body W) W {
	menu := &d.active.terminal.menu
	header := d.shellHeader(shells, active.key)
	return func(g C) D {
		dims := col(0, fixed(header), fixed(d.rule), grow(body))(g)
		if menu.visible {
			items := make([]contextAction, 0, len(shells))
			for i, e := range shells {
				a := contextAction{id: "layout:terminal:pick:" + e.key, title: strconv.Itoa(i+1) + " · " + e.Title, run: func() { d.activateUI(e) }}
				if e == active {
					a.icon = treeDoneIcon
				}
				items = append(items, a)
			}
			menu.draw(g, d, items)
		}
		return dims
	}
}

func shellGlyph(fg color.NRGBA) W {
	return func(g C) D {
		n := min(g.Dp(16), g.Constraints.Max.X, g.Constraints.Max.Y)
		size := image.Pt(n, n)
		if n < 4 {
			return D{Size: size}
		}
		width := float32(n) / 14
		frame := clip.UniformRRect(image.Rect(1, 1, n-1, n-1), g.Dp(3))
		paint.FillShape(g.Ops, fg, clip.Stroke{Path: frame.Path(g.Ops), Width: width}.Op())
		point := func(x, y float32) f32.Point { return f32.Pt(x*float32(n)/16, y*float32(n)/16) }
		var path clip.Path
		path.Begin(g.Ops)
		path.MoveTo(point(4, 5))
		path.LineTo(point(7, 8))
		path.LineTo(point(4, 11))
		path.MoveTo(point(8, 11))
		path.LineTo(point(12, 11))
		paint.FillShape(g.Ops, fg, clip.Stroke{Path: path.End(), Width: width}.Op())
		return D{Size: size}
	}
}

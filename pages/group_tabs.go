package pages

import (
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"strconv"
	"sync"

	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// A group owns the selection and creation request for one workspace and plugin.
type tabGroup struct {
	tab      *uiEntry
	selected string
	opening  chan error
	menu     contextMenu
}

// Each mount has its own badge. Callbacks never need the plugin's output or session ID.
type tabBadge struct {
	sync.Mutex
	unread int
	state  string
}

func (s *tabBadge) update(params json.RawMessage) error {
	var change struct {
		Increment int
		Reset     bool
		State     string
	}
	if json.Unmarshal(params, &change) != nil || change.Increment < 0 || change.Increment > 100 ||
		(change.State != "" && change.State != "running" && change.State != "done" && change.State != "failed") {
		return errors.New("无效的标签状态")
	}
	s.Lock()
	defer s.Unlock()
	if change.Reset {
		s.unread, s.state = 0, ""
	}
	if change.State != "" {
		s.state = change.State
	}
	s.unread = min(100, s.unread+change.Increment)
	return nil
}

func (d *Desktop) groupPageLabel(e *uiEntry, selected bool, fg color.NRGBA) W {
	icon := d.pluginIcons.widget(d.pluginIcon(d.active, e.owner), 16, glyph(toolIcons["apla.plugins"], 16, fg))
	if e.page != nil && e.page.badge != nil {
		s := e.page.badge
		s.Lock()
		if selected {
			s.unread = 0
		}
		unread, state := s.unread, s.state
		s.Unlock()
		if state == "done" {
			color := d.colors.shade(0x668141, d.colors.Accent)
			icon = func(g C) D {
				dims := inset(2, 2, glyph(treeDoneIcon, 12, color))(g)
				ring := clip.Ellipse(image.Rectangle{Max: dims.Size}.Inset(g.Dp(1)))
				paint.FillShape(g.Ops, color, clip.Stroke{Path: ring.Path(g.Ops), Width: float32(g.Dp(1))}.Op())
				return dims
			}
		}
		if state == "failed" {
			icon = glyph(closeIcon, 16, d.colors.Danger)
		}
		if unread > 0 {
			count := strconv.Itoa(unread)
			if unread > 99 {
				count = "99+"
			}
			badge := box(d.colors.shade(0xf2c788, d.colors.Selection), 10, inset(5, 1, d.label(count, 11, d.colors.Text, true)))
			return row(6, fixed(icon), fixed(d.singleLine(d.tabCaption(e), fg)), fixed(badge))
		}
	}
	return row(6, fixed(icon), fixed(d.singleLine(d.tabCaption(e), fg)))
}

func (d *Desktop) groupFor(e *uiEntry) *tabGroup {
	if e == nil || d.active == nil || e.region != UITab || e.scope == "" || e.pinnedEditor() {
		return nil
	}
	return d.active.groups[e.owner]
}

func (d *Desktop) centerTabs(entries []*uiEntry) (tools, children []*uiEntry) {
	if d.active == nil || len(d.active.groups) == 0 && len(d.events.tabs) == 0 {
		return entries, nil
	}
	for _, e := range entries {
		if e.pinnedEditor() {
			tools = append(tools, e)
		}
	}
	for _, p := range d.sessionPlugins(d.active) {
		if group := d.active.groups[p.ID]; group != nil {
			tools = append(tools, group.tab)
		}
	}
	for _, tab := range d.events.tabs {
		if d.active.groups[tab.owner] == nil && !findUI(entries, tab.key).pinnedEditor() {
			tools = append(tools, tab)
		}
	}
	active := d.groupFor(d.uiEntry(d.tool))
	for _, e := range entries {
		if group := d.groupFor(e); group != nil {
			if group == active {
				children = append(children, e)
			}
		} else if !e.pinnedEditor() && findUI(d.events.tabs, e.key) == nil {
			tools = append(tools, e)
		}
	}
	return tools, children
}

func (d *Desktop) selectedGroupPage(group *tabGroup) *uiEntry {
	if e := d.uiEntry(group.selected); d.groupFor(e) == group && !e.closed {
		return e
	}
	for _, key := range d.tabs {
		if e := d.uiEntry(key); d.groupFor(e) == group && !e.closed {
			return e
		}
	}
	return nil
}

func (d *Desktop) newGroupPage(group *tabGroup) {
	w := d.active
	if w == nil || group == nil || w.groups[group.tab.owner] != group || group.opening != nil || d.sessionChanging(w) {
		return
	}
	source := (*w.uiSources.Load())[group.tab.owner]
	client, ctx, release := d.pageCall(w.ctx, w)
	done := make(chan error, 1)
	group.opening = done
	go func() {
		defer release()
		done <- client.CallVersion(ctx, source.ID, source.Version, source.GroupMethod, struct{}{}, nil)
		d.invalidate()
	}()
}

func (d *Desktop) groupHeader(group *tabGroup, children []*uiEntry, selected string) W {
	w := d.active
	strip := d.panelStrip(&d.uiBars.children, children, selected)
	title := d.tabCaption(group.tab)
	add := d.navButton(group.tab.key+":new", d.tr("新建", "New ")+title, false, inset(8, 5, glyph(workspaceAdd, 20, d.colors.Text)), func() { d.newGroupPage(group) })
	return box(d.color("editorGroupHeader.tabsBackground", d.colors.Background), 0, func(g C) D {
		h := min(g.Constraints.Max.Y, max(g.Dp(32), g.Sp(30)))
		g.Constraints.Min.Y, g.Constraints.Max.Y = h, h
		if d.active != w || w.groups[group.tab.owner] != group {
			return D{Size: g.Constraints.Max}
		}
		if len(children) < 2 {
			return row(0, grow(strip), fixed(add))(g)
		}
		menu := &group.menu
		list := d.navButton(group.tab.key+":list", d.tr("切换", "Switch ")+title, menu.visible, inset(4, 5, glyph(downIcon, 16, d.colors.Muted)), func() {
			menu.openAt(g, image.Pt(g.Constraints.Max.X-g.Dp(222), h))
		})
		return row(0, grow(strip), fixed(list), fixed(add))(g)
	})
}

func (d *Desktop) groupPane(group *tabGroup, children []*uiEntry, active *uiEntry, body W) W {
	menu := &group.menu
	header := d.groupHeader(group, children, active.key)
	return func(g C) D {
		dims := col(0, fixed(header), fixed(d.rule), grow(body))(g)
		if menu.visible {
			items := make([]contextAction, 0, len(children))
			for i, e := range children {
				a := contextAction{id: "layout:group:pick:" + e.key, title: strconv.Itoa(i+1) + " · " + d.tabCaption(e), run: func() { d.activateUI(e) }}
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

package pages

import (
	"errors"
	"image"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"aplaresearch/internal/link"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

// DragEvent is delivered only to the view under the pointer. X and Y are
// local dp. Only a completed drop carries workspace-relative paths.
type DragEvent struct {
	Phase  string     `json:"phase"`
	Region string     `json:"region"`
	Source string     `json:"source"`
	X      float32    `json:"x"`
	Y      float32    `json:"y"`
	Types  []string   `json:"types"`
	Items  []DragItem `json:"items,omitempty"`
}

type DragItem struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	MIME string `json:"mime"`
}

func dragRegion(region UIRegion) string {
	switch region {
	case UILeft, UIRight:
		return string(region)
	case UITab:
		return "center"
	}
	return ""
}

const (
	dragLabel     = "AplaResearch drag zone "
	treeDragLabel = "AplaResearch file tree"
	treeRowLabel  = "AplaResearch file row "
)

func markDragPane(g C, index int) {
	defer clip.Rect{Max: g.Constraints.Max}.Push(g.Ops).Pop()
	semantic.LabelOp(dragLabel + string([3]UIRegion{UILeft, UITab, UIRight}[index])).Add(g.Ops)
}

type dragPoint struct {
	phase, source string
	pos           image.Point
	paths         []string
	origin        *pluginPage
	dir           *fileNode
}

type dragTarget struct {
	workspace *workspaceSession
	entry     *uiEntry
	server    *vuepage.Page
}

type dragState struct {
	native nativeDrop
	mu     sync.Mutex
	queue  []dragPoint
	// The row supplies the path, the root listener supplies window coordinates.
	origin   image.Point
	source   *codePage
	path     string
	id       pointer.ID
	dragging bool
	target   dragTarget
	last     DragEvent
	position image.Point
	accepted bool
	pending  chan func()
}

func (d *Desktop) queueNativeDrag(phase string, x, y int, paths []string) {
	s := &d.drag
	s.mu.Lock()
	wake := len(s.queue) == 0
	p := dragPoint{phase: phase, source: "system", pos: image.Pt(x, y), paths: paths}
	if n := len(s.queue); n > 0 && phase == "over" && s.queue[n-1].phase == "over" {
		s.queue[n-1] = p
	} else {
		s.queue = append(s.queue, p)
	}
	s.mu.Unlock()
	// AppKit delivers drops on the main thread. Synchronous Invalidate can
	// re-enter Gio's event loop while it still owns the invalidation lock.
	if wake {
		go d.invalidate()
	}
}

func (d *Desktop) fileDragSource(g C, tag event.Tag, size image.Point, p *codePage, rel string) {
	if p.page == nil || p.page.session != d.active || !treePath(rel) {
		return
	}
	defer clip.Rect{Max: size}.Push(g.Ops).Pop()
	defer pointer.PassOp{}.Push(g.Ops).Pop()
	event.Op(g.Ops, tag)
	for {
		ev, ok := g.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
		if !ok {
			return
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press && e.Source == pointer.Mouse && e.Buttons == pointer.ButtonPrimary {
			s := &d.drag
			s.source, s.path, s.id = p, rel, e.PointerID
		}
	}
}

func (d *Desktop) filePointer(g C, points []dragPoint) []dragPoint {
	s := &d.drag
	defer clip.Rect{Max: g.Constraints.Max}.Push(g.Ops).Pop()
	defer pointer.PassOp{}.Push(g.Ops).Pop()
	event.Op(g.Ops, s)
	if s.source != nil && (s.source.page.session != d.active || d.settings || d.tree.closing != nil || d.prefs.HideCenter || d.uiEntry(d.tool) == nil || d.uiEntry(d.tool).page != s.source.page) {
		s.source, s.dragging = nil, false
		d.endDrag("cancel")
	}
	for {
		ev, ok := g.Event(pointer.Filter{Target: s, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok || s.source == nil || e.PointerID != s.id {
			continue
		}
		pt := e.Position.Round()
		switch e.Kind {
		case pointer.Press:
			s.origin = pt
		case pointer.Drag:
			if !s.dragging {
				delta := pt.Sub(s.origin)
				if delta.X*delta.X+delta.Y*delta.Y < g.Dp(5)*g.Dp(5) {
					continue
				}
				g.Execute(pointer.GrabCmd{Tag: s, ID: s.id})
				s.dragging = true
			}
			points = append(points, dragPoint{phase: "over", source: "workspace", pos: pt})
		case pointer.Release, pointer.Cancel:
			if s.dragging {
				phase := "drop"
				if e.Kind == pointer.Cancel {
					phase = "cancel"
				}
				points = append(points, dragPoint{phase: phase, source: "workspace", pos: pt, paths: []string{s.path}, origin: s.source.page})
			}
			s.source, s.dragging = nil, false
		}
	}
	if s.dragging {
		if _, ok := g.Event(key.Filter{Name: key.NameEscape}); ok {
			s.source, s.dragging = nil, false
			points = append(points, dragPoint{phase: "cancel"})
		}
	}
	return points
}

func (d *Desktop) dragTarget(region UIRegion) dragTarget {
	if d.settings || d.tree.closing != nil || d.pluginModal != nil || d.sessionChanging(d.active) {
		return dragTarget{}
	}
	var id string
	switch region {
	case UILeft:
		if !d.prefs.HideLeft {
			id = d.leftPanel
		}
	case UITab:
		if !d.prefs.HideCenter {
			id = d.tool
		}
	case UIRight:
		if !d.prefs.HideRight {
			id = d.rightPanel
		}
	}
	e := d.uiEntry(id)
	if e == nil || e.closed || e.region != region {
		return dragTarget{}
	}
	t := dragTarget{workspace: d.active, entry: e}
	if e.OnDrag != nil {
		return t
	}
	if e.page != nil && !e.page.closing && d.pageVisible(e) {
		if server := e.page.server; server != nil && server.HasDragHandler() {
			t.server = server
			return t
		}
	}
	return dragTarget{}
}

func (t dragTarget) send(e DragEvent) bool {
	if t.server != nil {
		// A throttled pointer move must not suppress the final drop.
		return t.server.SendDrag(e) || e.Phase == "over" && t.server.HasDragHandler()
	}
	return t.entry.OnDrag != nil && t.entry.OnDrag(e)
}

func (d *Desktop) endDrag(phase string) {
	s := &d.drag
	if t := s.target; t.entry != nil {
		e := s.last
		s.target, s.accepted = dragTarget{}, false
		e.Phase = phase
		t.send(e)
		d.invalidate()
	}
}

func (d *Desktop) finishDrag(g C, toast int) {
	s := &d.drag
	select {
	case done := <-s.pending:
		s.pending = nil
		done()
	default:
	}
	s.mu.Lock()
	points := s.queue
	s.queue = nil
	s.mu.Unlock()
	if m := d.pluginDrop; m != nil && d.settings && d.section == "apla.plugins" {
		for _, pt := range points {
			if pt.source == "system" {
				m.handleDrop(d, pt)
			}
		}
		points = nil
	}
	points = d.filePointer(g, points)
	if t := s.target; t.entry != nil && d.dragTarget(t.entry.region) != t {
		d.endDrag("cancel")
	}
	if len(points) == 0 && s.target.entry == nil {
		return
	}
	// Read the actual clipped layout, including hidden panes, splitters and bottom panels.
	var router input.Router
	router.Frame(g.Ops)
	zones := make(map[UIRegion]image.Rectangle, 3)
	views := make(map[UIRegion]image.Rectangle, 3)
	var treeArea image.Rectangle
	treeRows := make(map[int]image.Rectangle)
	for _, node := range router.AppendSemantics(nil) {
		if name, ok := strings.CutPrefix(node.Desc.Label, dragLabel); ok {
			r := node.Desc.Bounds
			r.Max.Y = min(r.Max.Y, g.Constraints.Max.Y-toast)
			zones[UIRegion(name)] = r
		} else if name, ok := strings.CutPrefix(node.Desc.Label, vueLabel); ok && node.Desc.Description != "" {
			views[UIRegion(name)] = node.Desc.Bounds
		} else if node.Desc.Label == treeDragLabel {
			treeArea = node.Desc.Bounds
		} else if row, ok := strings.CutPrefix(node.Desc.Label, treeRowLabel); ok {
			if index, err := strconv.Atoi(row); err == nil {
				treeRows[index] = node.Desc.Bounds
			}
		}
	}
	// Use clipped row bounds from this frame, including the scroll offset.
	treeTarget := func(t dragTarget, pos image.Point) (*fileNode, image.Rectangle) {
		if t.entry.region != UITab || t.entry.page == nil || !pos.In(treeArea) {
			return nil, image.Rectangle{}
		}
		p := t.entry.page.editor
		if p == nil || p.busy || p.tree.menu.visible || p.tree.mode != "" || p.editMenu.visible {
			return nil, image.Rectangle{}
		}
		rows := p.tree.rows()
		for i, r := range treeRows {
			if i >= 0 && i < len(rows) && pos.In(r) {
				dir := rows[i].directory()
				if !rows[i].Dir {
					if parent := treeRows[slices.Index(rows, dir)]; !parent.Empty() {
						r = parent
					} else {
						r = treeArea
					}
				}
				return dir, r.Intersect(treeArea)
			}
		}
		return p.tree.root, treeArea
	}
	for _, pt := range points {
		if pt.phase == "leave" || pt.phase == "cancel" {
			d.endDrag(pt.phase)
			continue
		}
		var t dragTarget
		var local image.Point
		for region, rect := range zones {
			if pt.pos.In(rect) {
				t = d.dragTarget(region)
				if t.server != nil {
					rect = views[region]
					if !pt.pos.In(rect) {
						t = dragTarget{}
						break
					}
				}
				local = pt.pos.Sub(rect.Min)
				break
			}
		}
		if s.target != t || pt.source != s.last.Source {
			d.endDrag("leave")
		}
		if t.entry == nil {
			continue
		}
		e := DragEvent{Phase: "over", Region: dragRegion(t.entry.region), Source: pt.source, X: float32(g.Metric.PxToDp(local.X)), Y: float32(g.Metric.PxToDp(local.Y)), Types: []string{"Files"}}
		if s.target.entry == nil {
			e.Phase = "enter"
		}
		s.target, s.last, s.position = t, e, pt.pos
		s.accepted = t.send(e)
		if pt.phase == "drop" {
			if !s.accepted || d.dragTarget(t.entry.region) != t {
				d.endDrag("cancel")
				continue
			}
			s.target, s.accepted = dragTarget{}, false
			pt.dir, _ = treeTarget(t, pt.pos)
			d.identifyDrop(t, e, pt)
		}
	}
	if s.accepted && s.target.server == nil {
		rect := zones[s.target.entry.region]
		if dir, area := treeTarget(s.target, s.position); dir != nil {
			rect = area.Intersect(rect)
		}
		paint.FillShape(g.Ops, d.colors.Accent, clip.Stroke{Path: clip.Rect(rect.Inset(g.Dp(2))).Path(), Width: float32(g.Dp(2))}.Op())
	}
}

// A workspace drag belongs to the originating editor. For native drops prefer
// the receiving editor; never pick an arbitrary provider from the map.
func (d *Desktop) dropProvider(t dragTarget, pt dragPoint) (*link.Plugin, string) {
	w := t.workspace
	missing := d.tr("请打开工作区并启用编辑器提供者", "Open a workspace and enable an editor provider")
	if w == nil || w != d.active || w.path == "" || w.client == nil || w.uiSources.Load() == nil {
		return nil, missing
	}
	sources := *w.uiSources.Load()
	var page *pluginPage
	if pt.source == "workspace" {
		current := d.uiEntry(d.tool)
		if pt.origin == nil || current == nil || current.page != pt.origin {
			return nil, missing
		}
		page = pt.origin
	} else if t.entry.page != nil && t.entry.page.editor != nil {
		page = t.entry.page
	}
	if page != nil {
		p := sources[page.owner]
		if page.session != w || page.closing || p == nil || !p.Editor {
			return nil, missing
		}
		return p, ""
	}
	var provider *link.Plugin
	for _, p := range sources {
		if p.Editor {
			if provider != nil {
				return nil, d.tr("已启用多个编辑器，请从目标编辑器的文件树拖入", "Multiple editors enabled. Drag from the desired editor's file tree.")
			}
			provider = p
		}
	}
	if provider == nil {
		return nil, missing
	}
	return provider, ""
}

// Recognition runs on the originating core. A late result cannot follow a
// tab switch, a new installation or a different workspace with the same path.
func (d *Desktop) identifyDrop(t dragTarget, e DragEvent, pt dragPoint) {
	w := t.workspace
	fail := func(message string) { e.Phase = "cancel"; t.send(e); d.notify(message, true) }
	provider, problem := d.dropProvider(t, pt)
	if problem != "" {
		fail(problem)
		return
	}
	if d.drag.pending != nil {
		fail(d.tr("正在识别上一批文件", "Still identifying the previous drop"))
		return
	}
	paths := pt.paths
	if len(paths) == 0 || len(paths) > 64 {
		fail(d.tr("请拖入 1 至 64 个文件或目录", "Drop 1 to 64 files or folders"))
		return
	}
	if pt.dir != nil && e.Source == "workspace" && pt.origin == t.entry.page && len(paths) == 1 {
		p := pt.origin.editor
		for _, src := range p.tree.rows() {
			if src.rel() == paths[0] {
				p.tree.paste(p, pt.dir, src)
				d.invalidate()
				return
			}
		}
	}
	if e.Source == "system" {
		var upload bool
		paths, upload, problem = d.systemDropPaths(w, paths, pt.dir != nil && t.entry.page.editor.tree.upload)
		if problem != "" {
			fail(problem)
			return
		}
		if upload {
			t.entry.page.editor.uploadFiles(pt.dir, pt.paths)
			d.invalidate()
			return
		}
	}
	ctx := w.bind(w.ctx)
	pending := make(chan func(), 1)
	d.drag.pending = pending
	w.calls.Add(1)
	go func() {
		defer w.calls.Add(-1)
		var result struct{ Items []DragItem }
		err := w.client.CallVersion(ctx, provider.ID, provider.Version, provider.ID+".identify", map[string]any{"paths": paths}, &result)
		if err == nil {
			err = validateDrop(paths, result.Items)
		}
		pending <- func() {
			if ctx.Err() != nil || d.dragTarget(t.entry.region) != t || !w.currentUISource(ctx, provider.ID) {
				e.Phase = "cancel"
				t.send(e)
				return
			}
			if err != nil {
				fail(err.Error())
				return
			}
			e.Phase, e.Items = "drop", result.Items
			t.send(e)
			d.invalidate()
		}
		d.invalidate()
	}()
}

// Only a drop on an upload-capable file tree can import local files. Never
// pass a local absolute path to identify, including on an SSH workspace.
func (d *Desktop) systemDropPaths(w *workspaceSession, files []string, canUpload bool) (paths []string, upload bool, problem string) {
	remote := strings.HasPrefix(w.endpoint, sshPrefix)
	if remote && !canUpload {
		return nil, false, d.tr("远程工作区请从工作区文件树拖入", "Drag from the remote workspace tree")
	}
	invalid := d.tr("只能识别当前工作区内的文件或目录", "Only files or folders inside this workspace are allowed")
	for _, name := range files {
		if !filepath.IsAbs(name) || filepath.Clean(name) != filepath.FromSlash(name) {
			return nil, false, invalid
		}
		rel, err := filepath.Rel(w.path, name)
		if remote || err != nil || !filepath.IsLocal(rel) {
			if !canUpload {
				return nil, false, invalid
			}
			upload = true
			continue
		}
		rel = filepath.ToSlash(rel)
		if !treePath(rel) {
			return nil, false, invalid
		}
		paths = append(paths, rel)
	}
	if upload && len(paths) > 0 {
		return nil, false, d.tr("请分开拖入工作区内和工作区外的文件", "Drop workspace and external files separately")
	}
	return paths, upload, ""
}

func validateDrop(paths []string, items []DragItem) error {
	invalid := errors.New("无效的文件识别结果")
	if len(items) == 0 || len(items) != len(paths) || len(items) > 64 {
		return invalid
	}
	for i, item := range items {
		if !treePath(item.Path) || path.Base(item.Path) != item.Name || (item.Kind != "file" && item.Kind != "directory") || item.Size < 0 || item.Path != paths[i] {
			return invalid
		}
	}
	return nil
}

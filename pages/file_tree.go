package pages

import (
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

var (
	treeFileIcon    = navIcon(icons.ActionDescription)
	treeDoneIcon    = navIcon(icons.NavigationCheck)
	treeCodeIcon    = navIcon(icons.ActionCode)
	treeImageIcon   = navIcon(icons.ImagePhoto)
	treeBuildIcon   = navIcon(icons.ActionBuild)
	treeConfigIcon  = navIcon(icons.ActionSettings)
	treeLicenseIcon = navIcon(icons.ActionCopyright)
)

type treeEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

type treeDecoration struct {
	Tone, Badge string
}

type fileNode struct {
	treeEntry
	decoration treeDecoration
	listed     time.Time
	parent     *fileNode
	children   []*fileNode
	expanded   bool
}

// Only names returned by the editor provider or validated single components enter the tree.
// The root has no name. Its absolute display path never enters an RPC.
func (n *fileNode) rel() string {
	if n.parent == nil {
		return ""
	}
	return path.Join(n.parent.rel(), n.Name)
}

func (n *fileNode) directory() *fileNode {
	if n.Dir {
		return n
	}
	return n.parent
}

func treePath(rel string) bool {
	return rel != "." && fs.ValidPath(rel) && !strings.ContainsAny(rel, "\\:\x00")
}

func treeName(name string) bool {
	return treePath(name) && !strings.Contains(name, "/")
}

type treeMatches struct {
	Matches []struct {
		Path, Text   string
		Line, Column int
	}
	Truncated bool
}

type fileTree struct {
	root, selected        *fileNode
	visible               []*fileNode
	list, results, target widget.List
	mode                  string
	menu                  contextMenu
	clipboard             *fileNode
	cut                   bool
	pressed               *fileNode
	name, query           widget.Editor
	focus                 bool
	searched              string
	hits                  treeMatches
	changes, upload       bool
	changedAt             time.Time
	decorating            chan func()
}

// Preserve child identities across listings, including folded subtrees. A
// replaced or removed selection falls back to its nearest surviving parent.
func (t *fileTree) replace(dir *fileNode, entries []treeEntry) {
	old := make(map[treeEntry]*fileNode, len(dir.children))
	for _, child := range dir.children {
		old[child.treeEntry] = child
	}
	dir.children = make([]*fileNode, 0, len(entries))
	for _, e := range entries {
		if !treeName(e.Name) {
			continue
		}
		child := old[e]
		if child == nil {
			child = &fileNode{treeEntry: e, parent: dir}
		}
		dir.children = append(dir.children, child)
		delete(old, e)
	}
	for n := t.clipboard; n != nil && n != dir; n = n.parent {
		if n.parent == dir && old[n.treeEntry] == n {
			t.clipboard = nil
			break
		}
	}
	for n := t.selected; n != nil && n != dir; n = n.parent {
		if n.parent == dir && old[n.treeEntry] == n {
			t.selected = dir
			break
		}
	}
	t.visible = nil
}

func (t *fileTree) rows() []*fileNode {
	if t.visible == nil {
		var visit func(*fileNode)
		visit = func(n *fileNode) {
			if n.expanded {
				for _, child := range n.children {
					t.visible = append(t.visible, child)
					visit(child)
				}
			}
		}
		visit(t.root)
	}
	return t.visible
}

func (t *fileTree) ensureRoot() {
	if t.root == nil {
		t.root = &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
		t.selected = t.root
	}
}

// Refresh just the requested branch. A directory may have moved or been
// replaced since the provider identified it, even if its row is cached.
func (t *fileTree) revealDirectory(p *codePage, rel string) {
	if rel != "" && !treePath(rel) {
		p.message = p.d.tr("无效的工作区目录", "Invalid workspace directory")
		return
	}
	if t.mode != "" && t.mode != "search" {
		p.message = p.d.tr("请先完成文件树中的操作", "Finish the current file tree operation first")
		return
	}
	p.hidden = false
	if p.active != nil {
		p.active.focus = false
	}
	p.editMenu.close()
	t.menu.close()
	t.mode, t.focus = "", false
	t.ensureRoot()
	var visit func(*fileNode, string)
	visit = func(dir *fileNode, rest string) {
		t.listDir(p.request, dir, func() {
			dir.expanded = true
			if rest == "" {
				t.selected = dir
				t.list.ScrollTo(max(0, slices.Index(t.rows(), dir)))
				return
			}
			name, tail, _ := strings.Cut(rest, "/")
			for _, child := range dir.children {
				if child.Dir && child.Name == name {
					visit(child, tail)
					return
				}
			}
			p.message = p.d.tr("找不到目录：", "Directory not found: ") + rel
		})
	}
	visit(t.root, rel)
}

func (t *fileTree) refresh(p *codePage) {
	if p.busy {
		return
	}
	t.ensureRoot()
	if t.mode != "search" {
		t.mode = ""
	}
	t.syncDirs(p.request, []*fileNode{t.root})
}

type treeRequest func(string, any, any, func()) bool

// Chain one request at a time. Only descend into directories still present
// in the new listing, and leave collapsed branches untouched until reopened.
func (t *fileTree) syncDirs(request treeRequest, dirs []*fileNode) {
	dir := dirs[0]
	t.listDir(request, dir, func() {
		dirs = dirs[1:]
		if dir.expanded {
			for _, child := range dir.children {
				if child.expanded {
					dirs = append(dirs, child)
				}
			}
		}
		if len(dirs) > 0 {
			t.syncDirs(request, dirs)
		}
	})
}

func (t *fileTree) listDir(request treeRequest, dir *fileNode, done func()) {
	var result struct {
		Entries         []treeEntry
		Changes, Upload bool
		Decorations     map[string]treeDecoration
	}
	var params any = map[string]string{"path": dir.rel()}
	if dir == t.root && t.changes {
		params = map[string]any{"path": "", "refresh": true}
	}
	started := time.Now()
	request("list", params, &result, func() {
		if dir == t.root {
			t.changes, t.upload = result.Changes, result.Upload
		}
		t.replace(dir, result.Entries)
		dir.listed = started
		dir.decorate(result.Decorations)
		done()
	})
}

func (dir *fileNode) decorate(marks map[string]treeDecoration) {
	for _, child := range dir.children {
		mark := marks[child.Name]
		switch mark.Tone {
		case "added", "modified", "deleted", "conflict", "ignored":
			if len(mark.Badge) != 1 || !strings.Contains("AMDRU!", mark.Badge) {
				mark.Badge = ""
			}
		default:
			mark = treeDecoration{}
		}
		child.decoration = mark
	}
}

// Refresh only the decorations of visible rows. Keep this separate from the
// foreground queue so a slow provider never disables editing or changes focus.
func (t *fileTree) refreshDecorations(g C, p *codePage) {
	if !t.changes || p.busy || t.mode != "" || t.menu.visible || t.decorating != nil {
		return
	}
	rows, pos := t.rows(), t.list.Position
	var next time.Time
	for i := pos.First; i < min(pos.First+pos.Count, len(rows)); i++ {
		dir := rows[i].parent
		due := dir.listed.Add(15 * time.Second)
		if dir.listed.Before(t.changedAt) || !g.Now.Before(due) {
			started := time.Now()
			dir.listed = started
			t.decorating = make(chan func(), 1)
			var result struct{ Decorations map[string]treeDecoration }
			p.call("list", map[string]string{"path": dir.rel()}, &result, t.decorating, func(problem string) {
				t.decorating = nil
				if problem == "" && dir.listed == started && !started.Before(t.changedAt) {
					dir.decorate(result.Decorations)
				}
			})
			return
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	if !next.IsZero() {
		g.Execute(op.InvalidateCmd{At: next})
	}
}

func (t *fileTree) selectNode(p *codePage, n *fileNode) {
	t.selected = n
	if !n.Dir {
		p.openTreeFile(n.rel())
		return
	}
	n.expanded = !n.expanded
	t.visible = nil
	if n.expanded {
		t.syncDirs(p.request, []*fileNode{n})
	}
}

func (t *fileTree) begin(mode string) {
	t.menu.close()
	t.mode = mode
	t.target.Position = layout.Position{}
	t.name = widget.Editor{SingleLine: true, Submit: true}
	if mode == "rename" {
		t.name.SetText(t.selected.Name)
		end := t.name.Len()
		if !t.selected.Dir {
			if ext := utf8.RuneCountInString(path.Ext(t.selected.Name)); ext < end {
				end -= ext
			}
		}
		t.name.SetCaret(end, 0)
	}
	t.focus = mode != "delete"
}

func (t *fileTree) submit(p *codePage) {
	if p.busy {
		return
	}
	n, mode, name := t.selected, t.mode, t.name.Text()
	if mode != "delete" && !treeName(name) {
		p.message = "请输入单个名称，不能包含路径或分隔符"
		if p.d != nil {
			p.message = p.d.tr(p.message, "Enter a name without paths or separators")
		}
		return
	}
	if mode == "rename" || mode == "delete" {
		if n == t.root || !p.canChange(n.rel()) {
			return
		}
	}
	var result struct{ OK bool }
	switch mode {
	case "delete":
		p.request("delete", map[string]string{"path": n.rel()}, &result, func() {
			if t.clipboard != nil && underFile(t.clipboard.rel(), n.rel()) {
				t.clipboard = nil
			}
			p.deleted(n.rel())
			t.selected = n.parent
			n.parent.children = slices.DeleteFunc(n.parent.children, func(child *fileNode) bool { return child == n })
			t.changed()
		})
	case "rename":
		if name == n.Name {
			t.mode = ""
			return
		}
		from, to := n.rel(), path.Join(n.parent.rel(), name)
		p.request("rename", map[string]string{"path": from, "to": to}, &result, func() {
			p.renamed(from, to)
			n.Name = name
			t.changed()
			t.listDir(p.request, n.parent, func() {
				if i := slices.Index(t.rows(), n); i >= 0 {
					t.list.ScrollTo(i)
				}
			})
		})
	case "file", "folder":
		dir := n.directory()
		e := treeEntry{Name: name, Dir: mode == "folder"}
		target := path.Join(dir.rel(), name)
		p.request("create", map[string]any{"path": target, "dir": e.Dir}, &result, func() {
			t.changed()
			dir.expanded = true
			t.listDir(p.request, dir, func() {
				for i, child := range t.rows() {
					if child.parent == dir && child.treeEntry == e {
						t.selected = child
						t.list.ScrollTo(i)
						if !e.Dir {
							p.openFile(target, 0, 0)
						}
						break
					}
				}
			})
		})
	}
}

func (t *fileTree) changed() {
	t.changedAt = time.Now()
	t.mode, t.visible = "", nil
	t.searched, t.hits = "", treeMatches{}
}

func (t *fileTree) startSearch(g C) {
	t.menu.close()
	t.mode, t.focus = "search", true
	t.query.SingleLine, t.query.Submit = true, true
	t.query.SetCaret(t.query.Len(), 0)
	g.Execute(op.InvalidateCmd{})
}

func (t *fileTree) search(p *codePage) {
	q := t.query.Text()
	if p.busy || q == "" {
		return
	}
	var result treeMatches
	p.request("search", map[string]string{"query": q}, &result, func() {
		t.searched, t.hits = q, result
		t.results.Position = layout.Position{}
	})
}

// Use the page's button namespace so closing the page also releases its rows.
func (t *fileTree) button(d *Desktop, p *codePage, id, title string, enabled, selected bool, content func(listText) W, click func()) W {
	return func(g C) D {
		b := d.button(p.prefix + "tree:" + id)
		if !enabled {
			g = g.Disabled()
		}
		if b.Clicked(g) && enabled {
			click()
			d.invalidate()
		}
		return b.Layout(g, func(g C) D {
			semantic.Button.Add(g.Ops)
			semantic.DescriptionOp(title).Add(g.Ops)
			semantic.SelectedOp(selected).Add(g.Ops)
			hot := enabled && (b.Hovered() || g.Focused(b))
			if enabled {
				pointer.CursorPointer.Add(g.Ops)
			}
			child := content(d.listColors(selected, hot && !selected))
			if selected {
				child = box(d.color("list.activeSelectionBackground", d.colors.Selection), 5, child)
			} else if hot {
				child = box(d.color("list.hoverBackground", d.colors.hover()), 5, child)
			}
			if g.Focused(b) {
				edge := d.color("list.focusOutline", d.color("focusBorder", d.colors.Accent))
				return widget.Border{Color: edge, Width: 1, CornerRadius: 5}.Layout(g, child)
			}
			return child(g)
		})
	}
}

func (t *fileTree) collapseAll() {
	// Include cached descendants of already folded directories.
	var fold func(*fileNode)
	fold = func(n *fileNode) {
		for _, child := range n.children {
			if child.Dir {
				child.expanded = false
				fold(child)
			}
		}
	}
	fold(t.root)
	t.visible, t.selected, t.list.Position = nil, t.root, layout.Position{}
}

func (t *fileTree) toolbar(g C, d *Desktop, p *codePage) D {
	root := strings.ReplaceAll(p.root, "\\", "/")
	name := path.Base(root)
	if name == "." || name == "/" {
		name = d.tr("工作区", "Workspace")
	}
	label := t.button(d, p, "node:", root, !p.busy && t.mode == "", false, func(c listText) W {
		l := material.Label(d.Theme, 13, name)
		l.Font.Weight, l.MaxLines, l.Color = font.SemiBold, 1, c.normal
		l.Font = d.textFont(l.Font)
		arrow := collapseIcon
		if t.root.expanded {
			arrow = downIcon
		}
		return inset(3, 3, row(4, fixed(glyph(arrow, 16, c.muted)), grow(l.Layout)))
	}, func() { t.selectNode(p, t.root) })
	menu := d.fileMenuButton(p.prefix+"tree:menu", d.tr("文件树菜单", "File tree menu"), !p.busy && t.mode == "", t.menu.visible, func() {
		p.editMenu.close()
		t.selected = t.root
		t.menu.openAt(g, image.Pt(g.Constraints.Max.X, g.Constraints.Max.Y))
	})
	parts := []layout.FlexChild{grow(label)}
	if t.changes {
		changes := t.button(d, p, "changes", d.tr("文件变更", "File Changes"), !p.busy && t.mode == "", false, func(c listText) W {
			return inset(6, 2, glyph(fileActionIcons["viewChanges"], 18, c.muted))
		}, func() {
			t.menu.close()
			p.editMenu.close()
			t.openChanges(p.request, t.root)
		})
		parts = append(parts, fixed(changes))
	}
	return layout.Center.Layout(g, func(g C) D {
		g.Constraints.Min.X = g.Constraints.Max.X
		return inset(3, 0, row(1, append(parts, fixed(menu))...))(g)
	})
}

func (n *fileNode) icon(d *Desktop, muted color.NRGBA) (*widget.Icon, color.NRGBA) {
	name := strings.ToLower(n.Name)
	if n.Dir {
		icon := folderIcon
		if n.expanded {
			icon = toolIcons["apla.workspace"]
		}
		switch name {
		case "src", "cmd", "plugins", ".vscode", "docs", "doc":
			return icon, d.color("charts.blue", rgb(0x409bd2))
		case "dist", "build", "pages":
			return icon, d.color("charts.orange", rgb(0xdd8654))
		}
		return icon, d.color("descriptionForeground", rgb(0x8da4b0))
	}
	switch name {
	case "license", "license.md":
		return treeLicenseIcon, d.color("charts.orange", rgb(0xe37d42))
	case "makefile", "dockerfile":
		return treeBuildIcon, d.color("charts.red", rgb(0xd96556))
	}
	key := name
	if _, ok := setiIcons[key]; !ok {
		key = path.Ext(name)
	}
	if icon, ok := setiIcons[key]; ok {
		bg := d.color("sideBar.background", d.colors.Surface)
		if int(bg.R)+int(bg.G)+int(bg.B) >= 384 {
			return icon.icon, rgb(icon.light)
		}
		return icon.icon, rgb(icon.dark)
	}
	switch key {
	case ".rs":
		return treeCodeIcon, d.color("charts.orange", rgb(0xda8632))
	case ".sh":
		return treeCodeIcon, d.color("charts.green", rgb(0x389d78))
	case ".yaml", ".yml", ".toml", ".ini":
		return treeConfigIcon, d.color("charts.yellow", rgb(0xc89a36))
	case ".png", ".jpg", ".jpeg", ".svg", ".webp", ".gif":
		return treeImageIcon, d.color("charts.purple", rgb(0xa378c9))
	}
	return treeFileIcon, muted
}

func (mark treeDecoration) color(d *Desktop, c listText) color.NRGBA {
	added, modified, conflict := rgb(0x167340), rgb(0x945409), rgb(0x9c3b87)
	bg := d.color("sideBar.background", d.colors.Surface)
	if int(bg.R)+int(bg.G)+int(bg.B) < 384 {
		added, modified, conflict = rgb(0x82d69b), rgb(0xf1c275), rgb(0xff9ede)
	}
	switch mark.Tone {
	case "added":
		return d.color("gitDecoration.addedResourceForeground", added)
	case "modified":
		return d.color("gitDecoration.modifiedResourceForeground", modified)
	case "deleted":
		return d.color("gitDecoration.deletedResourceForeground", d.colors.Danger)
	case "conflict":
		return d.color("gitDecoration.conflictingResourceForeground", conflict)
	case "ignored":
		return d.color("gitDecoration.ignoredResourceForeground", c.muted)
	}
	return c.normal
}

func (t *fileTree) node(g C, d *Desktop, p *codePage, n *fileNode) D {
	rel := n.rel()
	dims := t.button(d, p, "node:"+rel, rel, !p.busy && t.mode == "", n == t.selected, func(c listText) W {
		icon, fg := n.icon(d, c.muted)
		label := c.normal
		if n != t.selected {
			if n.decoration.Tone != "" {
				label = n.decoration.color(d, c)
			} else if !n.Dir && rel == p.activePath() {
				label = d.color("list.highlightForeground", c.accent)
			}
		}
		if t.cut && t.clipboard == n {
			label = c.muted
		}
		name := material.Label(d.Theme, 13, n.Name)
		name.MaxLines, name.Color, name.Font.Weight = 1, label, font.Medium
		name.Font = d.textFont(name.Font)
		parts := []layout.FlexChild{fixed(glyph(icon, 16, fg)), grow(name.Layout)}
		if badge := n.decoration.Badge; badge != "" {
			parts = append(parts, fixed(d.label(badge, 11, label, true)))
		}
		line := row(5, parts...)
		// Reserve room for a readable file name even deep in a narrow tree.
		guides := min(unit.Dp(12*strings.Count(rel, "/")), max(0, g.Metric.PxToDp(g.Constraints.Max.X)-104))
		indent := guides
		if n.Dir {
			arrow := collapseIcon
			if n.expanded {
				arrow = downIcon
			}
			line = row(0, fixed(glyph(arrow, 17, c.muted)), grow(line))
		} else {
			indent += 17
		}
		return func(g C) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			height := min(g.Constraints.Max.Y, max(g.Dp(22), g.Sp(22)))
			g.Constraints.Min.Y, g.Constraints.Max.Y = height, height
			for x := g.Dp(11); x < g.Dp(guides); x += max(1, g.Dp(12)) {
				paint.FillShape(g.Ops, d.color("tree.indentGuidesStroke", d.colors.Border), clip.Rect(image.Rect(x, 0, x+1, height)).Op())
			}
			return layout.Inset{Left: indent + 3, Right: 4, Top: 1, Bottom: 1}.Layout(g, line)
		}
	}, func() { t.selectNode(p, n) })(g)
	if t.mode == "" && !p.busy {
		d.fileDragSource(g, &n.treeEntry, dims.Size, p, rel)
		if _, ok := secondaryPress(g, n, dims.Size); ok {
			t.pressed = n
		}
	}
	return dims
}

func (t *fileTree) input(g C, d *Desktop, p *codePage, e *widget.Editor, hint string, submit func()) D {
	e.ReadOnly = p.busy
	for ev, ok := e.Update(g); ok; ev, ok = e.Update(g) {
		if _, ok := ev.(widget.SubmitEvent); ok && !p.busy {
			submit()
		}
	}
	if ev, ok := g.Event(key.Filter{Focus: e, Name: key.NameEscape}); ok && ev.(key.Event).State == key.Press && !p.busy {
		t.mode = ""
		d.invalidate()
	}
	dims := d.field(e, hint)(g)
	if t.focus {
		g.Execute(key.FocusCmd{Tag: e})
		t.focus = false
	}
	return dims
}

func (t *fileTree) confirmDelete(g C, d *Desktop, p *codePage) D {
	title := d.tr("确认删除文件？", "Delete file?")
	if t.selected.Dir {
		title = d.tr("确认删除空目录？", "Delete empty folder?")
	}
	location := func(g C) D {
		t.target.Axis = layout.Vertical
		g.Constraints.Max.Y = min(g.Dp(54), g.Constraints.Max.Y/3)
		return d.themedList(&t.target).Layout(g, 1, func(g C, _ int) D { return d.label(t.selected.rel(), 12, d.colors.Text, false)(g) })
	}
	return inset(3, 3, col(5, fixed(d.label(title, 13, d.colors.Danger, true)), fixed(location), fixed(row(5,
		grow(d.action(p.prefix+"tree:cancel", d.tr("取消", "Cancel"), false, !p.busy, func() { t.mode = "" })),
		grow(d.action(p.prefix+"tree:confirm:delete", d.tr("删除", "Delete"), true, !p.busy, func() { t.submit(p) })),
	))))(g)
}

func (t *fileTree) editName(g C, d *Desktop, p *codePage) D {
	mode := t.mode
	hint := d.tr("文件名", "File name")
	dir := t.selected.Dir
	if mode == "file" || mode == "folder" {
		dir = mode == "folder"
	}
	if dir {
		hint = d.tr("目录名", "Folder name")
	}
	depth := strings.Count(t.selected.rel(), "/")
	if mode != "rename" && t.selected != t.root {
		depth++
	}
	indent := min(unit.Dp(depth*12+4), max(0, g.Metric.PxToDp(g.Constraints.Max.X)-150))
	action := func(id, title string, icon *widget.Icon, fn func()) layout.FlexChild {
		return fixed(t.button(d, p, id, title, !p.busy, false, func(c listText) W { return inset(3, 4, glyph(icon, 16, c.normal)) }, fn))
	}
	submit := func() { t.submit(p) }
	return layout.Inset{Left: indent}.Layout(g, row(2,
		grow(func(g C) D { return t.input(g, d, p, &t.name, hint, submit) }),
		action("confirm:"+mode, d.tr("确定", "Confirm"), treeDoneIcon, submit),
		action("cancel", d.tr("取消", "Cancel"), closeIcon, func() { t.mode = "" }),
	))
}

func (t *fileTree) searchView(g C, d *Desktop, p *codePage) D {
	submit := func() { t.search(p) }
	editor := func(g C) D {
		return t.input(g, d, p, &t.query, d.tr("搜索工作区文本", "Search workspace"), submit)
	}
	buttons := func(g C) D {
		return row(5,
			grow(d.action(p.prefix+"tree:back", d.tr("返回", "Back"), false, true, func() { t.mode = "" })),
			grow(d.action(p.prefix+"tree:find", d.tr("搜索", "Search"), true, !p.busy && t.query.Len() > 0, submit)),
		)(g)
	}
	status := func(g C) D {
		text := d.tr("输入文本，按回车搜索", "Press Enter to search")
		if t.searched != "" && t.searched == t.query.Text() {
			text = fmt.Sprintf(d.tr("%d 处匹配", "Matches: %d"), len(t.hits.Matches))
			if t.hits.Truncated {
				text += d.tr(" · 仅部分结果", " · Partial")
			}
		}
		return d.singleLine(text, d.color("sideBar.foreground", d.colors.Muted))(g)
	}
	results := func(g C) D {
		if t.query.Text() != t.searched {
			return D{Size: g.Constraints.Min}
		}
		t.results.Axis = layout.Vertical
		return d.themedList(&t.results).Layout(g, len(t.hits.Matches), func(g C, i int) D {
			m := t.hits.Matches[i]
			pos := fmt.Sprintf("%d:%d", m.Line, m.Column)
			parent, name := path.Split(m.Path)
			if parent != "" {
				name += " · " + parent
			}
			return t.button(d, p, "match:"+strconv.Itoa(i), m.Path+":"+pos, !p.busy && treePath(m.Path), false, func(c listText) W {
				return inset(4, 5, col(2,
					fixed(row(4, grow(d.singleLine(name, c.accent)), fixed(d.singleLine(pos, c.muted)))),
					fixed(d.singleLine(strings.TrimSpace(m.Text), c.normal)),
				))
			}, func() { p.openFile(m.Path, m.Line, m.Column) })(g)
		})
	}
	return col(5, fixed(editor), fixed(buttons), fixed(status), fixed(d.rule), grow(results))(g)
}

func (t *fileTree) draw(g C, d *Desktop, p *codePage) D {
	select {
	case complete := <-t.decorating:
		complete()
	default:
	}
	if t.root == nil && !p.busy && t.mode != "search" && !d.sessionChanging(p.page.session) {
		t.refresh(p)
	}
	body := func(g C) D {
		if t.mode == "search" {
			return inset(3, 4, func(g C) D { return t.searchView(g, d, p) })(g)
		}
		if t.root == nil {
			return inset(6, 4, d.sub(d.tr("正在读取工作区…", "Loading workspace…")))(g)
		}
		header := func(g C) D {
			if t.mode == "delete" {
				return t.confirmDelete(g, d, p)
			}
			return fileHeader(g, func(g C) D { return t.toolbar(g, d, p) })
		}
		list := func(g C) D {
			nodes := t.rows()
			length, edit := len(nodes), -1
			create := t.mode == "file" || t.mode == "folder"
			if create {
				edit = slices.Index(nodes, t.selected) + 1
				length++
			} else if t.mode == "rename" {
				edit = slices.Index(nodes, t.selected)
			}
			if length == 0 && !p.busy && t.root.children != nil && t.root.expanded {
				if g.Constraints.Max.X < g.Sp(240) || g.Constraints.Max.Y < g.Sp(120) {
					return inset(8, 5, d.sub(d.tr("空目录，点击「…」或右键新建", "Empty folder. Click … or right-click to create.")))(g)
				}
				fg := d.color("sideBar.foreground", d.colors.Muted)
				return layout.Center.Layout(g, func(g C) D {
					g.Constraints.Min.X = g.Constraints.Max.X
					center := func(w W) layout.FlexChild { return fixed(func(g C) D { return layout.Center.Layout(g, w) }) }
					return col(8,
						center(glyph(toolIcons["apla.workspace"], 34, fg)),
						center(d.label(d.tr("文件夹为空", "Empty folder"), 14, d.color("sideBar.foreground", d.colors.Text), true)),
						center(d.sub(d.tr("右键或点击「…」新建文件或文件夹", "Right-click or use … to create a file or folder"))),
					)(g)
				})
			}
			t.list.Axis = layout.Vertical
			view := d.themedList(&t.list)
			view.Track.MinorPadding, view.Indicator.MinorWidth = 1, 3
			return view.Layout(g, length, func(g C, i int) D {
				if i == edit {
					return t.editName(g, d, p)
				}
				if create && i > edit {
					i--
				}
				dims := t.node(g, d, p, nodes[i])
				defer clip.Rect{Max: dims.Size}.Push(g.Ops).Pop()
				semantic.LabelOp(treeRowLabel + strconv.Itoa(i)).Add(g.Ops)
				return dims
			})
		}
		return col(0, fixed(header), fixed(d.rule), grow(inset(3, 2, list)))(g)
	}
	t.pressed = nil
	dims := box(d.color("sideBar.background", d.colors.Surface), 0, body)(g)
	if t.mode == "" && !p.busy && t.root != nil {
		area := clip.Rect{Max: dims.Size}.Push(g.Ops)
		semantic.LabelOp(treeDragLabel).Add(g.Ops)
		area.Pop()
		if pos, ok := secondaryPress(g, t, dims.Size); ok {
			t.selected = t.pressed
			if t.selected == nil {
				t.selected = t.root
			}
			p.editMenu.close()
			t.menu.openAt(g, pos)
		}
		if t.menu.visible {
			t.menu.draw(g, d, t.actions(g, d, p))
		}
	} else {
		t.menu.close()
	}
	t.refreshDecorations(g, p)
	return dims
}

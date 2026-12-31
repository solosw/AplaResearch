package pages

import (
	"io"
	"path"
	"slices"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

var fileActionIcons = map[string]*widget.Icon{
	"file": navIcon(icons.ContentAdd), "folder": addFolderIcon,
	"viewChanges": navIcon(icons.ActionCompareArrows),
	"upload":      navIcon(icons.FileFileUpload), "reveal": folderIcon, "external": navIcon(icons.ActionOpenInNew),
	"toggle": folderIcon, "open": treeFileIcon,
	"cut": navIcon(icons.ContentContentCut), "copy": navIcon(icons.ContentContentCopy), "paste": navIcon(icons.ContentContentPaste),
	"path": navIcon(icons.ContentLink), "relative": navIcon(icons.ActionSubject),
	"search": navIcon(icons.ActionSearch), "refresh": refreshIcon, "collapse": navIcon(icons.NavigationUnfoldLess),
	"rename": navIcon(icons.ContentCreate), "delete": navIcon(icons.ActionDelete),
	"save": navIcon(icons.ContentSave), "select": navIcon(icons.ContentSelectAll),
	"find": navIcon(icons.ActionFindInPage), "replace": navIcon(icons.ActionFindReplace), "goto": navIcon(icons.ActionInput),
	"wrap": navIcon(icons.EditorWrapText), "format": treeCodeIcon, "tree": navIcon(icons.ActionViewColumn), "editor": treeFileIcon,
}

func (d *Desktop) fileMenuButton(id, title string, enabled, open bool, click func()) W {
	return func(g C) D {
		if !enabled {
			g = g.Disabled()
		}
		return d.navClickable(d.button(id), title, open, func(hot bool) W {
			tint := d.colors.Muted
			if open || hot && enabled {
				tint = d.colors.Accent
			}
			icon := inset(6, 2, glyph(folderActionsIcon, 18, tint))
			if open || hot && enabled {
				return box(d.color("toolbar.hoverBackground", d.colors.hover()), 5, icon)
			}
			return icon
		}, func() {
			if enabled {
				click()
			}
		})(g)
	}
}

func (t *fileTree) canOpenChanges(n *fileNode) bool {
	return t.changes && (n == t.root || !n.Dir && n.decoration.Tone != "" && n.decoration.Tone != "ignored")
}

func (t *fileTree) openChanges(request treeRequest, n *fileNode) {
	if t.canOpenChanges(n) {
		request("openChanges", map[string]string{"path": n.rel()}, nil, func() {})
	}
}

func (t *fileTree) actions(g C, d *Desktop, p *codePage) []contextAction {
	n := t.selected
	var items []contextAction
	add := func(id, title string, run func()) {
		items = append(items, contextAction{id: p.prefix + "tree:" + id, title: title, icon: fileActionIcons[id], danger: id == "delete", run: run})
	}
	separator := func() { items = append(items, contextAction{}) }
	edit := func(mode string) func() {
		return func() {
			t.begin(mode)
			if mode != "delete" {
				i := slices.Index(t.rows(), n)
				if mode != "rename" {
					i++
				}
				if i < t.list.Position.First || i >= t.list.Position.First+t.list.Position.Count-1 {
					t.list.ScrollTo(max(0, i-1))
				}
			}
		}
	}
	if n.Dir {
		add("file", d.tr("新建文件", "New File"), edit("file"))
		add("folder", d.tr("新建文件夹", "New Folder"), edit("folder"))
		if t.upload {
			add("upload", d.tr("上传文件…", "Upload Files…"), func() { p.uploadFiles(n, nil) })
		}
		title := d.tr("展开文件夹", "Expand Folder")
		if n.expanded {
			title = d.tr("折叠文件夹", "Collapse Folder")
		}
		add("toggle", title, func() { t.selectNode(p, n) })
	} else {
		add("open", d.tr("打开", "Open"), func() { p.openTreeFile(n.rel()) })
		add("external", d.tr("使用系统应用打开", "Open in Default App"), func() { p.openExternal(n.rel()) })
		if t.canOpenChanges(n) {
			add("viewChanges", d.tr("查看变更", "View Changes"), func() { t.openChanges(p.request, n) })
		}
	}
	if p.page != nil && p.page.session.endpoint == "本机" {
		add("reveal", d.tr("在系统文件夹中显示", "Show in File Manager"), func() { p.revealFile(n) })
	}
	separator()
	if n != t.root {
		add("cut", d.tr("剪切", "Cut"), func() { t.clipboard, t.cut = n, true })
		add("copy", d.tr("复制", "Copy"), func() { t.clipboard, t.cut = n, false })
	}
	if n.Dir {
		var paste func()
		if src := t.clipboard; src != nil && !underFile(n.rel(), src.rel()) && (!t.cut || src.parent != n) {
			paste = func() { t.paste(p, n, nil) }
		}
		add("paste", d.tr("粘贴", "Paste"), paste)
	}
	copyPath := func(text string) func() {
		return func() {
			g.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
		}
	}
	absolute := p.root
	if n != t.root {
		sep := "/"
		if strings.Contains(p.root, "\\") {
			sep = "\\"
		}
		absolute = strings.TrimRight(p.root, "/\\") + sep + strings.ReplaceAll(n.rel(), "/", sep)
	}
	add("path", d.tr("复制路径", "Copy Path"), copyPath(absolute))
	if n != t.root {
		add("relative", d.tr("复制相对路径", "Copy Relative Path"), copyPath(n.rel()))
	}
	separator()
	add("search", d.tr("搜索工作区文本", "Search Workspace"), func() { t.startSearch(g) })
	add("refresh", d.tr("刷新文件树", "Refresh Explorer"), func() { t.refresh(p) })
	add("collapse", d.tr("折叠所有目录", "Collapse All"), t.collapseAll)
	if n == t.root && p.active != nil {
		add("editor", d.tr("仅显示编辑器", "Show Editor Only"), func() { p.hidden = true; p.active.focus = true })
	}
	if n != t.root {
		separator()
		add("rename", d.tr("重命名", "Rename"), edit("rename"))
		add("delete", d.tr("删除", "Delete"), edit("delete"))
	}
	return items
}

// Drag moves use the same no-overwrite operation without consuming the clipboard.
func (t *fileTree) paste(p *codePage, dir, dragged *fileNode) {
	src, cut := t.clipboard, t.cut
	if dragged != nil {
		src, cut = dragged, true
	}
	from, destination := src.rel(), dir.rel()
	if underFile(destination, from) || cut && src.parent == dir || !p.canChange(from) {
		return
	}
	var result struct{ Path string }
	p.request("paste", map[string]any{"path": from, "destination": destination, "cut": cut}, &result, func() {
		name := path.Base(result.Path)
		if !treePath(result.Path) || result.Path != path.Join(destination, name) || result.Path == from {
			p.message = p.d.tr("编辑器提供者返回了无效的粘贴路径", "Invalid paste path from editor provider")
			return
		}
		if cut {
			p.renamed(from, result.Path)
			src.Name = name
			src.parent.children = slices.DeleteFunc(src.parent.children, func(c *fileNode) bool { return c == src })
			src.parent = dir
			dir.children = append(dir.children, src)
			if dragged == nil {
				t.clipboard, t.cut = nil, false
			}
		}
		t.changed()
		dir.expanded = true
		t.listDir(p.request, dir, func() {
			for i, n := range t.rows() {
				if n.parent == dir && n.Name == name {
					t.selected = n
					t.list.ScrollTo(i)
					break
				}
			}
		})
	})
}

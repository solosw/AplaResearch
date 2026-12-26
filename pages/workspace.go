package pages

import (
	"image/color"
	"path"
	"path/filepath"
	"strings"

	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// SSH paths are Linux paths even when the desktop is running on Windows.
func folderName(endpoint, dir string) string {
	if endpoint != "本机" {
		return path.Base(dir)
	}
	name := filepath.Base(dir)
	if name == string(filepath.Separator) {
		return dir // Keep the drive or UNC share at a volume root.
	}
	return name
}

func folderParent(endpoint, dir string) string {
	if endpoint == "本机" {
		return filepath.Dir(dir)
	}
	return path.Dir(dir)
}

func directoryHint(endpoint string) string {
	if endpoint == "本机" && filepath.Separator == '\\' {
		return `绝对路径（如 D:\项目）或 ~\`
	}
	return "绝对路径或 ~/"
}

func directoryInput(endpoint, text string) string {
	if endpoint == "本机" && filepath.Separator == '\\' {
		text = strings.TrimSpace(text)
		if strings.HasPrefix(text, `~\`) {
			return filepath.ToSlash(text)
		}
		if filepath.IsAbs(text) {
			return filepath.FromSlash(text)
		}
	}
	// Spaces at the end of a Unix directory name are significant.
	if strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~/") {
		return text
	}
	return strings.TrimSpace(text)
}

func (d *Desktop) workspaceName() string {
	if d.workspace == "" {
		return "未打开工作区"
	}
	return folderName(d.endpoint, d.workspace)
}

func (d *Desktop) requestWorkspaceClose(w *workspaceSession) {
	if w == nil || d.busy || d.tree.closing != nil {
		return
	}
	if d.sessionRunning(w) {
		d.tree.closing = w
		return
	}
	d.closeSession(w)
}

func (d *Desktop) confirmWorkspaceClose(g C, w *workspaceSession) D {
	paint.Fill(g.Ops, color.NRGBA{A: 80})
	event.Op(g.Ops, w)
	return layout.Center.Layout(g, func(g C) D {
		g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(480))
		g.Constraints.Min.X = g.Constraints.Max.X
		cancel := d.action("workspace:cancel-close", "取消", false, true, func() { d.tree.closing = nil })
		confirm := d.action("workspace:confirm-close:"+folderKey(w.endpoint, w.path), "结束任务并关闭", true, !d.busy, func() {
			if d.tree.closing == w {
				d.tree.closing = nil
				d.closeSession(w)
			}
		})
		location := material.Label(d.Theme, 13, w.endpoint+"\n"+w.path)
		location.Color, location.MaxLines = quiet, 6
		return box(white, 12, inset(20, 20, col(14,
			fixed(d.title("关闭工作区？")), fixed(d.singleLine(folderName(w.endpoint, w.path), ink)), fixed(location.Layout),
			fixed(d.label("关闭将结束该目录中正在运行的任务。", 14, rust, true)),
			fixed(row(8, grow(layout.Spacer{}.Layout), fixed(cancel), fixed(confirm))),
		)))(g)
	})
}

func Workspace() Page {
	body, details := new(widget.List), new(widget.List)
	body.Axis, details.Axis = layout.Vertical, layout.Vertical
	var selection, location widget.Selectable
	var lastTitle, lastText, lastFolder string
	closeFolder := func(d *Desktop) W {
		w := d.active
		available := w != nil && !d.busy && !d.disconnected && d.picker.client == nil && d.picker.targets == nil
		return d.action("workspace:close:"+folderKey(d.endpoint, d.workspace), "关闭工作区", false, available, func() { d.requestWorkspaceClose(w) })
	}
	draw := func(g C, d *Desktop) D {
		if d.picker.targets != nil {
			return d.workspaceTargets(g)
		}
		if d.picker.client != nil && (d.endpoint != "本机" || nativeFolder == nil) {
			return d.directoryBrowser(g)
		}
		available := !d.disconnected && !d.busy && d.picker.client == nil
		remote := d.action("workspace:remote", "选择主机", false, !d.busy && d.picker.client == nil, d.chooseWorkspaceTarget)
		title, text := d.sidebarResult()
		if title != lastTitle || text != lastText || lastFolder != d.workspace {
			lastTitle, lastText, lastFolder = title, text, d.workspace
			selection = widget.Selectable{}
			body.Position = layout.Position{}
		}
		if title == "" && text == "" {
			hint := "从左侧选择工作区内容，或打开其他文件夹。"
			switch {
			case d.connecting:
				hint = "正在连接…"
			case d.disconnected:
				hint = "连接已断开，请选择本机或 SSH 服务器重新连接。"
			case d.workspace == "":
				hint = "选择一个文件夹作为工作区。"
			case d.prefs.HideLeft:
				hint = "展开左栏选择工作区内容，或打开其他文件夹。"
			}
			return layout.Center.Layout(g, func(g C) D {
				g.Constraints.Min.X = g.Constraints.Max.X
				center := func(w W) layout.FlexChild { return fixed(func(g C) D { return layout.Center.Layout(g, w) }) }
				open := d.action("workspace:open", "打开文件夹", true, available, d.pickFolder)
				actions := row(8, fixed(open), fixed(remote))
				if g.Constraints.Max.X < g.Dp(250) {
					actions = col(8, center(open), center(remote))
				}
				rows := []layout.FlexChild{center(glyph(toolIcons["apla.workspace"], 44, teal)), center(d.sub(hint)), center(actions)}
				if d.workspace != "" && d.prefs.HideRight {
					rows = append(rows, center(closeFolder(d)))
				}
				return col(14, rows...)(g)
			})
		}
		return material.List(d.Theme, body).Layout(g, 2, func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			if i == 0 {
				return inset(0, 8, row(8, grow(d.title(title)), fixed(remote)))(g)
			}
			l := material.Label(d.Theme, 14, text)
			l.Color = ink
			l.State = &selection
			return inset(0, 8, l.Layout)(g)
		})
	}
	side := func(g C, d *Desktop) D {
		entries := []W{d.title("文件夹信息"), rule}
		if d.workspace != "" {
			l := material.Label(d.Theme, 14, d.workspace)
			l.Color = ink
			l.State = &location
			entries = append(entries, d.sub("内核"), d.label(d.endpoint, 14, ink, false))
			if d.sessionRunning(d.active) {
				entries = append(entries, d.label("运行中", 13, teal, true))
			}
			entries = append(entries, d.sub("位置"), l.Layout, closeFolder(d))
		} else {
			entries = append(entries, d.sub("没有打开的文件夹"))
		}
		if d.warning != "" {
			entries = append(entries, d.label(d.warning, 13, rust, false))
		}
		return material.List(d.Theme, details).Layout(g, len(entries), func(g C, i int) D { g.Constraints.Min.X = g.Constraints.Max.X; return inset(0, 7, entries[i])(g) })
	}
	return Page{ID: "apla.workspace", Title: "工作区", Description: "打开文件夹，浏览插件在工作区中提供的内容。", Draw: draw, Side: side}
}

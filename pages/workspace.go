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
		return d.tr("未打开工作区", "No workspace open")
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
		cancel := d.action("workspace:cancel-close", d.tr("取消", "Cancel"), false, true, func() { d.tree.closing = nil })
		confirm := d.action("workspace:confirm-close:"+folderKey(w.endpoint, w.path), d.tr("结束任务并关闭", "Stop tasks and close"), true, !d.busy, func() {
			if d.tree.closing == w {
				d.tree.closing = nil
				d.closeSession(w)
			}
		})
		location := material.Label(d.Theme, 13, d.connectionLabel(w.endpoint)+"\n"+w.path)
		location.Color, location.MaxLines = d.colors.Muted, 6
		location.Font = d.textFont(location.Font)
		return box(d.colors.Surface, 12, inset(20, 20, col(14,
			fixed(d.title(d.tr("关闭工作区？", "Close workspace?"))), fixed(d.singleLine(folderName(w.endpoint, w.path), d.colors.Text)), fixed(location.Layout),
			fixed(d.label(d.tr("关闭将结束该目录中正在运行的任务。", "Closing will stop all tasks running in this folder."), 14, d.colors.Danger, true)),
			fixed(row(8, grow(layout.Spacer{}.Layout), fixed(cancel), fixed(confirm))),
		)))(g)
	})
}

func Workspace() Page {
	body := new(widget.List)
	body.Axis = layout.Vertical
	var selection widget.Selectable
	var lastTitle, lastText, lastFolder string
	closeFolder := func(d *Desktop) W {
		w := d.active
		available := w != nil && !d.busy && !d.disconnected && d.picker.client == nil && d.picker.targets == nil
		return d.action("workspace:close:"+folderKey(d.endpoint, d.workspace), d.tr("关闭工作区", "Close workspace"), false, available, func() { d.requestWorkspaceClose(w) })
	}
	draw := func(g C, d *Desktop) D {
		if d.picker.targets != nil {
			return d.workspaceTargets(g)
		}
		if d.picker.client != nil && (d.picker.create || d.endpoint != "本机" || nativeFolder == nil) {
			return d.directoryBrowser(g)
		}
		available := !d.disconnected && !d.busy && d.picker.client == nil
		remote := d.action("workspace:remote", d.tr("选择主机", "Choose host"), false, !d.busy && d.picker.client == nil, d.chooseWorkspaceTarget)
		title, text := d.sidebarResult()
		if title != lastTitle || text != lastText || lastFolder != d.workspace {
			lastTitle, lastText, lastFolder = title, text, d.workspace
			selection = widget.Selectable{}
			body.Position = layout.Position{}
		}
		if title == "" && text == "" {
			hint := d.tr("从左侧选择工作区内容，或打开其他文件夹。", "Select an item on the left or open another folder.")
			switch {
			case d.connecting:
				hint = d.tr("正在连接…", "Connecting…")
			case d.disconnected:
				hint = d.tr("连接已断开，请选择本机或 SSH 服务器重新连接。", "Disconnected. Choose Local or an SSH server to reconnect.")
			case d.workspace == "":
				hint = d.tr("选择一个文件夹作为工作区。", "Open a folder to start a workspace.")
			case d.prefs.HideLeft:
				hint = d.tr("展开左栏选择工作区内容，或打开其他文件夹。", "Show the left pane to select an item or open another folder.")
			}
			return layout.Center.Layout(g, func(g C) D {
				g.Constraints.Min.X = g.Constraints.Max.X
				center := func(w W) layout.FlexChild { return fixed(func(g C) D { return layout.Center.Layout(g, w) }) }
				open := d.action("workspace:open", d.tr("打开文件夹", "Open folder"), true, available, d.pickFolder)
				create := d.action("workspace:create", d.tr("新建工作区", "New workspace"), false, available, func() { d.startFolderPicker(true) })
				actions := row(8, fixed(open), fixed(create), fixed(remote))
				if g.Constraints.Max.X < g.Sp(370) {
					actions = col(8, center(open), center(create), center(remote))
				}
				rows := []layout.FlexChild{center(glyph(toolIcons["apla.workspace"], 44, d.colors.Accent)), center(d.sub(hint)), center(actions)}
				if d.workspace != "" && d.prefs.HideLeft {
					rows = append(rows, center(closeFolder(d)))
				}
				return col(14, rows...)(g)
			})
		}
		return d.themedList(body).Layout(g, 2, func(g C, i int) D {
			g.Constraints.Min.X = g.Constraints.Max.X
			if i == 0 {
				return inset(0, 8, row(8, grow(d.title(title)), fixed(remote)))(g)
			}
			l := material.Label(d.Theme, 14, text)
			l.Color = d.color("editor.foreground", d.colors.Text)
			l.State = &selection
			l.Font = d.textFont(l.Font)
			return inset(0, 8, l.Layout)(g)
		})
	}
	return Page{ID: "apla.workspace", Title: "工作区", Description: "打开文件夹，浏览插件在工作区中提供的内容。", Draw: draw}
}

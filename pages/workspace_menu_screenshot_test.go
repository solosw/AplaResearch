package pages

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Optional GPU capture of the real sidebar, using isolated workspaces.
func TestWorkspaceMenuScreenshots(t *testing.T) {
	dir := os.Getenv("APLA_WORKSPACE_SCREENSHOTS")
	if dir == "" {
		t.Skip("set APLA_WORKSPACE_SCREENSHOTS to an output directory")
	}
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	client, _ := sidebarClient(t)
	folders := []string{"/Projects/AplaResearch", "/Projects/Notes", "/Projects/Go"}
	d.attach("本机", client, &link.Snapshot{Workspace: folders[0], OpenWorkspaces: folders, Plugins: []link.Plugin{{ID: "acp", Enabled: true, Protocol: "jsonrpc"}}, Sidebars: []link.Sidebar{{Plugin: "acp", Folders: true}}})
	d.tree.expanded = map[string]bool{folderKey("本机", folders[1]): true}
	var selected sidebarItem
	for i, folder := range folders {
		w := d.sessionFor(client, folder)
		items := []sidebarItem{{Plugin: "acp", ID: "new", Title: "新建对话", workspaceMenu: true, Icon: "add", Folder: folder}}
		for j, name := range [][]string{{"工作区与会话菜单", "编辑器快捷键与重命名", "插件加载与历史记录", "远程工作区连接", "侧栏自动化测试"}, {"整理阅读笔记", "更新项目计划"}, {"检查构建脚本"}}[i] {
			pin := itemAction{id: "pin", title: "置顶", icon: "bookmark", inlineIcon: "bookmark-outline"}
			pinned := i == 0 && j == 0
			if pinned {
				pin = itemAction{id: "unpin", title: "取消置顶", icon: "bookmark-outline", inlineIcon: "bookmark"}
			}
			record := sidebarItem{Plugin: "acp", ID: name, Title: name, Folder: folder, UpdatedAt: time.Date(2025, 11, 8, 15, 30, 0, 0, time.Local).UnixMilli(), Pinned: pinned, customMenu: true, menu: &itemMenu{actions: []itemAction{
				{id: "rename", title: "重命名", input: &name, icon: "edit"}, pin, {id: "fork", title: "创建分支", icon: "split"}, {id: "archive", title: "归档", icon: "archive"},
				{id: "identifier", title: "复制会话 ID", copyField: "id", icon: "copy"}, {id: "name", title: "复制标题", copyField: "title", icon: "copy"}, {id: "delete", title: "删除", confirm: "删除此会话？", icon: "trash", danger: true},
			}}}
			record.doubleClick = &record.menu.actions[0]
			items = append(items, record)
			if i == 0 && j == 1 {
				selected = record
			}
		}
		d.eventsFor(w).folders[folder] = map[string][]sidebarItem{"acp": items}
	}
	d.events.active = selected
	d.events.buttons = []sidebarItem{{Plugin: "acp", ID: "chat", Title: "AI 对话", Icon: "message"}}
	var router input.Router
	var ops op.Ops
	capture := func(name string, size image.Point, scale float32, draw func(C)) {
		t.Helper()
		win, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
		for range 3 {
			ops.Reset()
			draw(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(size)})
			router.Frame(&ops)
		}
		if err := win.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: size})
		if err := win.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	captureSidebar := func(name string) {
		capture(name, image.Pt(600, 960), 2, func(g C) { box(d.color("sideBar.background", d.colors.Background), 0, d.sidebar)(d.applyTypography(g)) })
	}
	captureSidebar("workspace-list")
	d.buttons["layout:folder-actions:"+folderKey("本机", folders[0])].Click()
	captureSidebar("workspace-menu")
	d.tree.menu.dismiss(d)
	selected.menu.more.Click()
	captureSidebar("session-menu")
	d.tree.menu.dismiss(d)

	w := d.active
	page := &pluginPage{session: w, owner: "files", registration: &pageRegistration{Kind: "editor"}}
	e := &uiEntry{owner: "files", region: UITab, key: uiKey(w, "files", "files"), UIItem: UIItem{ID: "files", Title: "文件"}, page: page}
	w.ui = []*uiEntry{e}
	d.tool, d.tabs = e.key, []string{e.key}
	p := newCodePage(d, page, e.key)
	page.editor = p
	root := &fileNode{treeEntry: treeEntry{Dir: true}, expanded: true}
	p.tree.root, p.tree.selected = root, root
	p.tree.replace(root, []treeEntry{{"cmd", true}, {"doc", true}, {"internal", true}, {"pages", true}, {"plugins", true}, {"go.mod", false}, {"go.sum", false}, {"LICENSE", false}, {"Makefile", false}, {"README.md", false}})
	folder := root.children[3]
	folder.expanded = true
	p.tree.replace(folder, []treeEntry{{"appearance.go", false}, {"code_page.go", false}, {"desktop.go", false}, {"layout.go", false}, {"layout_test.go", false}, {"plugin_layout.go", false}, {"workspace.go", false}, {"workspace_menu_screenshot_test.go", false}})
	p.tree.selected = folder.children[3]
	for _, name := range []string{"pages/layout.go", "pages/desktop.go", "README.md", "pages/workspace_menu_screenshot_test.go"} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		ed := newCodeEditor(d, name, string(data))
		p.docs = append(p.docs, &codeDocument{name: name, language: codeLanguage(name), ed: ed, saved: ed.Text(), theme: d.appearance.active})
	}
	p.selectDoc(p.docs[0], 0, 0)
	captureWorkbench := func(name string, width, height int) {
		t.Helper()
		d.syncTheme()
		if doc := p.active; doc != nil {
			styleCodeEditor(d, doc.ed)
			doc.theme = d.appearance.active
			doc.ed.SetSyntaxTokens(tokenizeCode(doc.name, doc.ed.Text())...)
		}
		capture(name, image.Pt(width, height), 1, d.Layout)
	}
	captureWorkbench("workbench", 1180, 690)
	capture("editor", image.Pt(960, 540), 1, func(g C) { box(d.color("editor.background", d.colors.Surface), 0, p.draw)(d.applyTypography(g)) })
	d.buttons[p.prefix+"edit:menu"].Click()
	captureWorkbench("editor-menu", 1180, 690)
	p.editMenu.close()
	d.buttons[p.prefix+"tree:menu"].Click()
	captureWorkbench("tree-menu", 1180, 690)
	p.tree.menu.close()
	p.tree.selected = folder.children[3]
	d.prefs.Theme = darkKey
	captureWorkbench("workbench-dark", 1180, 690)
	if err := d.RegisterUI("review", UIRight, UIItem{ID: "outline", Title: "文档大纲", Text: "LayoutPlugin\n\nworkbenchPane\n\nrevealWorkspace\n\ntoolPane\n\nnavIcon\n\nglyph\n\nsingleLine"}); err != nil {
		t.Fatal(err)
	}
	captureWorkbench("shell-dark", 1280, 614)
	d.prefs.Theme = ""
	captureWorkbench("shell", 1280, 614)
	d.prefs.Theme = darkKey
	d.prefs.HideRight = true
	d.prefs.FontSize = maxFontSize
	p.selectDoc(p.docs[3], 0, 0)
	p.tree.selected = folder.children[7]
	captureWorkbench("workbench-narrow", 720, 480)
	d.prefs.Theme, d.prefs.FontSize = "", 0
	p.docs, p.active = nil, nil
	p.tree.replace(root, nil)
	captureWorkbench("workbench-empty", 920, 540)
}

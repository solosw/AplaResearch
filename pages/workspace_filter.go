package pages

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/layout"
)

// Filtering is a view of the tree. Only explicitly opening a folder or a
// recent entry should change the active session or initiate a connection.
type workspaceFilter struct {
	endpoint string // empty means all hosts
	menu     contextMenu
	items    []contextAction
}

func (f *workspaceFilter) matches(endpoint string) bool {
	return f.endpoint == "" || f.endpoint == endpoint
}

func (d *Desktop) filterWorkspaces(endpoint string) {
	t := &d.tree
	t.menu.dismiss(d)
	t.filter.menu.close()
	if t.filter.endpoint != endpoint {
		t.filter.endpoint = endpoint
		t.folders.ScrollTo(0)
		t.hovered = nil
	}
}

func (d *Desktop) workspaceFilterBar(g C) D {
	f := &d.tree.filter
	selectedSSH := false
	label, title := "SSH", d.tr("按 SSH 服务器筛选工作区", "Filter workspaces by SSH server")
	var items []contextAction
	var selectedNumber string
	add := func(endpoint, name string) {
		addr := strings.TrimPrefix(endpoint, sshPrefix)
		name = strings.TrimSpace(name)
		if name == "" {
			name = addr
		}
		// Preserve an unambiguous prefix even when a narrow menu truncates
		// two identical names or a long common prefix.
		number := strconv.Itoa(len(items)+1) + " · "
		detail := name
		if name != addr {
			detail += " · " + addr
		}
		if d.endpointClient(endpoint) == nil {
			detail = d.tr("未连接 · ", "Offline · ") + detail
		}
		icon := toolIcons["apla.connection"]
		if endpoint == f.endpoint {
			selectedSSH = true
			selectedNumber = number
			icon = treeDoneIcon
			label, title = name, title+" · "+number+detail
		}
		items = append(items, contextAction{id: "layout:filter:" + endpoint, title: number + detail, icon: icon, run: func() { d.filterWorkspaces(endpoint) }})
	}
	for _, p := range d.prefs.Servers {
		add(sshPrefix+p.address(), p.Name)
	}
	for _, endpoint := range d.unlistedSSH() {
		add(endpoint, "")
	}
	if selectedSSH && len(items) > 1 {
		label = selectedNumber + label
	}
	if !selectedSSH && !f.matches("本机") {
		d.filterWorkspaces("")
	}
	if i := f.menu.cursor; i >= 0 && (i >= len(items) || i >= len(f.items) || items[i].id != f.items[i].id) {
		f.menu.cursor = -1
	}
	f.items = items
	segment := func(id, text, description string, selected, dropdown bool, activate func()) W {
		content := d.listButton("filter:"+id, description, selected, func(c listText) W {
			fg := c.muted
			if selected {
				fg = c.normal
			}
			body := d.treeLabel(text, fg, selected)
			if dropdown {
				body = row(2, grow(body), fixed(glyph(downIcon, 14, fg)))
			}
			return inset(7, 4, body)
		}, activate)
		if selected {
			content = box(d.color("list.activeSelectionBackground", d.colors.Selection), 6, content)
		}
		return content
	}
	all, local := d.tr("全部", "All"), d.tr("本地", "Local")
	parts := []layout.FlexChild{
		fixed(segment("all", all, all, f.endpoint == "", false, func() { d.filterWorkspaces("") })),
		fixed(segment("local", local, local, f.endpoint == "本机", false, func() { d.filterWorkspaces("本机") })),
	}
	if len(items) > 0 {
		parts = append(parts, grow(segment("ssh", label, title, selectedSSH, true, func() {
			d.tree.menu.dismiss(d)
			f.menu.openAt(g, image.Point{})
		})))
	}
	return inset(3, 1, row(3, parts...))(g)
}

func (d *Desktop) filteredHistory() (string, []string) {
	f := &d.tree.filter
	if f.matches(d.endpoint) {
		return d.endpoint, d.recent
	}
	if e := d.connectionFor(d.endpointClient(f.endpoint)); e != nil && e.snapshot != nil {
		return f.endpoint, e.snapshot.Recent
	}
	return f.endpoint, nil
}

func (d *Desktop) emptyWorkspaceFilter() W {
	endpoint := d.tree.filter.endpoint
	if endpoint != "" && d.endpointClient(endpoint) == nil {
		text := d.tr("未连接 · 点击连接并打开文件夹", "Offline · Connect and open a folder")
		return d.navButton("connect:"+endpoint, text, false, inset(8, 6, d.label(text, 13, d.colors.Accent, false)), d.pickFilteredFolder)
	}
	return inset(8, 6, d.label(d.tr("暂无打开的文件夹", "No folders open"), 13, d.color("sideBar.foreground", d.colors.Muted), false))
}

func (d *Desktop) pickFilteredFolder() { d.pickFilteredWorkspace(false) }

func (d *Desktop) pickFilteredWorkspace(create bool) {
	endpoint := d.tree.filter.endpoint
	if endpoint == "" || endpoint == d.endpoint && d.endpointClient(endpoint) != nil {
		d.startFolderPicker(create)
		return
	}
	index := -2
	if endpoint == "本机" {
		index = -1
	} else {
		for i, p := range d.prefs.Servers {
			if sshPrefix+p.address() == endpoint {
				index = i
				break
			}
		}
	}
	d.chooseWorkspaceTarget()
	if d.picker.targets != nil {
		d.picker.create = create
		d.selectWorkspaceTarget(endpoint, index)
	}
}

package pages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"
)

// Theme imports always use the desktop filesystem, even in an SSH workspace.
type themePicker struct {
	address widget.Editor
	list    widget.List
	current themeDirectory
	pending chan themeDirectory
	cancel  context.CancelFunc
	problem string
}

type themeDirectory struct {
	path, selected string
	entries        []os.DirEntry
	manifest       bool
	first          int
	err            error
}

func (d *Desktop) newThemePicker(start string) *themePicker {
	p := &themePicker{}
	p.address.SingleLine, p.address.Submit = true, true
	p.list.Axis = layout.Vertical
	if strings.Contains(start, "://") {
		start = ""
	}
	p.browse(d, directoryInput("本机", start))
	return p
}

func (p *themePicker) close() {
	if p != nil && p.cancel != nil {
		p.cancel()
		p.cancel, p.pending = nil, nil
	}
}

func (p *themePicker) browse(d *Desktop, name string) {
	p.close()
	ctx, cancel := context.WithCancel(d.ctx)
	pending := make(chan themeDirectory, 1)
	p.pending, p.cancel, p.problem = pending, cancel, ""
	go func() {
		var dir themeDirectory
		dir.err = dir.read(ctx, name)
		if ctx.Err() == nil {
			pending <- dir
			d.invalidate()
		}
	}()
}

func themeFilename(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".vsix", ".json", ".jsonc":
		return true
	}
	return false
}

var errThemeFile = errors.New("请选择主题目录或 .vsix、.json、.jsonc 文件")

func (dir *themeDirectory) read(ctx context.Context, name string) error {
	if name == "" || name == "~" || strings.HasPrefix(name, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		if len(name) > 1 {
			name = filepath.Join(home, name[2:])
		} else {
			name = home
		}
	}
	path, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() || !themeFilename(path) {
			return errThemeFile
		}
		dir.selected = filepath.Base(path)
		path = filepath.Dir(path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	dir.path = path
	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.IsDir() || entry.Type().IsRegular() && themeFilename(entry.Name()) {
			if entry.Name() == dir.selected {
				dir.first = len(dir.entries)
			}
			dir.entries = append(dir.entries, entry)
			if entry.Type().IsRegular() && entry.Name() == "package.json" {
				dir.manifest = true
			}
		}
	}
	return nil
}

func (p *themePicker) draw(g C, d *Desktop, finish func(string)) D {
	select {
	case next := <-p.pending:
		p.close()
		if next.err == errThemeFile {
			p.problem = d.tr(errThemeFile.Error(), "Choose a theme folder or a .vsix, .json or .jsonc file.")
		} else if next.err != nil {
			p.problem = next.err.Error()
		} else {
			p.current = next
			p.address.SetText("")
			p.list.Position = layout.Position{}
			p.list.ScrollTo(next.first)
		}
	default:
	}
	dir := p.current
	ready := p.pending == nil
	p.address.ReadOnly = !ready
	for ev, ok := p.address.Update(g); ok; ev, ok = p.address.Update(g) {
		if submit, ok := ev.(widget.SubmitEvent); ok && ready {
			if name := directoryInput("本机", submit.Text); name != "" {
				p.browse(d, name)
				ready = false
			}
		}
	}
	address := directoryInput("本机", p.address.Text())
	parent := filepath.Dir(dir.path)
	rows := []layout.FlexChild{
		fixed(row(8, grow(d.title(d.tr("选择本机主题", "Choose a local theme"))), fixed(d.action("theme-picker:cancel", d.tr("取消", "Cancel"), false, true, func() { finish("") })))),
		fixed(row(8,
			fixed(d.action("theme-picker:home", d.tr("主目录", "Home"), false, ready, func() { p.browse(d, "~") })),
			fixed(d.action("theme-picker:parent", d.tr("上一级", "Up"), false, ready && dir.path != "" && dir.path != parent, func() { p.browse(d, parent) })),
			grow(d.field(&p.address, d.tr(directoryHint("本机"), "Absolute path or ~/"))),
			fixed(d.action("theme-picker:go", d.tr("前往", "Go"), false, ready && address != "", func() { p.browse(d, address) })))),
		fixed(d.singleLine(dir.path, d.colors.Muted)), fixed(d.rule),
	}
	if p.problem != "" {
		rows = append(rows, fixed(d.singleLine(p.problem, d.colors.Danger)))
	}
	list := func(g C) D {
		if !ready {
			return layout.Center.Layout(g, d.sub(d.tr("正在读取本机目录…", "Loading folder…")))
		}
		if len(dir.entries) == 0 {
			return layout.Center.Layout(g, d.sub(d.tr("此目录没有可选的主题文件或子目录", "No theme files or subfolders here")))
		}
		return d.themedList(&p.list).Layout(g, len(dir.entries), func(g C, i int) D {
			entry := dir.entries[i]
			name := entry.Name()
			path := filepath.Join(dir.path, name)
			selected := name == dir.selected
			label := d.singleLine(name, d.colors.Text)
			if entry.IsDir() {
				label = row(8, fixed(glyph(folderIcon, 18, d.colors.Accent)), grow(label))
			}
			label = inset(8, 8, label)
			if selected {
				label = box(d.colors.Selection, 6, label)
			}
			g.Constraints.Min.X = g.Constraints.Max.X
			return d.navButton("theme-file:"+path, name, selected, label, func() {
				if entry.IsDir() {
					p.browse(d, path)
				} else {
					p.current.selected, p.problem = name, ""
					p.address.SetText("")
				}
			})(g)
		})
	}
	caption, hint := d.tr("选择此目录", "Use folder"), d.tr("选择主题文件或含 package.json 的目录", "Choose a theme file or a folder with package.json")
	if dir.selected != "" {
		caption, hint = d.tr("选择文件", "Use file"), dir.selected
	}
	canPick := ready && address == "" && (dir.manifest || dir.selected != "")
	confirm := d.action("theme-picker:confirm", caption, true, canPick, func() { finish(filepath.Join(dir.path, dir.selected)) })
	rows = append(rows, grow(list), fixed(d.rule), fixed(row(8, grow(d.singleLine(hint, d.colors.Muted)), fixed(confirm))))
	return col(10, rows...)(g)
}

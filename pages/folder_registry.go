package pages

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"aplaresearch/internal/link"
)

// Registrations belong to one open directory. Legacy sidebar.items results
// remain in the provider cache so refreshing them cannot remove this tree.
type folderRegistry struct {
	entries []*folderEntry
}

type folderEntry struct {
	owner, id, title, method, kind string
	parent                         *folderEntry
	source                         *link.Plugin
	expanded                       bool
	menu                           *itemMenu
}

type itemAction struct {
	id, title, titleEn, confirm, confirmEn string
	icon, inlineIcon, copyField            string
	danger                                 bool
	input                                  *string
}

// Reject duplicate keys, null strings and unexpected fields. In particular a
// malformed confirmation must never turn into a one-click command.
func folderFields(raw json.RawMessage, allowed ...string) (map[string]string, json.RawMessage, error) {
	invalid := errors.New("无效的工作区目录参数")
	if len(raw) > 128<<10 || !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, nil, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if start, _ := dec.Token(); start != json.Delim('{') {
		return nil, nil, invalid
	}
	fields := make(map[string]string)
	var actions json.RawMessage
	for dec.More() {
		key, _ := dec.Token()
		name := key.(string)
		if _, dup := fields[name]; dup || !slices.Contains(allowed, name) {
			return nil, nil, invalid
		}
		if name == "actions" {
			if actions != nil || dec.Decode(&actions) != nil {
				return nil, nil, invalid
			}
			continue
		}
		value, _ := dec.Token()
		s, ok := value.(string)
		if !ok {
			return nil, nil, invalid
		}
		fields[name] = s
	}
	return fields, actions, nil
}

func parseItemMenu(raw json.RawMessage) (*itemMenu, error) {
	if raw == nil {
		return nil, nil
	}
	invalid := errors.New("无效的工作区子项操作")
	var rows []json.RawMessage
	if len(raw) > 128<<10 || json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 16 {
		return nil, invalid
	}
	if len(rows) == 0 {
		return nil, nil
	}
	menu := new(itemMenu)
	for _, row := range rows {
		fields, _, err := folderFields(row, "id", "title", "titleEn", "input", "confirm", "confirmEn", "icon", "inlineIcon", "style", "copy")
		a := itemAction{id: fields["id"], title: fields["title"], titleEn: fields["titleEn"], confirmEn: fields["confirmEn"],
			icon: fields["icon"], inlineIcon: fields["inlineIcon"], copyField: fields["copy"], danger: fields["style"] == "danger"}
		if err != nil || !validUIID(a.id) || !validUITitle(a.title) || a.titleEn != "" && !validUITitle(a.titleEn) ||
			fields["style"] != "" && !a.danger || a.icon != "" && !validUIID(a.icon) || a.inlineIcon != "" && !validUIID(a.inlineIcon) {
			return nil, invalid
		}
		for _, old := range menu.actions {
			if old.inlineIcon != "" && a.inlineIcon != "" {
				return nil, invalid
			}
			if old.id == a.id || strings.TrimSpace(old.title) == strings.TrimSpace(a.title) ||
				strings.TrimSpace(cmp.Or(old.titleEn, old.title)) == strings.TrimSpace(cmp.Or(a.titleEn, a.title)) {
				return nil, errors.New("子项操作标识或名称重复")
			}
		}
		if s, ok := fields["input"]; ok {
			if !validSettingText(s) {
				return nil, invalid
			}
			a.input = &s
		}
		if s, ok := fields["confirm"]; ok {
			if strings.TrimSpace(s) == "" || !validSettingText(s) {
				return nil, invalid
			}
			a.confirm = s
		}
		if a.confirmEn != "" && (a.confirm == "" || strings.TrimSpace(a.confirmEn) == "" || !validSettingText(a.confirmEn)) {
			return nil, invalid
		}
		if _, ok := fields["copy"]; ok && a.copyField != "title" && a.copyField != "id" {
			return nil, invalid
		}
		if (a.copyField != "" || a.inlineIcon != "") && (a.input != nil || a.confirm != "") {
			return nil, invalid
		}
		menu.actions = append(menu.actions, a)
	}
	return menu, nil
}

func (r *folderRegistry) find(owner, id string) *folderEntry {
	for _, e := range r.entries {
		if e.owner == owner && e.id == id {
			return e
		}
	}
	return nil
}

func (r *folderRegistry) hasActions() bool {
	return slices.ContainsFunc(r.entries, func(e *folderEntry) bool { return e.kind == "action" })
}

func (e *folderEntry) below(root *folderEntry) bool {
	for node := e; node != nil; node = node.parent {
		if node == root {
			return true
		}
	}
	return false
}

func (d *Desktop) handleFolder(w *workspaceSession, owner, method string, params json.RawMessage) (json.RawMessage, error) {
	if w == nil || w.path == "" || w.ctx.Err() != nil || d.sessionFor(w.client, w.path) != w || d.sessionChanging(w) {
		return nil, errors.New("目录操作需要已打开的工作区")
	}
	sources := w.uiSources.Load()
	if sources == nil || (*sources)[owner] == nil {
		return nil, errors.New("插件已失效")
	}
	invalid := errors.New("无效的工作区目录参数")
	fields, actions, err := folderFields(params, "id", "title", "method", "parent", "actions")
	if err != nil || actions != nil && method != "apla.workspace.registerItem" {
		return nil, invalid
	}
	id := fields["id"]
	if method != "apla.workspace.clear" && method != "apla.workspace.refreshItems" && !validUIID(id) {
		return nil, invalid
	}
	switch method {
	case "apla.workspace.registerAction", "apla.workspace.registerItem":
		if _, parent := fields["parent"]; parent && method != "apla.workspace.registerItem" {
			return nil, invalid
		}
		menu, err := parseItemMenu(actions)
		if err != nil {
			return nil, err
		}
		entry := &folderEntry{owner: owner, id: id, title: fields["title"], kind: "item", method: fields["method"], menu: menu, source: (*sources)[owner]}
		if method == "apla.workspace.registerAction" {
			entry.kind = "action"
		}
		if !validUITitle(entry.title) {
			return nil, invalid
		}
		if m := entry.method; m != "" || entry.kind == "action" || menu != nil {
			if !validUIID(m) || m == "plugin.initialize" || strings.HasPrefix(m, "apla.") || strings.HasPrefix(m, "rpc.") {
				return nil, errors.New("目录操作需要本插件的业务方法")
			}
		}
		if parent := fields["parent"]; parent != "" {
			entry.parent = w.folders.find(owner, parent)
			if entry.parent == nil || entry.parent.kind != "item" {
				return nil, errors.New("父项必须是本插件已注册的目录子项")
			}
		}
		if err := d.registerFolderEntry(w, entry); err != nil {
			return nil, err
		}
	case "apla.workspace.unregister":
		if len(fields) != 1 {
			return nil, invalid
		}
		if root := w.folders.find(owner, id); root != nil {
			d.removeFolderEntries(w, owner, root)
		}
	case "apla.workspace.refreshItems":
		e := d.eventsFor(w)
		source := e.sources[owner]
		if len(fields) != 0 || source == nil || !source.entry.Folders {
			return nil, invalid
		}
		e.refreshItems(w.path, owner)
	case "apla.workspace.clear":
		if len(fields) != 0 {
			return nil, invalid
		}
		d.removeFolderEntries(w, owner, nil)
	default:
		return nil, invalid
	}
	d.invalidate()
	return json.RawMessage(`{"ok":true}`), nil
}

func (d *Desktop) registerFolderEntry(w *workspaceSession, next *folderEntry) error {
	r := &w.folders
	count := 0
	for i, old := range r.entries {
		if old.owner != next.owner {
			continue
		}
		count++
		if old.id != next.id {
			continue
		}
		if old.kind != next.kind {
			return errors.New("目录操作与子项不能共用标识")
		}
		if next.parent.below(old) {
			return errors.New("目录子项不能移动到自身或下级")
		}
		// A rename or move keeps the activation and all child pointers valid.
		if next.source == old.source && next.method == old.method {
			e := d.eventsFor(w)
			for _, item := range []*sidebarItem{&e.active, &e.hidden} {
				if item.registered == old {
					item.Title = next.title
					if e.activating() {
						e.title = next.title
					}
				}
			}
			old.title, old.parent, old.menu = next.title, next.parent, next.menu
			return nil
		}
		next.expanded = old.expanded
		for _, child := range r.entries {
			if child.parent == old {
				child.parent = next
			}
		}
		d.retireFolderEntry(w, old)
		r.entries[i] = next
		return nil
	}
	if count >= 64 {
		return errors.New("每个插件在同一目录最多注册 64 个操作和子项")
	}
	r.entries = append(r.entries, next)
	return nil
}

func (d *Desktop) retireFolderEntry(w *workspaceSession, entry *folderEntry) {
	entry.source = nil
	key := entry.key(w)
	delete(d.buttons, "layout:"+key)
	delete(d.buttons, "layout:toggle:"+key)
	delete(d.buttons, "layout:more:"+key)
	e := d.eventsFor(w)
	// A command may remove itself, then issue further host calls before its
	// final reply. Keep the in-flight RPC alive until that reply arrives.
	if !e.activating() && (e.active.registered == entry || e.hidden.registered == entry) {
		e.clearActivation()
	}
}

func (d *Desktop) removeFolderEntries(w *workspaceSession, owner string, root *folderEntry) {
	r := &w.folders
	r.entries = slices.DeleteFunc(r.entries, func(entry *folderEntry) bool {
		if owner != "" && entry.owner != owner || root != nil && !entry.below(root) {
			return false
		}
		d.retireFolderEntry(w, entry)
		return true
	})

}

func (d *Desktop) clearFolderPlugin(w *workspaceSession, owner string) {
	e := d.eventsFor(w)
	if e.action != nil && e.action.plugin == owner {
		e.stopAction()
	}
	if e.active.registered != nil && e.active.Plugin == owner || e.hidden.registered != nil && e.hidden.Plugin == owner {
		e.clearActivation()
	}
	d.removeFolderEntries(w, owner, nil)
}

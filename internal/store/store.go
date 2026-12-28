// Package store owns AplaResearch's per-user files. Discovery never runs plugins.
package store

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"aplaresearch/internal/link"
	"aplaresearch/internal/state"
)

type Store struct {
	Root    string
	mu      sync.RWMutex
	session *workspaceState
}

type Plugin struct {
	Icon                                     string
	Enabled                                  bool
	ID, Name, Description, Protocol, Version string
	SettingsPage, Persistent                 bool
	Usage, UsageEn                           string
	Executable, DataPath, LogPath            string
	Sidebar                                  *link.Sidebar
	Colors                                   link.Theme
}

var validID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._-]*$")

// The RPC client needs paths for exec, its working directory and stderr.
// Reject links at every component below the user's home directory.
func directory(path string, create bool) error {
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("not a directory: %s", path)
	}
	return nil
}

func regular(path string) (fs.FileMode, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("not a regular file: %s", path)
	}
	return fi.Mode(), nil
}

func Open() (*Store, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(filepath.Join(home, "AplaResearch"))
	if err != nil {
		return nil, err
	}
	s := &Store{Root: root}
	for _, d := range []string{"", "Plugins", "Data", "Logs", "Config"} {
		if err := directory(filepath.Join(root, d), true); err != nil {
			return nil, err
		}
	}
	lock, _, err := s.registry(false)
	if err != nil {
		return nil, err
	}
	lock.Close()
	return s, nil
}

func (s *Store) readEnabled() (map[string]bool, error) {
	var enabled map[string]bool
	err := state.Read(filepath.Join(s.Root, "Config"), "enabled", &enabled)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]bool), nil
	}
	if err != nil {
		return nil, fmt.Errorf("invalid plugin configuration: %w", err)
	}
	if enabled == nil {
		return nil, errors.New("invalid plugin configuration: expected an object")
	}
	return enabled, nil
}

func (s *Store) Enabled(id string) bool {
	lock, enabled, err := s.registry(false)
	if err != nil {
		return false
	}
	defer lock.Close()
	return enabled[id]
}

func (s *Store) SetEnabled(id string, enabled bool) error {
	if !externalID(id) {
		return fmt.Errorf("invalid plugin ID: %q", id)
	}
	lock, next, err := s.registry(true)
	if err != nil {
		return err
	}
	defer lock.Close()
	if enabled {
		base, err := s.packageDir()
		if err != nil {
			return err
		}
		if _, err := readPackage(filepath.Join(base, id), id); err != nil {
			return err
		}
		next[id] = true
	} else {
		delete(next, id)
	}
	return s.writeEnabled(next)
}

// The registry write lock covers reading, merging and publishing the map.
func (s *Store) writeEnabled(next map[string]bool) error {
	return state.Write(filepath.Join(s.Root, "Config"), "enabled", next)
}

// Plugins returns valid installations even if some sibling manifests fail.
func (s *Store) Plugins() ([]Plugin, error) {
	lock, enabled, err := s.registry(false)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	for _, d := range []string{"", "Plugins", "Data", "Logs"} {
		if err := directory(filepath.Join(s.Root, d), false); err != nil {
			return nil, err
		}
	}
	base := filepath.Join(s.Root, "Plugins")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	var plugins []Plugin
	var issues []error
	iconBudget := 1 << 20 // Encoded artwork may occupy at most 1 MiB of a snapshot.
	for _, e := range entries {
		id := e.Name()
		if strings.HasPrefix(id, ".") {
			continue
		}
		if e.Type()&fs.ModeSymlink != 0 {
			issues = append(issues, fmt.Errorf("plugin directory cannot be a link: %s", id))
			continue
		}
		if !e.IsDir() {
			continue
		}
		p, err := s.plugin(id, inspectPackage)
		if err != nil {
			issues = append(issues, fmt.Errorf("plugin %s: %w", id, err))
			continue
		}
		if p.ID != "" {
			if len(p.Icon) > iconBudget {
				p.Icon = ""
			}
			iconBudget -= len(p.Icon)
			p.Enabled = enabled[p.ID]
			plugins = append(plugins, p)
		}
	}
	return plugins, errors.Join(issues...)
}

func externalID(id string) bool {
	switch strings.ToLower(id) {
	case "apla.layout", "apla.settings", "apla.plugins", "apla.workspace", "apla.connection", "apla.notification", "apla.storage":
		return false
	}
	return validID.MatchString(id) && validWindowsName(id)
}

type packageMode int

const (
	inspectPackage packageMode = iota
	installArchive
	launchPlugin // RPC calls do not need to load and decode the icon again.
)

// readPackage validates a source, staged or installed package without executing it.
func readPackage(dir, id string) (Plugin, error) {
	return validatePackage(dir, id, inspectPackage)
}

func validatePackage(dir, id string, validation packageMode) (Plugin, error) {
	if err := directory(dir, false); err != nil {
		return Plugin{}, err
	}
	path := filepath.Join(dir, "plugin.json")
	if _, err := regular(path); err != nil {
		return Plugin{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Plugin{}, err
	}
	var m struct {
		ID, Name, Description, Protocol, Version string
		Persistent, SettingsPage, Usage, UsageEn json.RawMessage
		Entry, Platform, Entries, Icon           json.RawMessage
		Sidebar                                  *link.Sidebar
		Colors                                   link.Theme
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return Plugin{}, err
	}
	if !externalID(m.ID) || (id != "" && m.ID != id) || strings.TrimSpace(m.Name) == "" {
		return Plugin{}, fmt.Errorf("invalid id or name")
	}
	if m.Protocol == "" {
		m.Protocol = "jsonrpc"
	}
	p := Plugin{ID: m.ID, Name: m.Name, Description: m.Description, Protocol: m.Protocol, Version: m.Version}
	if m.Icon != nil && validation != launchPlugin {
		_, data, err := ReadPluginIcon(dir, m.Icon)
		if err != nil {
			return Plugin{}, fmt.Errorf("icon: %w", err)
		}
		p.Icon = base64.StdEncoding.EncodeToString(data)
	}
	if m.Persistent != nil {
		if string(m.Persistent) == "null" || json.Unmarshal(m.Persistent, &p.Persistent) != nil {
			return Plugin{}, errors.New("persistent must be a boolean")
		}
		if p.Persistent && m.Protocol != "jsonrpc" {
			return Plugin{}, errors.New("persistent requires jsonrpc")
		}
	}
	if m.SettingsPage != nil {
		if string(m.SettingsPage) == "null" || json.Unmarshal(m.SettingsPage, &p.SettingsPage) != nil {
			return Plugin{}, errors.New("settingsPage must be a boolean")
		}
		if p.SettingsPage && m.Protocol != "jsonrpc" {
			return Plugin{}, errors.New("settingsPage requires jsonrpc")
		}
	}
	if p.Usage, err = parseUsage(m.Usage); err != nil {
		return Plugin{}, fmt.Errorf("usage: %w", err)
	}
	if p.UsageEn, err = parseUsage(m.UsageEn); err != nil {
		return Plugin{}, fmt.Errorf("usageEn: %w", err)
	}
	if m.Protocol == "theme" {
		if m.Entry != nil || m.Platform != nil || m.Entries != nil || m.Sidebar != nil {
			return Plugin{}, errors.New("主题包不能包含可执行入口、平台或侧栏")
		}
		if err := m.Colors.Validate(); err != nil {
			return Plugin{}, err
		}
		p.Colors = m.Colors
		return p, nil
	}
	if m.Colors != nil {
		return Plugin{}, errors.New("只有 theme 插件可以声明 colors")
	}
	if m.Protocol != "jsonrpc" && m.Protocol != "stream" {
		return Plugin{}, fmt.Errorf("unsupported protocol: %q", m.Protocol)
	}
	if m.Sidebar != nil {
		if m.Protocol != "jsonrpc" {
			return Plugin{}, errors.New("sidebar requires jsonrpc")
		}
		m.Sidebar.Plugin = m.ID
		if err := validateSidebar(m.Sidebar); err != nil {
			return Plugin{}, err
		}
	}
	entry, err := selectEntry(Platform, m.Entry, m.Platform, m.Entries)
	if err != nil {
		return Plugin{}, err
	}
	executable := dir
	for part := range strings.SplitSeq(entry, "/") {
		if err := directory(executable, false); err != nil {
			return Plugin{}, err
		}
		executable = filepath.Join(executable, part)
	}
	mode, err := regular(executable)
	if err != nil {
		return Plugin{}, err
	}
	needsExec := !strings.HasPrefix(Platform, "windows-") && mode&0111 == 0
	if needsExec && validation != installArchive {
		return Plugin{}, fmt.Errorf("entry is not executable: %s (请在内核主机上为入口添加执行权限)", executable)
	}
	if err := checkNative(executable, Platform); err != nil {
		return Plugin{}, err
	}
	if needsExec {
		if err := os.Chmod(executable, 0700); err != nil {
			return Plugin{}, err
		}
	}
	p.Executable, p.Sidebar = executable, m.Sidebar
	return p, nil
}

func parseUsage(raw json.RawMessage) (string, error) {
	if raw == nil {
		return "", nil
	}
	var text string
	if raw[0] != '"' || !utf8.Valid(raw) || json.Unmarshal(raw, &text) != nil || len(text) > 4096 {
		return "", errors.New("expected a UTF-8 string of at most 4096 bytes")
	}
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", errors.New("invalid control character")
		}
	}
	return text, nil
}

func validateSidebar(sidebar *link.Sidebar) error {
	if len(sidebar.Buttons) > 16 || len(sidebar.Buttons) == 0 && !sidebar.Folders {
		return errors.New("sidebar requires buttons (up to 16) or a folder provider")
	}
	ids := make(map[string]bool)
	for i := range sidebar.Buttons {
		b := &sidebar.Buttons[i]
		if len(b.ID) > 64 || !validID.MatchString(b.ID) || ids[b.ID] {
			return fmt.Errorf("invalid or duplicate sidebar button id at index %d", i)
		}
		ids[b.ID] = true
		if strings.IndexFunc(b.Title, unicode.IsControl) >= 0 || strings.ContainsAny(b.Title, "\u2028\u2029") {
			return fmt.Errorf("invalid sidebar title for %q", b.ID)
		}
		b.Title = strings.TrimSpace(b.Title)
		if b.Title == "" || utf8.RuneCountInString(b.Title) > 64 {
			return fmt.Errorf("invalid sidebar title for %q", b.ID)
		}
	}
	return nil
}

func (s *Store) plugin(id string, mode packageMode) (Plugin, error) {
	dir := filepath.Join(s.Root, "Plugins", id)
	if _, err := os.Lstat(filepath.Join(dir, "plugin.json")); errors.Is(err, fs.ErrNotExist) {
		return Plugin{}, nil
	}
	p, err := validatePackage(dir, id, mode)
	if err != nil {
		return Plugin{}, err
	}
	p.DataPath = filepath.Join(s.Root, "Data", id)
	p.LogPath = filepath.Join(s.Root, "Logs", id+".log")
	if err := directory(p.DataPath, true); err != nil {
		return Plugin{}, err
	}
	if _, err := regular(p.LogPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Plugin{}, err
	}
	return p, nil
}

package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"aplaresearch/internal/link"
	"aplaresearch/internal/state"
)

const workspaceHistoryLimit = 20

type workspaceState struct {
	Current string   `json:"current"`
	Recent  []string `json:"recent"`
	Opened  []string `json:"opened"`
}

// ForConnection restores the open directories once, on first use. The shared
// database still records history and changes for the next window. Another
// connection must never grant or revoke access in a running window.
func (s *Store) ForConnection() *Store {
	return &Store{Root: s.Root, session: &workspaceState{}}
}

func (s *Store) workspaceLock(write bool) (*os.File, error) {
	for _, d := range []string{"", "Config"} {
		if err := directory(filepath.Join(s.Root, d), false); err != nil {
			return nil, err
		}
	}
	return s.lock(".workspaces.lock", write, false)
}

func (s *Store) readWorkspaces() (workspaceState, error) {
	var ws *workspaceState
	err := state.Read(filepath.Join(s.Root, "Config"), "workspaces", &ws)
	if errors.Is(err, os.ErrNotExist) {
		ws = &workspaceState{Opened: []string{}}
		if desktop := s.desktop(); desktop != "" {
			ws.Current = desktop
			ws.Opened = []string{desktop}
			ws.Recent = []string{desktop}
		}
		return *ws, nil
	}
	if err != nil {
		return workspaceState{}, fmt.Errorf("读取工作区记录失败: %w", err)
	}
	if ws == nil {
		return workspaceState{}, errors.New("工作区记录应为对象")
	}
	// Older configurations only tracked the current directory and history.
	if ws.Opened == nil && ws.Current != "" {
		ws.Opened = []string{ws.Current}
	}
	ws.Current, _ = s.workspacePath(ws.Current)
	ws.Opened = s.workspacePaths(ws.Opened, true)
	ws.Recent = s.workspacePaths(ws.Recent, false)
	return *ws, nil
}

func (s *Store) workspacePaths(paths []string, opened bool) []string {
	out := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, raw := range paths {
		path, err := s.workspacePath(raw)
		if err != nil || seen[path] {
			continue
		}
		seen[path] = true
		// Unmounted directories stay in history for retry or removal.
		if opened {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				continue
			}
		}
		out = append(out, path)
		if !opened && len(out) == workspaceHistoryLimit {
			break
		}
	}
	return out
}

func (state *workspaceState) selectCurrent() {
	if state.Current != "" && !slices.Contains(state.Opened, state.Current) {
		state.Current = ""
		if n := len(state.Opened); n > 0 {
			state.Current = state.Opened[n-1]
		}
	}
}

func (s *Store) restoreSession(state workspaceState) {
	if s.session != nil && s.session.Opened == nil {
		state.selectCurrent()
		s.session.Current = state.Current
		s.session.Opened = slices.Clone(state.Opened)
	}
}

func (s *Store) WorkspaceSnapshot() (current string, recent, opened []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := s.workspaceLock(false)
	if err != nil {
		return "", nil, []string{}, err
	}
	defer lock.Close()
	state, err := s.readWorkspaces()
	if err != nil {
		return "", nil, []string{}, err
	}
	s.restoreSession(state)
	if s.session != nil {
		state.Current = s.session.Current
		state.Opened = s.workspacePaths(s.session.Opened, true)
	}
	state.selectCurrent()
	return state.Current, state.Recent, state.Opened, nil
}

func (s *Store) Workspaces() (current string, recent []string, err error) {
	current, recent, _, err = s.WorkspaceSnapshot()
	return current, recent, err
}

// ResolveWorkspace never substitutes the active directory for an explicit path.
func (s *Store) ResolveWorkspace(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	path, err := s.workspacePath(path)
	if err != nil {
		return "", err
	}
	// Polling a live page only needs to revalidate its own directory. Avoid
	// touching the shared database and stat'ing all other mounts per request.
	s.mu.RLock()
	if s.session != nil && s.session.Opened != nil {
		allowed := slices.Contains(s.session.Opened, path)
		s.mu.RUnlock()
		if allowed {
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				return path, nil
			}
		}
		return "", fmt.Errorf("目录未打开或不可用: %s", path)
	}
	s.mu.RUnlock()
	_, _, opened, err := s.WorkspaceSnapshot()
	if err != nil {
		return "", err
	}
	if !slices.Contains(opened, path) {
		return "", fmt.Errorf("目录未打开或不可用: %s", path)
	}
	return path, nil
}

func (s *Store) desktop() string {
	path := filepath.Join(filepath.Dir(s.Root), "Desktop")
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path
	}
	return ""
}

func (s *Store) workspacePath(path string) (string, error) {
	if !utf8.ValidString(path) || strings.IndexByte(path, 0) >= 0 || len(path) > 32768 {
		return "", errors.New("目录路径无效或过长")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(filepath.Dir(s.Root), strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("请选择绝对目录路径或以 ~/ 开头的路径")
	}
	return filepath.Clean(path), nil
}

// CreateWorkspaceFolder only accepts an existing parent selected in the browser.
// Pin the directory before creating its child. Mkdir fails on any existing entry.
func (s *Store) CreateWorkspaceFolder(parent, name string) (string, error) {
	if !filepath.IsAbs(parent) || parent != filepath.Clean(parent) || !link.ValidWorkspaceName(name) || !filepath.IsLocal(name) {
		return "", errors.New("无效的工作区目录或名称")
	}
	path, err := s.workspacePath(filepath.Join(parent, name))
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("父目录必须为实际目录")
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	current, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		return "", errors.New("父目录已更改，请重新选择")
	}
	if err := dir.Mkdir(name, 0700); err != nil {
		return "", err
	}
	return path, nil
}

// Browse lists one level on the core host without changing the workspace.
func (s *Store) Browse(path string) (string, []string, error) {
	if path == "" {
		path = s.desktop()
		if path == "" {
			path = filepath.Dir(s.Root)
		}
	}
	path, err := s.workspacePath(path)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("%s 不是目录", path)
	}
	dir, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer dir.Close()
	var folders []string
	// Bound the result even if JSON escaping expands path bytes sixfold.
	remaining := 512 << 10
	for {
		entries, err := dir.ReadDir(128)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		for _, entry := range entries {
			if !utf8.ValidString(entry.Name()) {
				continue
			}
			child := filepath.Join(path, entry.Name())
			if entry.Type()&os.ModeSymlink != 0 {
				if target, err := os.Stat(child); err != nil || !target.IsDir() {
					continue
				}
			} else if !entry.IsDir() {
				continue
			}
			remaining -= len(child)
			if len(folders) >= 4096 || remaining < 0 {
				return "", nil, errors.New("子目录过多或路径过长，无法列出此目录")
			}
			folders = append(folders, child)
		}
	}
	slices.Sort(folders)
	return path, folders, nil
}

func (s *Store) Workspace(op, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := s.workspaceLock(true)
	if err != nil {
		return err
	}
	defer lock.Close()
	ws, err := s.readWorkspaces()
	if err != nil {
		return err
	}
	s.restoreSession(ws)
	legacyClose := op == "workspace.close" && path == ""
	switch op {
	case "workspace.open", "workspace.forget":
		path, err = s.workspacePath(path)
		if err != nil {
			return err
		}
		ws.Recent = slices.DeleteFunc(ws.Recent, func(p string) bool { return p == path })
		if op == "workspace.open" {
			info, err := os.Stat(path)
			if err != nil {
				return fmt.Errorf("无法打开目录: %w", err)
			}
			if !info.IsDir() {
				return fmt.Errorf("%s 不是目录", path)
			}
			ws.Recent = append([]string{path}, ws.Recent...)
			ws.Recent = ws.Recent[:min(len(ws.Recent), workspaceHistoryLimit)]
		}
	case "workspace.close":
		if legacyClose {
			path = ws.Current
			if s.session != nil {
				path = s.session.Current
			}
		} else {
			path, err = s.workspacePath(path)
			if err != nil {
				return err
			}
		}
		if s.session != nil && !slices.Contains(s.session.Opened, path) {
			return nil
		}
	default:
		return fmt.Errorf("未知工作区操作 %q", op)
	}
	// Merge only this operation into the shared restore state. Replacing it
	// with a window's snapshot would drop changes from other connections.
	apply := func(w *workspaceState) {
		switch op {
		case "workspace.open":
			if !slices.Contains(w.Opened, path) {
				w.Opened = append(w.Opened, path)
			}
			w.Current = path
		case "workspace.close":
			w.Opened = slices.DeleteFunc(w.Opened, func(p string) bool { return p == path })
			if legacyClose && w.Current == path {
				w.Current = ""
			}
		}
		w.selectCurrent()
	}
	apply(&ws)
	if err := state.Write(filepath.Join(s.Root, "Config"), "workspaces", ws); err != nil {
		return err
	}
	if s.session != nil {
		apply(s.session)
	}
	return nil
}

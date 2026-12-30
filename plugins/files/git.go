package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type decoration struct {
	Tone  string `json:"tone"`
	Badge string `json:"badge"`
}

type gitChange struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
	Tone    string `json:"tone"`
}

type gitStatus struct {
	Files     []gitChange `json:"files"`
	Truncated bool        `json:"truncated,omitempty"`
	marks     map[string]decoration
}

var gitCache struct {
	sync.Mutex
	name   string
	root   os.FileInfo
	until  time.Time
	status *gitStatus
}

func invalidateGit() {
	gitCache.Lock()
	defer gitCache.Unlock()
	gitCache.root, gitCache.status = nil, nil
}

func gitDecorations(root *os.Root, dir string, names []string) map[string]decoration {
	if len(names) == 0 || dir != "" && !validGitPath(dir) {
		return nil
	}
	gitCache.Lock()
	defer gitCache.Unlock()
	info, err := root.Stat(".")
	if err != nil {
		return nil
	}
	if gitCache.name != root.Name() || !os.SameFile(gitCache.root, info) || time.Now().After(gitCache.until) {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		defer cancel()
		gitCache.status, _, _ = readGitStatus(ctx, root)
		gitCache.name, gitCache.root = root.Name(), info
		gitCache.until = time.Now().Add(2 * time.Second)
	}
	status := gitCache.status
	if status == nil {
		return nil
	}
	prefix := ""
	ignored := false
	if dir != "" {
		for part := range strings.SplitSeq(dir, "/") {
			prefix += part
			ignored = ignored || status.marks[prefix].Tone == "ignored"
			prefix += "/"
		}
	}
	out := make(map[string]decoration)
	for _, name := range names {
		if !validName(name) || strings.EqualFold(name, ".git") {
			continue
		}
		if mark, ok := status.marks[prefix+name]; ok {
			out[name] = mark
		} else if ignored {
			out[name] = decoration{"ignored", "!"}
		}
	}
	return out
}

func validGitPath(path string) bool {
	if len(path) > 4096 || strings.Count(path, "/") > 128 {
		return false
	}
	for name := range strings.SplitSeq(path, "/") {
		if !validName(name) || strings.EqualFold(name, ".git") {
			return false
		}
	}
	return true
}

func gitMark(xy string) decoration {
	switch {
	case xy == "!!":
		return decoration{"ignored", "!"}
	case xy == "AA" || xy == "DD" || strings.Contains(xy, "U"):
		return decoration{"conflict", "U"}
	case strings.Contains(xy, "D"):
		return decoration{"deleted", "D"}
	case strings.Contains(xy, "R"):
		return decoration{"modified", "R"}
	case xy == "??" || strings.ContainsAny(xy, "AC"):
		return decoration{"added", "A"}
	default:
		return decoration{"modified", "M"}
	}
}

func (s *gitStatus) mark(path string, d decoration) {
	s.marks[path] = d
	if d.Tone == "ignored" {
		return
	}
	for i := strings.LastIndexByte(path, '/'); i >= 0; i = strings.LastIndexByte(path, '/') {
		path = path[:i]
		prev := s.marks[path].Tone
		if prev == "conflict" || prev == d.Tone {
			break
		}
		if prev != "" && prev != "ignored" && d.Tone != "conflict" {
			d.Tone = "modified"
		}
		s.marks[path] = decoration{Tone: d.Tone}
	}
}

// Porcelain v1 -z reports repository-relative names, destination first for a rename.
func parseGitStatus(raw []byte, prefix string, truncated bool) *gitStatus {
	s := &gitStatus{Files: []gitChange{}, Truncated: truncated, marks: make(map[string]decoration)}
	budget := 768 << 10
	deleted := make(map[string]int)
	for len(raw) != 0 {
		line, rest, ok := bytes.Cut(raw, []byte{0})
		if !ok || len(line) < 4 || line[2] != ' ' {
			s.Truncated = true
			break
		}
		raw = rest
		xy := string(line[:2])
		path := strings.TrimSuffix(string(line[3:]), "/")
		old := ""
		if strings.ContainsAny(xy, "RC") {
			var source []byte
			source, raw, ok = bytes.Cut(raw, []byte{0})
			if !ok {
				s.Truncated = true
				break
			}
			old, ok = strings.CutPrefix(string(source), prefix)
			if !ok || !validGitPath(old) {
				s.Truncated = true
				continue
			}
		}
		path, ok = strings.CutPrefix(path, prefix)
		if !ok || !validGitPath(path) {
			s.Truncated = true
			continue
		}
		if len(s.marks) >= 16384 {
			s.Truncated = true
			break
		}
		// A staged deletion followed by a new untracked file produces two
		// records for one path. Keep both sides accessible through one row.
		if i, ok := deleted[path]; ok && xy == "??" {
			s.Files[i].Status, s.Files[i].Tone = "D?", "modified"
			s.mark(path, decoration{"modified", "M"})
			continue
		}
		d := gitMark(xy)
		s.mark(path, d)
		if d.Tone == "ignored" {
			continue
		}
		if old != "" && strings.Contains(xy, "R") {
			s.mark(old, decoration{"deleted", "D"})
		}
		change := gitChange{path, old, xy, d.Tone}
		encoded, _ := json.Marshal(change)
		budget -= len(encoded) + 1
		if budget < 0 || len(s.Files) >= 4096 {
			s.Truncated = true
			break
		}
		if xy == "D " {
			deleted[path] = len(s.Files)
		}
		s.Files = append(s.Files, change)
	}
	return s
}

func gitExecutable() string {
	paths := []string{"/usr/bin/git", "/usr/local/bin/git", "/opt/homebrew/bin/git"}
	if runtime.GOOS == "windows" {
		paths = []string{`C:\Program Files\Git\cmd\git.exe`, `C:\Program Files (x86)\Git\cmd\git.exe`}
	}
	for _, p := range paths {
		if _, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	return ""
}

type gitRepo struct {
	exe, cwd, top string
}

var errGitRead = errors.New("无法读取 Git 仓库，请检查仓库配置及权限")

func readGitStatus(ctx context.Context, root *os.Root) (*gitStatus, gitRepo, error) {
	repo := gitRepo{exe: gitExecutable()}
	if repo.exe == "" {
		return nil, repo, errors.New("内核主机未安装 Git")
	}
	cwd, err := filepath.EvalSymlinks(root.Name())
	if err != nil || !filepath.IsAbs(cwd) {
		return nil, repo, errGitRead
	}
	info, err := root.Stat(".")
	current, statErr := os.Stat(cwd)
	if err != nil || statErr != nil || !os.SameFile(info, current) {
		return nil, repo, errGitRead
	}
	repo.cwd, repo.top = cwd, cwd
	// Pin both paths explicitly. Never follow a workspace-supplied gitdir file
	// or core.worktree setting into another checkout.
	for {
		meta, err := os.Lstat(filepath.Join(repo.top, ".git"))
		if err == nil {
			if !meta.IsDir() || !safeEntry(meta) {
				return nil, repo, errors.New("不支持链接或外置 Git 目录")
			}
			break
		}
		parent := filepath.Dir(repo.top)
		if !os.IsNotExist(err) || parent == repo.top {
			return nil, repo, errors.New("当前工作区不是 Git 仓库")
		}
		repo.top = parent
	}
	prefix, err := filepath.Rel(repo.top, repo.cwd)
	if err != nil {
		return nil, repo, errGitRead
	}
	if prefix == "." {
		prefix = ""
	} else {
		prefix = filepath.ToSlash(prefix) + "/"
	}
	// Even status can run clean/process filters. Fail closed before inspecting
	// the working tree if a repository (including its includes) defines one.
	config, cut, err := repo.run(ctx, 128<<10, "config", "--includes", "--name-only", "--null", "--list")
	if err != nil {
		return nil, repo, err
	}
	if cut {
		return nil, repo, errGitRead
	}
	for key := range strings.SplitSeq(string(config), "\x00") {
		if strings.HasPrefix(key, "filter.") && (strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".process")) {
			return nil, repo, errors.New("仓库配置了外部 Git 过滤器，已停止自动读取变更")
		}
	}
	raw, cut, err := repo.run(ctx, 1<<20, "status", "--porcelain=v1", "-z", "--ignored=matching", "--untracked-files=all", "--renames", "--ignore-submodules=all", "--", ".")
	if err != nil {
		return nil, repo, err
	}
	return parseGitStatus(raw, prefix, cut), repo, nil
}

func (r gitRepo) run(ctx context.Context, limit int, args ...string) ([]byte, bool, error) {
	options := []string{
		"--git-dir=" + filepath.Join(r.top, ".git"), "--work-tree=" + r.top,
		"--no-optional-locks", "--literal-pathspecs", "--no-pager",
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull,
		"-c", "submodule.recurse=false", "-c", "core.quotePath=false",
		"-c", "core.untrackedCache=false", "-c", "color.ui=false",
	}
	cmd := exec.CommandContext(ctx, r.exe, append(options, args...)...)
	cmd.Dir = r.cwd
	cmd.Env = []string{
		"PATH=" + filepath.Dir(r.exe), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1",
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, errGitRead
	}
	if err = cmd.Start(); err != nil {
		return nil, false, errGitRead
	}
	// A descendant may still hold stdout after CommandContext kills Git.
	stop := context.AfterFunc(ctx, func() { out.Close() })
	defer stop()
	data, readErr := io.ReadAll(io.LimitReader(out, int64(limit)+1))
	cut := len(data) > limit
	if cut || readErr != nil {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return nil, false, errors.New("读取 Git 超时，请稍后刷新")
	}
	if readErr != nil || err != nil && !cut {
		return nil, false, errGitRead
	}
	return data[:min(limit, len(data))], cut, nil
}

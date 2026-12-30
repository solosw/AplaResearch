package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxRepoDepth    = 8
	maxRepoEntries  = 30000
	maxRepositories = 128
)

type RepositoryList struct {
	Root         string   `json:"root"`
	Repositories []string `json:"repositories"`
	Truncated    bool     `json:"truncated"`
}

// Resolve only the host's folder. Never evaluate a renderer-supplied path
// before establishing that all its components are inside the workspace.
func openWorkspace(folder string) (*os.Root, error) {
	if !filepath.IsAbs(folder) {
		return nil, errors.New("请先打开工作区文件夹")
	}
	invalid := errors.New("无法访问工作区目录或目录为链接")
	info, err := os.Lstat(filepath.Clean(folder))
	if err != nil || !info.IsDir() {
		return nil, invalid
	}
	path, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return nil, invalid
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, invalid
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, invalid
	}
	return root, nil
}

func skipRepoDir(name string) bool {
	switch strings.ToLower(name) {
	case ".git", ".hg", ".svn", "node_modules", "vendor", "target", "build", "dist", "out", ".next", ".nuxt", ".cache", ".gradle", ".venv", "venv", "__pycache__":
		return true
	}
	return !utf8.ValidString(name)
}

// Reject even links pointing back inside the workspace. Check the opened
// directory against the original entry before using it for the next step.
func childDirectory(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("仓库路径包含链接或无效目录")
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		child.Close()
		return nil, errors.New("仓库路径已变更，请刷新")
	}
	return child, nil
}

// RepositoryPath checks the requested checkout on every call. Discovery is
// a convenience for the picker, never an authorization cache.
func RepositoryPath(folder, requested string) (string, error) {
	root, err := openWorkspace(folder)
	if err != nil {
		return "", err
	}
	defer func() { root.Close() }()
	rel, err := filepath.Rel(root.Name(), requested)
	invalid := errors.New("请选择当前工作区内的 Git 仓库")
	if err != nil || !filepath.IsLocal(rel) || filepath.Join(root.Name(), rel) != requested {
		return "", invalid
	}
	if rel != "." {
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			if strings.EqualFold(part, ".git") {
				return "", invalid
			}
			child, err := childDirectory(root, part)
			if err != nil {
				return "", invalid
			}
			root.Close()
			root = child
		}
	}
	if err := checkRepository(root); err != nil {
		return "", err
	}
	return requested, nil
}

// DiscoverRepositories inspects directory metadata only. Read bounded batches
// even when a single build or generated directory contains millions of files.
func DiscoverRepositories(ctx context.Context, folder string) (RepositoryList, error) {
	root, err := openWorkspace(folder)
	if err != nil {
		return RepositoryList{}, err
	}
	defer root.Close()
	out := RepositoryList{Root: root.Name(), Repositories: []string{}}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	remaining := maxRepoEntries
	// Leave room for the root and RPC envelope in the SDK's 1 MiB message.
	bytesLeft := 512 << 10
	var visit func(*os.Root, int) bool
	visit = func(dir *os.Root, depth int) bool {
		if ctx.Err() != nil {
			return false
		}
		if checkRepository(dir) == nil {
			encoded, _ := json.Marshal(dir.Name())
			bytesLeft -= len(encoded) + 1
			if len(out.Repositories) == maxRepositories || bytesLeft < 0 {
				return false
			}
			out.Repositories = append(out.Repositories, dir.Name())
		}
		f, err := dir.Open(".")
		if err != nil {
			out.Truncated = true
			return true
		}
		defer f.Close()
		for {
			entries, err := f.ReadDir(128)
			for _, entry := range entries {
				if remaining == 0 || ctx.Err() != nil {
					return false
				}
				remaining--
				if !entry.IsDir() || skipRepoDir(entry.Name()) {
					continue
				}
				if depth == maxRepoDepth {
					out.Truncated = true
					continue
				}
				child, err := childDirectory(dir, entry.Name())
				if err != nil {
					out.Truncated = true
					continue
				}
				more := visit(child, depth+1)
				child.Close()
				if !more {
					return false
				}
			}
			if err != nil {
				if err != io.EOF {
					out.Truncated = true
				}
				return true
			}
		}
	}
	if !visit(root, 0) {
		out.Truncated = true
	}
	slices.Sort(out.Repositories)
	return out, nil
}

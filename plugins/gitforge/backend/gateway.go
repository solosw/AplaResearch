package backend

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func checkRepository(dir *os.Root) error {
	invalid := errors.New("请选择包含普通 .git 目录的 Git 仓库根目录")
	meta, err := childDirectory(dir, ".git")
	if err != nil {
		return invalid
	}
	defer meta.Close()
	head, err := meta.Lstat("HEAD")
	if err != nil || !head.Mode().IsRegular() || head.Size() == 0 {
		return invalid
	}
	for _, name := range []string{"objects", "refs"} {
		info, err := meta.Lstat(name)
		if err != nil || !info.IsDir() {
			return invalid
		}
	}
	for _, name := range []string{
		"commondir", "gitdir", "objects/info", "objects/info/alternates", "objects/info/http-alternates",
		"config", "config.worktree", "index", "packed-refs", "logs", "hooks", "info", "rebase-merge", "rebase-apply",
	} {
		st, err := meta.Lstat(filepath.FromSlash(name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || name == "commondir" || name == "gitdir" || strings.HasSuffix(name, "alternates") || st.Mode()&os.ModeSymlink != 0 {
			return errors.New("不支持外置或链接的 Git 元数据")
		}
	}
	return nil
}

func checkFile(root, path string) error {
	if !fs.ValidPath(path) || path == "." || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return errors.New("文件路径无效")
	}
	if _, err := filepath.Localize(path); err != nil {
		return errors.New("工作区路径无效")
	}
	for _, part := range strings.Split(path, "/") {
		if strings.EqualFold(part, ".git") {
			return errors.New("不能访问 Git 内部文件")
		}
		root = filepath.Join(root, part)
		info, err := os.Lstat(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			return errors.New("不支持链接或特殊文件")
		}
		if info.IsDir() {
			if _, err := os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
				return errors.New("请切换到对应的子仓库再操作")
			}
		}
	}
	return nil
}

type Request struct {
	Command string
	Path    string
	Options SnapshotOptions
	Request struct {
		DiffRequestWire
		FromSha    string
		BeforeSha  string
		Base       string
		Limit      int
		Skip       *int
		GraphScope string
		Filter     *HistoryFilter `json:"filter,omitempty"`
		Text       string
		Fields     []string
		Regex      bool
	}
	Action struct {
		Kind, Target string
		Meta         map[string]any
	}
}

func Call(ctx context.Context, path string, r Request) (any, error) {
	if path == "" || r.Path != path {
		return nil, errors.New("请求不属于当前工作区")
	}
	if err := checkConfig(ctx, path); err != nil {
		return nil, err
	}
	q := r.Request
	sha, to := deref(q.Sha, ""), deref(q.ToSha, "")
	for _, rev := range []string{sha, to, q.FromSha, q.Base} {
		if rev != "" {
			if _, err := checkedRev(rev, "revision"); err != nil {
				return nil, err
			}
		}
	}
	if q.Limit < 0 || q.Limit > 1000 || r.Options.CommitLimit != nil && (*r.Options.CommitLimit < 0 || *r.Options.CommitLimit > 1000) {
		return nil, errors.New("请求的提交数量超出限制")
	}
	switch r.Command {
	case "git_get_image_preview", "git_get_blame", "git_get_file_history", "git_get_diff", "git_get_conflict":
		if err := checkFile(path, q.Path); err != nil {
			return nil, err
		}
	}
	var value any
	var gerr *GitError
	switch r.Command {
	case "git_open_repo":
		value, gerr = OpenRepo(ctx, path, r.Options)
	case "git_snapshot":
		value, gerr = BuildSnapshot(ctx, path, r.Options)
	case "git_authors":
		value, gerr = historyAuthors(ctx, path)
	case "git_commit_page":
		value, gerr = CommitPage(ctx, CommitPageRequestWire{
			Path: path, Limit: &q.Limit, Skip: q.Skip, BeforeSha: q.BeforeSha,
			GraphScope: q.GraphScope, Filter: q.Filter,
		})
	case "git_get_diff":
		value, gerr = FetchDiff(ctx, path, q.DiffRequestWire)
	case "git_get_commit_files":
		value, gerr = CommitFiles(ctx, path, sha)
	case "git_get_compare_files":
		value, gerr = CompareFiles(ctx, path, q.FromSha, to)
	case "git_get_blame":
		value, gerr = FetchBlame(ctx, path, q.DiffRequestWire)
	case "git_get_file_history":
		value, gerr = FetchFileHistory(ctx, path, q.Path, q.Limit)
	case "git_get_conflict":
		value, gerr = FetchConflict(ctx, path, q.Path)
	case "git_get_image_preview":
		value, gerr = FetchImagePreview(ctx, path, q.DiffRequestWire)
	case "git_get_rebase_commits":
		value, gerr = FetchRebaseCommits(ctx, path, q.Base)
	case "git_search":
		value, gerr = Search(ctx, SearchRequestWire{Path: path, Text: q.Text, Fields: q.Fields, Limit: q.Limit, Regex: q.Regex, GraphScope: q.GraphScope})
	case "git_execute_action":
		a := r.Action
		switch a.Kind {
		case "stage", "unstage", "stage-patch", "unstage-patch", "discard-file", "discard-patch", "restore-file", "mark-conflict-resolved", "resolve-conflict-ours", "resolve-conflict-theirs", "resolve-conflict-block":
			if err := checkFile(path, a.Target); err != nil {
				return nil, err
			}
			if strings.HasSuffix(a.Kind, "-patch") && strings.ContainsAny(a.Target, "*?[\\") {
				return nil, errors.New("此文件名仅支持整文件操作")
			}
		case "worktree-add", "worktree-remove", "lfs-track", "lfs-untrack", "lfs-prune", "undo", "redo":
			return nil, errors.New("当前工作区不支持此操作")
		}
		name, _ := metaString(a.Meta, "remote")
		if name == "" && (a.Kind == "push-upstream" || a.Kind == "prune") {
			name = "origin"
		}
		if name != "" {
			list, _ := RunGit(ctx, path, "remote")
			if !list.Ok() || strings.TrimSpace(name) != name || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "/:\\\n\r") || !strings.Contains("\n"+list.Stdout, "\n"+name+"\n") {
				return nil, errors.New("请选择仓库已有的远程名称")
			}
		}
		if branch, _ := metaString(a.Meta, "remoteBranch"); branch != "" {
			ref, _ := RunGit(ctx, path, "check-ref-format", "refs/heads/"+branch)
			if !ref.Ok() {
				return nil, errors.New("无效的远程分支名称")
			}
		}
		value = ExecuteAction(ctx, path, a.Kind, a.Target, a.Meta)
	default:
		return nil, errors.New("不支持此 Git 操作")
	}
	if ctx.Err() != nil {
		return nil, errors.New("操作已取消或超时，请刷新确认仓库状态")
	}
	if gerr != nil {
		return nil, gerr
	}
	return value, nil
}

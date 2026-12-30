package backend

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// HistoryFilter uses browser-local calendar boundaries converted to Unix
// seconds. Since is inclusive, Until is exclusive, both compare against %ct.
type HistoryFilter struct {
	Author  string `json:"author,omitempty"`
	Since   *int64 `json:"since,omitempty"`
	Until   *int64 `json:"until,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Message string `json:"message,omitempty"`
}

func (f HistoryFilter) revisions(ctx context.Context, path, scope string, tracked []string) ([]string, *GitError) {
	for _, text := range []string{f.Author, f.Message, f.Branch} {
		if len(text) > 4096 || !utf8.ValidString(text) || strings.ContainsFunc(text, unicode.IsControl) {
			return nil, unknownErr("无效的提交筛选条件")
		}
	}
	if f.Since != nil && f.Until != nil && *f.Since >= *f.Until {
		return nil, unknownErr("无效的提交日期范围")
	}
	if f.Branch != "" {
		ref := "refs/heads/" + f.Branch
		if strings.HasPrefix(f.Branch, "-") || strings.TrimSpace(f.Branch) != f.Branch {
			return nil, unknownErr("无效的本地分支名称")
		}
		valid, _ := RunGit(ctx, path, "check-ref-format", ref)
		if !valid.Ok() {
			return nil, unknownErr("无效的本地分支名称")
		}
		// Pin the exact local ref. Never pass a user-provided revision expression
		// to log, even if a tag or a path has the same name.
		tip, _ := RunGit(ctx, path, "show-ref", "--verify", "--hash", ref)
		if !tip.Ok() {
			return nil, unknownErr("找不到指定的本地分支")
		}
		return []string{strings.TrimSpace(tip.Stdout)}, nil
	}
	if scope == "head" {
		return append([]string{"--end-of-options", "HEAD"}, tracked...), nil
	}
	return []string{"--all"}, nil
}

// Stream NUL-separated fields so a large history does not need to fit in a
// single Git response. Only the selected page is later loaded with decorations.
func walkHistory(ctx context.Context, path string, revs, fields []string, visit func([]string)) *GitError {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"log", "-z", "--no-decorate", "--no-notes", "--format=" + strings.Join(fields, "%x00")}
	args = append(args, revs...)
	cmd := readGitCommand(ctx, path, append(args, "--")...)
	var stderr output
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return unknownErr(err.Error())
	}
	if err = cmd.Start(); err != nil {
		return unknownErr(err.Error())
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(nil, maxActionOutput)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, 0); i >= 0 {
			return i + 1, data[:i], nil
		}
		if atEOF && len(data) > 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	row := make([]string, 0, len(fields))
	for scanner.Scan() {
		row = append(row, scanner.Text())
		if len(row) == len(fields) {
			visit(row)
			row = row[:0]
		}
	}
	if scanner.Err() != nil {
		cancel()
	}
	err = cmd.Wait()
	if scanner.Err() != nil || len(row) != 0 {
		return unknownErr("Git 历史字段过大或不完整")
	}
	if err != nil {
		return ClassifyGitError(stderr.String(), cmd.ProcessState.ExitCode())
	}
	return nil
}

func filteredWindow(ctx context.Context, req CommitPageRequestWire, f HistoryFilter, tracked []string, limit, skip int) (*CommitPageResultWire, *AuthorRegistry, *GitError) {
	revs, gerr := f.revisions(ctx, req.Path, req.GraphScope, tracked)
	if gerr != nil {
		return nil, nil, gerr
	}
	fields := []string{"%H", "%ct", "%an", "%ae"}
	if f.Message != "" {
		fields = append(fields, "%B")
	}
	author, message := strings.ToLower(f.Author), strings.ToLower(f.Message)
	cursor := req.Skip == nil && req.BeforeSha != ""
	total := 0
	var ids []string
	// Match the literal fields independently. Git's header grep can also
	// match the timestamp, and early date pruning drops clock-skewed parents.
	gerr = walkHistory(ctx, req.Path, revs, fields, func(row []string) {
		stamp, err := strconv.ParseInt(row[1], 10, 64)
		if err != nil || !isHexSha(row[0]) || len(row[0]) != 40 && len(row[0]) != 64 {
			return
		}
		if f.Since != nil && stamp < *f.Since || f.Until != nil && stamp >= *f.Until {
			return
		}
		if author != "" && !strings.Contains(strings.ToLower(row[2]), author) && !strings.Contains(strings.ToLower(row[3]), author) {
			return
		}
		if message != "" && !strings.Contains(strings.ToLower(row[4]), message) {
			return
		}
		total++
		if cursor {
			skip = total
			cursor = row[0] != req.BeforeSha
			return
		}
		if total > skip && len(ids) < limit {
			ids = append(ids, row[0])
		}
	})
	if gerr != nil {
		return nil, nil, gerr
	}
	authors := NewAuthorRegistry()
	if len(ids) == 0 {
		return commitPageResult([]WireCommit{}, total, skip, limit), authors, nil
	}
	// stdin avoids the Windows command-line length limit on large pages.
	out, err := runGitInput(ctx, req.Path, strings.Join(ids, "\n")+"\n", "log", "--no-walk=unsorted", "--decorate=short", "--format="+logFormat(), "--stdin")
	if err != nil || !out.Ok() {
		return nil, nil, ClassifyGitError(out.Stderr, out.Exit)
	}
	commits := ParseCommits(out.Stdout, authors, LoadRefRegistry(ctx, req.Path))
	return commitPageResult(commits, total, skip, limit), authors, nil
}

type historyAuthor struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type authorList struct {
	Authors   []historyAuthor `json:"authors"`
	Truncated bool            `json:"truncated"`
}

func historyAuthors(ctx context.Context, path string) (authorList, *GitError) {
	const limit = 500
	result := authorList{Authors: []historyAuthor{}}
	var keys []string
	gerr := walkHistory(ctx, path, []string{"--all"}, []string{"%an", "%ae"}, func(row []string) {
		key := strings.ToLower(row[0] + "\x00" + row[1])
		index, found := slices.BinarySearch(keys, key)
		if found {
			return
		}
		if len(keys) == limit {
			result.Truncated = true
			if index == limit {
				return
			}
			keys = keys[:limit-1]
			result.Authors = result.Authors[:limit-1]
		}
		keys = slices.Insert(keys, index, key)
		result.Authors = slices.Insert(result.Authors, index, historyAuthor{Name: row[0], Email: row[1]})
	})
	return result, gerr
}

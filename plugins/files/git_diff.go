package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// JSON escaping can expand one byte to six in a 1 MiB RPC response.
const gitDiffLimit = 128 << 10

type gitPatch struct {
	Path      string `json:"path"`
	Diff      string `json:"diff"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

var errGitPath = errors.New("只能查看当前工作区内有变更的普通文件")

func gitChanges(root *os.Root, path string) (any, error) {
	if path != "" && !validGitPath(path) {
		return nil, errGitPath
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	// Decorations may be stale. Always check current membership before a diff.
	status, repo, err := readGitStatus(ctx, root)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return status, nil
	}
	for _, f := range status.Files {
		if f.Path != path {
			continue
		}
		file, err := openGitFile(root, path, strings.Contains(f.Status, "D"))
		if err != nil {
			return nil, err
		}
		if file != nil {
			defer file.Close()
		}
		if f.Status == "??" {
			return gitUntracked(file, path)
		}
		if f.OldPath != "" {
			old, err := openGitFile(root, f.OldPath, true)
			if err != nil {
				return nil, err
			}
			if old != nil {
				old.Close()
			}
		}
		return repo.diff(ctx, f, file)
	}
	return nil, errGitPath
}

// Git pathspecs can also match a directory. Reject links, special files and
// directories, but allow a deletion whose parent directory is gone too.
func openGitFile(root *os.Root, path string, allowMissing bool) (*os.File, error) {
	dir, name, err := parentDir(root, path, nil)
	var info os.FileInfo
	if err == nil {
		defer dir.Close()
		info, err = dir.Lstat(name)
	}
	if allowMissing && os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || !safeEntry(info) {
		return nil, errGitPath
	}
	file, err := dir.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, errGitPath
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !safeOpened(file, opened) {
		file.Close()
		return nil, errGitPath
	}
	return file, nil
}

func (repo gitRepo) diff(ctx context.Context, f gitChange, file *os.File) (gitPatch, error) {
	patch := gitPatch{Path: f.Path}
	// Compare HEAD to index and index to disk separately. A later edit can
	// undo a staged edit without removing either change from git status.
	staged := f.Status[0] != ' ' && f.Tone != "conflict"
	working := f.Status[1] != ' ' || f.Tone == "conflict"
	var out bytes.Buffer
	for _, cached := range []bool{true, false} {
		if cached && !staged || !cached && !working {
			continue
		}
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=all", "--find-renames", "--relative"}
		if cached {
			args = append(args, "--cached")
		}
		args = append(args, "--", f.Path)
		if f.OldPath != "" && (cached && f.Status[0] == 'R' || !cached && f.Status[1] == 'R') {
			args = append(args, f.OldPath)
		}
		if staged && working {
			if cached {
				out.WriteString("已暂存\n")
			} else {
				out.WriteString("\n未暂存\n")
			}
		}
		remaining := gitDiffLimit - out.Len()
		if remaining <= 0 {
			patch.Truncated = true
			break
		}
		if !cached && f.Status == "D?" {
			if file == nil {
				return patch, errGitPath
			}
			added, err := gitUntracked(file, f.Path)
			if err != nil {
				return patch, err
			}
			patch.Binary = patch.Binary || added.Binary
			patch.Truncated = added.Truncated || len(added.Diff) > remaining
			out.WriteString(added.Diff[:min(len(added.Diff), remaining)])
			break
		}
		data, cut, err := repo.run(ctx, remaining, args...)
		if err != nil {
			return patch, err
		}
		// Attributes may force text output even for a binary blob.
		if bytes.IndexByte(data, 0) >= 0 {
			patch.Binary = true
		} else {
			patch.Binary = patch.Binary || bytes.Contains(data, []byte("\nBinary files "))
			out.Write(data)
		}
		if cut {
			patch.Truncated = true
			break
		}
	}
	patch.Diff = strings.ToValidUTF8(out.String(), "�")
	return patch, nil
}

// An untracked path has no index blob. Read the pinned file, without asking
// Git to interpret the path as an option, a revision or a no-index operand.
func gitUntracked(file *os.File, path string) (gitPatch, error) {
	patch := gitPatch{Path: path}
	data, err := io.ReadAll(io.LimitReader(file, gitDiffLimit+1))
	if err != nil {
		return patch, errGitRead
	}
	if len(data) > gitDiffLimit {
		patch.Truncated = true
		data = data[:gitDiffLimit]
		for i := 0; i < utf8.UTFMax-1 && !utf8.Valid(data); i++ {
			data = data[:len(data)-1]
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		patch.Binary = true
		return patch, nil
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- /dev/null\n+++ b/%s\n", path)
	if len(data) > 0 {
		text := strings.TrimSuffix(string(data), "\n")
		fmt.Fprintf(&out, "@@ -0,0 +1,%d @@\n+", strings.Count(text, "\n")+1)
		out.WriteString(strings.ReplaceAll(text, "\n", "\n+"))
		out.WriteByte('\n')
		if !patch.Truncated && data[len(data)-1] != '\n' {
			out.WriteString("\\ No newline at end of file\n")
		}
	}
	patch.Diff = out.String()
	if len(patch.Diff) > gitDiffLimit {
		patch.Diff = strings.ToValidUTF8(patch.Diff[:gitDiffLimit], "")
		patch.Truncated = true
	}
	return patch, nil
}

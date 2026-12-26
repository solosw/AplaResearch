package repository

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxEntries = 4096 // Includes directories.
	maxBytes   = 256 << 20
)

var (
	objectID = regexp.MustCompile("^([0-9a-f]{40}|[0-9a-f]{64})$")
	errTree  = errors.New("Git 仓库包含不安全的路径、链接、子模块或特殊文件")
	errLimit = errors.New("Git 插件包超过 4096 个目录和文件或 256 MiB 展开限制")
	errBlob  = errors.New("无法读取 Git 文件内容")
)

type blob struct {
	id, name string
	mode     fs.FileMode
}

func (r repository) export(ctx context.Context, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	// Walk the Git tree itself. A checkout would materialize links, hide gitlinks
	// as directories and apply .gitattributes before we could inspect the files.
	e := exporter{root: root}
	if err := r.run(ctx, nil, e.readTree, "--git-dir=repo.git", "ls-tree", "-rtz", "HEAD"); err != nil {
		return err
	}
	return r.run(ctx, &e.ids, e.writeFiles, "--git-dir=repo.git", "cat-file", "--batch")
}

type exporter struct {
	root  *os.Root
	files []blob
	ids   bytes.Buffer
}

func (e *exporter) readTree(in *bufio.Reader) error {
	for count := 0; ; count++ {
		record, err := in.ReadSlice(0)
		if err == io.EOF && len(record) == 0 {
			return nil
		}
		if err != nil {
			return errTree
		}
		if count >= maxEntries {
			return errLimit
		}
		file, err := parseEntry(string(record[:len(record)-1]))
		if err != nil {
			return err
		}
		if file.mode.IsDir() {
			if err := e.root.Mkdir(file.name, 0700); err != nil {
				return errTree
			}
			continue
		}
		e.files = append(e.files, file)
		e.ids.WriteString(file.id + "\n")
	}
}

func (e *exporter) writeFiles(in *bufio.Reader) error {
	remaining := int64(maxBytes)
	for _, file := range e.files {
		line, err := in.ReadSlice('\n')
		if err != nil {
			return errBlob
		}
		value, ok := strings.CutPrefix(string(line[:len(line)-1]), file.id+" blob ")
		size, err := strconv.ParseInt(value, 10, 64)
		if !ok || err != nil || size < 0 {
			return errBlob
		}
		if size > remaining {
			return errLimit
		}
		remaining -= size
		out, err := e.root.OpenFile(file.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, file.mode)
		if err != nil {
			return errTree
		}
		_, err = io.CopyN(out, in, size)
		if closeErr := out.Close(); err != nil || closeErr != nil {
			return errBlob
		}
		if c, err := in.ReadByte(); err != nil || c != '\n' {
			return errBlob
		}
	}
	if _, err := in.ReadByte(); err != io.EOF {
		return errBlob
	}
	return nil
}

func parseEntry(record string) (blob, error) {
	meta, path, ok := strings.Cut(record, "\t")
	if !ok || path == "." || strings.ContainsAny(path, "\\:") {
		return blob{}, errTree
	}
	name, err := filepath.Localize(path)
	if err != nil {
		return blob{}, errTree
	}
	for part := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(part, ".git") {
			return blob{}, errTree
		}
	}
	fields := strings.Split(meta, " ")
	if len(fields) != 3 || !objectID.MatchString(fields[2]) {
		return blob{}, errTree
	}
	switch fields[0] + " " + fields[1] {
	case "040000 tree":
		return blob{fields[2], name, fs.ModeDir}, nil
	case "100644 blob":
		return blob{fields[2], name, 0400}, nil
	case "100755 blob":
		return blob{fields[2], name, 0500}, nil
	default:
		return blob{}, errTree
	}
}

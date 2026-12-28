//go:build darwin || linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

type terminalSpec struct {
	command, dir, file, detail string
	args                       []string
	info                       os.FileInfo
	read                       func() (any, error)
}

func validTermPath(path string) bool {
	if !validChangePath(path) {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(part, ".") || privateChangeName(part) {
			return false
		}
	}
	return true
}

// Accept only fixed system executables. An approved terminal is not a shell,
// a script runner, or a way to access the agent's environment or login files.
func validateTerminal(workspace string, p terminalRequest) (s terminalSpec, err error) {
	invalid := errors.New("终端仅支持系统只读命令与受限参数，不允许脚本、凭据或任意路径")
	if !filepath.IsAbs(workspace) || len(p.Args) > 64 || p.OutputByteLimit != nil && *p.OutputByteLimit < 0 {
		return s, invalid
	}
	if p.Cwd == "" {
		p.Cwd = workspace
	}
	if !filepath.IsAbs(p.Cwd) {
		return s, invalid
	}
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return s, err
	}
	s.dir, err = filepath.EvalSymlinks(p.Cwd)
	if err != nil {
		return s, err
	}
	rel, err := filepath.Rel(root, s.dir)
	if err != nil || rel != "." && !validTermPath(rel) {
		return s, errors.New("工作目录须位于本工作区内")
	}
	s.info, err = os.Stat(s.dir)
	if err != nil || !s.info.IsDir() {
		return s, invalid
	}
	for _, arg := range append(p.Args[:len(p.Args):len(p.Args)], s.dir) {
		if len(arg) > 4096 || archiveText(arg) != arg || strings.IndexFunc(arg, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
		}) >= 0 {
			return s, invalid
		}
	}
	name := filepath.Base(p.Command)
	args := p.Args
	switch name {
	case "pwd", "true", "false":
		if len(args) != 0 {
			return s, invalid
		}
	case "uname":
		if len(args) > 1 || len(args) == 1 && args[0] != "-a" && args[0] != "-m" && args[0] != "-s" {
			return s, invalid
		}
	case "echo":
	case "printf":
		// Avoid attacker-controlled field widths and unbounded allocations.
		if len(args) == 0 || strings.ContainsAny(args[0], "0123456789*") && strings.Contains(args[0], "%") {
			return s, invalid
		}
	case "sleep":
		if len(args) != 1 {
			return s, invalid
		}
		seconds, e := strconv.ParseUint(args[0], 10, 8)
		if e != nil || seconds > 120 {
			return s, invalid
		}
	case "ls":
		for _, arg := range args {
			if arg != "." && (len(arg) < 2 || arg[0] != '-' || strings.Trim(arg[1:], "1alAthSd") != "") {
				return s, invalid
			}
		}
	case "cat", "wc", "head", "tail", "grep":
		if len(args) == 0 {
			return s, invalid
		}
		s.file, args = args[len(args)-1], args[:len(args)-1]
		if filepath.IsAbs(s.file) {
			s.file, err = filepath.Rel(s.dir, s.file)
			if err != nil {
				return s, invalid
			}
		}
		if !validTermPath(s.file) {
			return s, invalid
		}
		raw, _ := json.Marshal(map[string]string{"path": filepath.Join(s.dir, s.file)})
		_, _, s.read, err = prepareClientFile(s.dir, "fs/read_text_file", raw)
		if err != nil {
			return s, err
		}
		switch name {
		case "grep":
			if len(args) == 0 {
				return s, invalid
			}
			pattern := args[len(args)-1]
			args = args[:len(args)-1]
			for _, arg := range args {
				if arg != "-i" && arg != "-n" && arg != "-F" && arg != "-c" {
					return s, invalid
				}
			}
			args = append(args[:len(args):len(args)], "-F", "-e", pattern)
		case "head", "tail":
			if len(args) > 0 {
				if len(args) != 2 || args[0] != "-n" {
					return s, invalid
				}
				if _, e := strconv.ParseUint(args[1], 10, 16); e != nil {
					return s, invalid
				}
			}
		case "wc":
			for _, arg := range args {
				if arg != "-l" && arg != "-c" && arg != "-w" {
					return s, invalid
				}
			}
		case "cat":
			if len(args) != 0 {
				return s, invalid
			}
		}
	default:
		return s, invalid
	}
	for _, dir := range []string{"/bin", "/usr/bin"} {
		path := filepath.Join(dir, name)
		if p.Command != name && p.Command != path {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			s.command = path
			break
		}
	}
	if s.command == "" {
		return s, invalid
	}
	s.args = args
	argv, _ := json.Marshal(append([]string{s.command}, s.args...))
	s.detail = fmt.Sprintf("命令以运行内核的本机账户权限执行，输出将返回 Agent。仅允许本次运行，最长 120 秒。\n工作目录 %q\n程序与参数 %s", s.dir, argv)
	if s.file != "" {
		s.detail += fmt.Sprintf("\n从文件读取标准输入 %q", s.file)
	}
	return s, nil
}

// Recheck the directory after approval. Pass a bounded copy via stdin so the
// subprocess cannot reopen a replaced file, use option-like names or follow links.
func (s terminalSpec) input() (io.Reader, error) {
	invalid := errors.New("工作目录已改变，或输入文件不可读、含敏感信息或超限")
	dir, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, invalid
	}
	defer dir.Close()
	info, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, s.info) {
		return nil, invalid
	}
	if s.read == nil {
		return nil, nil
	}
	result, err := s.read()
	if err != nil {
		return nil, err
	}
	return strings.NewReader(result.(map[string]string)["content"]), nil
}

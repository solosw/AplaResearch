package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxSkillBytes = 32 << 10

type skillInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	body, dir   string
	manualOnly  bool
}

// Read only ordinary, single-link files. A checkout may contain links pointing
// elsewhere in the user's home or a FIFO that would block a settings request.
func readExtensionFile(dir *os.Root, name string, limit int64) ([]byte, error) {
	before, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || !changeEntry(before) || before.Size() > limit {
		return nil, errors.New("扩展文件类型或大小不符合要求")
	}
	f, err := dir.OpenFile(name, changeReadFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !changeOpened(f, info) {
		return nil, errors.New("扩展文件不能使用链接")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("扩展文件过大或不是 UTF-8 文本")
	}
	return data, nil
}

// Pin each directory and reject even links that stay within the root, so a
// skill can never redirect discovery to another configuration directory.
func skillDirectory(root *os.Root, name string) *os.Root {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || !changeEntry(info) {
		return nil
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil
	}
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil
	}
	return dir
}

// Only expose scalar name and description fields. Strip front matter so hooks
// and other client-specific metadata are never interpreted as instructions.
func skillMetadata(text, fallback string) (name, description, body string, manualOnly bool) {
	name, body = fallback, text
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if lines[0] != "---" || !slices.Contains(lines[1:], "---") {
		return name, description, body, false
	}
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			body = strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			break
		}
		key, value, _ := strings.Cut(lines[i], ":")
		value = strings.TrimSpace(value)
		if key == "description" && (strings.HasPrefix(value, ">") || strings.HasPrefix(value, "|")) {
			start := i + 1
			for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
				i++
			}
			value = strings.Join(lines[start:i+1], " ")
		}
		value = strings.Join(strings.Fields(strings.Trim(value, "\"'")), " ")
		if strings.IndexFunc(value, unicode.IsControl) != -1 {
			continue
		}
		switch key {
		case "name":
			if value != "" && len(value) <= 128 {
				name = value
			}
		case "description":
			description = value
		case "disable-model-invocation":
			switch strings.ToLower(value) {
			case "true", "yes", "1":
				manualOnly = true
			}
		case "user-invocable":
			switch strings.ToLower(value) {
			case "false", "no", "0":
				return "", "", "", true
			}
		}
	}
	if len(description) > 384 {
		description = description[:384]
		for !utf8.ValidString(description) {
			description = description[:len(description)-1]
		}
	}
	return name, description, body, manualOnly
}

func discoverSkills(workspace string) []skillInfo {
	home, err := os.UserHomeDir()
	if err != nil {
		if u, err := user.Current(); err == nil {
			home = u.HomeDir
		}
	}
	skills := []skillInfo{}
	seen := make(map[string]bool)
	for _, base := range []string{workspace, home} {
		if !filepath.IsAbs(base) {
			continue
		}
		root, err := os.OpenRoot(base)
		if err != nil {
			continue
		}
		for _, provider := range []string{".agents", ".claude", ".codex", ".gemini", ".opencode"} {
			if len(skills) >= 256 {
				break
			}
			parent := skillDirectory(root, provider)
			if parent == nil {
				continue
			}
			dir := skillDirectory(parent, "skills")
			parent.Close()
			if dir == nil {
				continue
			}
			list, err := dir.Open(".")
			if err != nil {
				dir.Close()
				continue
			}
			entries, _ := list.ReadDir(128)
			list.Close()
			slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
			for _, entry := range entries {
				folder := entry.Name()
				if len(skills) >= 256 {
					break
				}
				if !entry.IsDir() || strings.HasPrefix(folder, ".") || len(folder) > 128 || !utf8.ValidString(folder) || strings.IndexFunc(folder, unicode.IsControl) != -1 || credential.MatchString(folder) {
					continue
				}
				child := skillDirectory(dir, folder)
				if child == nil {
					continue
				}
				data, err := readExtensionFile(child, "SKILL.md", maxSkillBytes)
				child.Close()
				if err != nil || credential.Match(data) {
					continue
				}
				text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
				if text == "" {
					continue
				}
				name, description, body, manualOnly := skillMetadata(text, folder)
				if body == "" || seen[name] {
					continue
				}
				// Resolve duplicate names consistently, preferring workspace skills.
				seen[name] = true
				// Do not accept a path from the UI. Re-discovery binds the selection to
				// this workspace, directory and the exact content shown at selection time.
				baseDir := filepath.Join(base, provider, "skills", folder)
				id := fmt.Sprintf("%x", sha256.Sum256([]byte(workspace+"\x00"+baseDir+"\x00"+text)))
				skills = append(skills, skillInfo{id, name, description, body, baseDir, manualOnly})
			}
			dir.Close()
		}
		root.Close()
		if filepath.Clean(workspace) == filepath.Clean(home) {
			break
		}
	}
	slices.SortFunc(skills, func(a, b skillInfo) int {
		return strings.Compare(a.Name, b.Name)
	})
	return skills
}

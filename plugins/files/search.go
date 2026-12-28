package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const maxMatches = 200

type match struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Text   string `json:"text"`
}

type searchResult struct {
	Matches   []match `json:"matches"`
	Truncated bool    `json:"truncated"`
}

type searcher struct {
	searchResult
	query     []byte
	deadline  time.Time
	remaining int
}

func search(root *os.Root, query string) (searchResult, error) {
	if query == "" || strings.IndexByte(query, 0) >= 0 {
		return searchResult{}, errors.New("请输入有效的搜索文本")
	}
	s := searcher{searchResult: searchResult{Matches: []match{}}, query: []byte(query), deadline: time.Now().Add(3 * time.Second), remaining: maxMessage - 512}
	if err := s.walk(root, "", 0); err != nil {
		return searchResult{}, err
	}
	slices.SortStableFunc(s.Matches, func(a, b match) int { return cmp.Compare(a.Path, b.Path) })
	return s.searchResult, nil
}

func (s *searcher) walk(dir *os.Root, prefix string, depth int) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	for !s.Truncated {
		names, err := f.Readdirnames(128)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		for _, name := range names {
			if s.Truncated || time.Now().After(s.deadline) {
				s.Truncated = true
				return nil
			}
			if !validName(name) || strings.EqualFold(name, ".git") || strings.EqualFold(name, "node_modules") {
				continue
			}
			info, err := dir.Lstat(name)
			if err != nil || !safeEntry(info) {
				continue
			}
			path := prefix + name
			if info.IsDir() {
				if depth >= 64 {
					s.Truncated = true
					return nil
				}
				child, err := childDir(dir, name)
				if err != nil {
					continue
				}
				err = s.walk(child, path+"/", depth+1)
				child.Close()
				if err != nil {
					continue
				}
			} else if data, err := load(dir, name, info); err == nil {
				s.scan(path, bytes.TrimPrefix(data, []byte(bom)))
			}
		}
	}
	return nil
}

func (s *searcher) scan(path string, data []byte) {
	line, start, offset, previous, column := 1, 0, 0, 0, 1
	for {
		pos := bytes.Index(data[offset:], s.query)
		if pos < 0 {
			return
		}
		pos += offset
		if len(s.Matches) == maxMatches || time.Now().After(s.deadline) {
			s.Truncated = true
			return
		}
		// Count each rune once, including newlines in the previous match.
		segment := data[previous:pos]
		if last := bytes.LastIndexByte(segment, '\n'); last >= 0 {
			line += bytes.Count(segment, []byte("\n"))
			start = previous + last + 1
			previous, column = start, 1
		}
		column += utf8.RuneCount(data[previous:pos])
		previous = pos
		m := match{path, line, column, snippet(data[start:], pos-start)}
		raw, _ := json.Marshal(m)
		s.remaining -= len(raw) + 1
		if s.remaining < 0 {
			s.Truncated = true
			return
		}
		s.Matches = append(s.Matches, m)
		offset = pos + len(s.query)
	}
}

// Bound the preview even for a single very long line. Never split a rune.
func snippet(line []byte, pos int) string {
	start := max(0, pos-120)
	for !utf8.RuneStart(line[start]) {
		start++
	}
	end := min(len(line), pos+360)
	if n := bytes.IndexByte(line[pos:end], '\n'); n >= 0 {
		end = pos + n
	}
	for end < len(line) && !utf8.RuneStart(line[end]) {
		end--
	}
	return string(bytes.TrimSuffix(line[start:end], []byte("\r")))
}

package store

import (
	"errors"
	"os"
	"strings"

	"github.com/solosw/AplaResearch/sdk/webasset"
)

// OpenPageAsset requires an installation pinned by Acquire. Descend one
// directory at a time so a link can't redirect a lookup to a sibling bundle.
func (s *Store) OpenPageAsset(id, name string) (*os.File, int64, error) {
	invalid := errors.New("页面资源无效")
	if !externalID(id) || !webasset.Valid(name) {
		return nil, 0, invalid
	}
	base, err := s.packageDir()
	if err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, 0, err
	}
	defer func() { root.Close() }()
	parts := strings.Split(id+"/"+name, "/")
	for _, part := range parts[:len(parts)-1] {
		info, err := root.Lstat(part)
		if err != nil || !info.IsDir() {
			return nil, 0, invalid
		}
		next, err := root.OpenRoot(part)
		if err != nil {
			return nil, 0, err
		}
		root.Close()
		root = next
		if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
			return nil, 0, invalid
		}
	}
	file := parts[len(parts)-1]
	info, err := root.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > webasset.MaxSize {
		return nil, 0, invalid
	}
	f, err := openExportFile(root, file, info)
	if err != nil {
		return nil, 0, err
	}
	return f, info.Size(), nil
}

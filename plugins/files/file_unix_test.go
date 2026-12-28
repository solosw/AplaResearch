//go:build darwin || linux

package main

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestSpecialFile(t *testing.T) {
	root := workspace(t)
	if err := unix.Mkfifo(filepath.Join(root.Name(), "pipe"), 0600); err != nil {
		t.Skip(err)
	}
	for _, op := range []string{"files.identify", "files.read", "files.delete", "files.copy", "files.rename"} {
		if _, err := execute(root, op, params{Path: "pipe", Paths: []string{"pipe"}, To: "renamed"}); err == nil {
			t.Fatal(op)
		}
	}
	if result, err := search(root, "abc"); err != nil || len(result.Matches) != 0 {
		t.Fatal(result, err)
	}
}

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsReviewCaseRename(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	reviewWrite(t, root, "Note.txt", "keep")
	p := reviewTurn(t, root, params{}, func() {
		if err := os.Rename(filepath.Join(root, "Note.txt"), filepath.Join(root, "note.txt")); err != nil {
			t.Fatal(err)
		}
	})
	if reviewFiles(t, root, p)[p.Value].CanUndo {
		t.Fatal("offered to delete renamed file")
	}
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("deleted renamed file")
	}
	if got, err := os.ReadFile(filepath.Join(root, p.Value)); err != nil || string(got) != "keep" {
		t.Fatal(string(got), err)
	}
}

func TestWindowsReviewInUse(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	const name = "目录/测试 文件.txt"
	reviewWrite(t, root, name, "before")
	p := reviewTurn(t, root, params{}, func() { reviewWrite(t, root, name, "after") })
	p.Value = name
	path := filepath.Join(root, name)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if reviewFiles(t, root, p)[name].CanUndo {
		t.Fatal("offered undo while another writer has the file open")
	}
	if _, err = reviewChange(root, p); err == nil {
		t.Fatal("undid an in-use file")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = reviewChange(root, p); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "before" {
		t.Fatal(string(got), err)
	}
}

func TestWindowsReviewAlternateStream(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()
	p := reviewTurn(t, root, params{}, func() { reviewWrite(t, root, "note.txt", "after") })
	stream := filepath.Join(root, p.Value) + ":metadata"
	if err := os.WriteFile(stream, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewChange(root, p); err == nil {
		t.Fatal("deleted file with named stream")
	}
	if got, err := os.ReadFile(stream); err != nil || string(got) != "preserve" {
		t.Fatal(string(got), err)
	}
}

func TestWindowsReviewNoReplace(t *testing.T) {
	root := t.TempDir()
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	stage, err := openChangeEntry(dir, "stage", false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	reviewWrite(t, root, "note.txt", "newer")
	if err := moveChangeFile(stage, dir, "note.txt"); err == nil {
		t.Fatal("overwrote a concurrent edit")
	}
	if got, err := os.ReadFile(filepath.Join(root, "note.txt")); err != nil || string(got) != "newer" {
		t.Fatal(string(got), err)
	}
	if err := moveChangeFile(stage, dir, "other.txt"); err != nil {
		t.Fatal(err)
	}
}

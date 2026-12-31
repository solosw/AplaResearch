package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpload(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("APLA_OWNER", "")
	root := workspace(t)
	dst := "目录"
	if err := root.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	block := bytes.Repeat([]byte{0, 1, 255}, uploadChunk/3)
	p := params{Destination: &dst, Name: "file.bin", Data: base64.StdEncoding.EncodeToString(block)}
	first, err := upload(root, p)
	if err != nil {
		t.Fatal(err)
	}
	p.Token = first.(map[string]string)["token"]
	if !validUploadID(p.Token) {
		t.Fatal("invalid transfer token")
	}
	if _, err := root.Lstat(dst + "/file.bin"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial file visible", err)
	}
	for _, token := range []string{"../../file", strings.Repeat("a", 64)} {
		forged := p
		forged.Token, forged.Abort = token, true
		if _, err := upload(root, forged); err == nil {
			t.Fatal("forged abort")
		}
	}
	other := p
	other.Offset = uploadChunk
	if _, err := upload(workspace(t), other); err == nil {
		t.Fatal("cross-workspace continuation")
	}
	t.Setenv("APLA_OWNER", "another connection")
	if _, err := upload(root, other); err == nil {
		t.Fatal("cross-connection continuation")
	}
	t.Setenv("APLA_OWNER", "")
	other.Name = "other.bin"
	if _, err := upload(root, other); err == nil {
		t.Fatal("renamed continuation")
	}
	if _, err := upload(root, p); err == nil {
		t.Fatal("duplicate chunk")
	}
	p.Offset = uploadChunk
	if more, err := upload(root, p); err != nil || more.(map[string]string)["token"] != p.Token {
		t.Fatal(more, err)
	}
	p.Offset, p.Final, p.Data = 2*uploadChunk, true, ""
	result, err := upload(root, p)
	if err != nil || result.(map[string]string)["path"] != dst+"/file.bin" {
		t.Fatal(result, err)
	}
	if data, err := root.ReadFile(dst + "/file.bin"); err != nil || !bytes.Equal(data, bytes.Repeat(block, 2)) {
		t.Fatal("wrong file data", err)
	}
	if _, err := upload(root, p); err == nil {
		t.Fatal("token reused")
	}
	if files, err := os.ReadDir("uploads"); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestUploadAbortAndConflict(t *testing.T) {
	t.Chdir(t.TempDir())
	root := workspace(t)
	dst := ""
	for _, action := range []string{"abort", "conflict", "oversized", "decode"} {
		p := params{Destination: &dst, Name: action, Data: "AQ=="}
		result, err := upload(root, p)
		if err != nil {
			t.Fatal(err)
		}
		p.Token, p.Offset, p.Final = result.(map[string]string)["token"], 1, true
		switch action {
		case "abort":
			p.Abort, p.Final, p.Data, p.Offset = true, false, "", 0
		case "conflict":
			if err := root.WriteFile(action, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
		case "oversized":
			p.Data = base64.StdEncoding.EncodeToString(make([]byte, uploadChunk+1))
		case "decode":
			p.Data = "!!!"
		}
		if _, err := upload(root, p); (err == nil) != p.Abort {
			t.Fatal(action, err)
		}
		if files, err := os.ReadDir("uploads"); err != nil || len(files) != 0 {
			t.Fatal(action, files, err)
		}
	}
	if data, err := root.ReadFile("conflict"); err != nil || string(data) != "original" {
		t.Fatal("overwrote competing file", err)
	}
	if files, err := os.ReadDir(root.Name()); err != nil || len(files) != 1 {
		t.Fatal("partial files", files, err)
	}
}

func TestUploadPaths(t *testing.T) {
	t.Chdir(t.TempDir())
	root := workspace(t)
	dst := ""
	p := params{Name: "empty", Destination: &dst, Final: true}
	if _, err := upload(root, p); err != nil {
		t.Fatal(err)
	}
	if info, err := root.Stat(p.Name); err != nil || info.Size() != 0 {
		t.Fatal(info, err)
	}
	if _, err := upload(root, p); !errors.Is(err, os.ErrExist) {
		t.Fatal("missing collision", err)
	}
	for _, p.Name = range []string{"", "../escape", "a/b", "/absolute", "NUL", "bad:name", ".."} {
		if _, err := upload(root, p); err == nil {
			t.Fatal("accepted name", p.Name)
		}
	}
	p.Name = "item"
	for _, dst = range []string{"../outside", "/", ".", "..", "empty"} {
		if _, err := upload(root, p); err == nil {
			t.Fatal("accepted destination", dst)
		}
	}
	dst = "link"
	if err := os.Symlink(t.TempDir(), filepath.Join(root.Name(), dst)); err != nil {
		t.Skip(err)
	}
	if _, err := upload(root, p); err == nil {
		t.Fatal("accepted linked destination")
	}
}

func TestUploadExpiry(t *testing.T) {
	t.Chdir(t.TempDir())
	root := workspace(t)
	dst := ""
	p := params{Destination: &dst, Name: "new", Data: "AQ=="}
	if _, err := upload(root, p); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir("uploads")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	old := filepath.Join("uploads", files[0].Name())
	past := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if _, err := upload(root, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired transfer not removed", err)
	}
}

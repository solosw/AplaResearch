package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"
)

const maxText = 512 << 10
const bom = "\xef\xbb\xbf"

var (
	errConflict = errors.New("文件已被修改或正在保存，请重新读取后再保存")
	errLarge    = errors.New("文本超过 512 KiB，无法完整处理")
	errBinary   = errors.New("只支持不含空字符的 UTF-8 文本文件")
)

type document struct {
	Text     string `json:"text"`
	Revision string `json:"revision"`
	bom      bool
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func load(dir *os.Root, name string, info os.FileInfo) ([]byte, error) {
	if !info.Mode().IsRegular() || !safeEntry(info) {
		return nil, errors.New("请选择普通文件")
	}
	f, err := dir.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, current) || !safeOpened(f, current) {
		return nil, errConflict
	}
	// Only classify a file as too large after verifying access and identity.
	if current.Size() > int64(maxText+len(bom)) {
		return nil, errLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxText+len(bom)+1)))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimPrefix(data, []byte(bom))) > maxText {
		return nil, errLarge
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errBinary
	}
	return data, nil
}

func readText(dir *os.Root, name string, info os.FileInfo) (document, error) {
	data, err := load(dir, name, info)
	if err != nil {
		return document{}, err
	}
	text := bytes.TrimPrefix(data, []byte(bom))
	return document{string(text), digest(data), len(text) != len(data)}, nil
}

func save(dir *os.Root, name string, info os.FileInfo, p params) (any, error) {
	if p.Text == nil || p.Revision == "" {
		return nil, errors.New("保存需要完整文本和原文件版本")
	}
	if len(*p.Text) > maxText {
		return nil, errLarge
	}
	data := []byte(*p.Text)
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errBinary
	}
	// Never save text that the same editor cannot retrieve in a full RPC reply.
	encoded, _ := json.Marshal(*p.Text)
	if len(encoded)+256 >= maxMessage {
		return nil, errors.New("文本编码后超过 1 MiB，无法完整读取，未保存")
	}
	old, err := readText(dir, name, info)
	if err != nil {
		return nil, err
	}
	if p.Revision != old.Revision {
		return nil, errConflict
	}
	if old.bom {
		data = append([]byte(bom), data...)
	}
	tmp := ".apla-" + rand.Text() + ".tmp"
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	staged, err := f.Stat()
	if err != nil {
		f.Close()
		dir.Remove(tmp)
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			dir.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}

	// The host spawns one process per call. Lock the original across the final
	// identity and digest check, so two saves cannot consume the same revision.
	original, err := dir.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, err
	}
	defer original.Close()
	if err := lockFile(original); err != nil {
		return nil, errConflict
	}
	latest, err := dir.Lstat(name)
	if err != nil || !os.SameFile(info, latest) || latest.Mode() != info.Mode() {
		return nil, errConflict
	}
	current, err := readText(dir, name, latest)
	if err != nil || current.Revision != p.Revision {
		return nil, errConflict
	}
	if tmpInfo, err := dir.Lstat(tmp); err != nil || !safeEntry(tmpInfo) || !os.SameFile(staged, tmpInfo) {
		return nil, errConflict
	}
	if err := dir.Rename(tmp, name); err != nil {
		return nil, err
	}
	committed = true
	return map[string]string{"revision": digest(data)}, nil
}

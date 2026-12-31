package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
)

const uploadChunk = 384 << 10

var errUpload = errors.New("上传参数或进度无效，请重新上传")

func upload(root *os.Root, p params) (any, error) {
	if p.Destination == nil || !validName(p.Name) || p.Offset < 0 || p.Token == "" && (p.Offset != 0 || p.Abort) {
		return nil, errUpload
	}
	rel := p.Name
	if *p.Destination != "" {
		rel = *p.Destination + "/" + p.Name
	}
	// Open the target through pinned directories on every request. Retain an
	// error until after locating the transfer so failed uploads can be cleaned.
	dir, name, targetErr := parentDir(root, rel, nil)
	if targetErr == nil {
		defer dir.Close()
		if _, err := dir.Lstat(name); err == nil {
			targetErr = os.ErrExist
		} else if !errors.Is(err, os.ErrNotExist) {
			targetErr = err
		}
	}
	data, decodeErr := base64.StdEncoding.DecodeString(p.Data)
	if decodeErr != nil || len(data) > uploadChunk || len(data) == 0 && !p.Final {
		targetErr = errUpload
	}
	first := p.Token == ""
	if first {
		if targetErr != nil {
			return nil, targetErr
		}
		if p.Final {
			return publishUpload(dir, name, rel, bytes.NewReader(data), int64(len(data)))
		}
		p.Token = digest([]byte(rand.Text()))
	} else if !validUploadID(p.Token) {
		return nil, errUpload
	}

	// The current directory is the plugin's private data directory, shared by
	// the RPC workers. Never take a staging path from the caller.
	private, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer private.Close()
	if err := private.Mkdir("uploads", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	stage, err := childDir(private, "uploads")
	if err != nil {
		return nil, err
	}
	defer stage.Close()
	if first {
		pruneUploads(stage)
	}
	id := digest([]byte(root.Name()+"\x00"+os.Getenv("APLA_OWNER")+"\x00"+rel+"\x00"+p.Token)) + ".part"
	f, info, err := lockUpload(stage, id, first)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		f.Close()
		if !keep {
			stage.Remove(id)
		}
	}()
	if p.Abort {
		return map[string]bool{"ok": true}, nil
	}
	if targetErr != nil {
		return nil, targetErr
	}
	if info.Size() != p.Offset {
		// A duplicate or out-of-order request must not invalidate a valid writer.
		keep = true
		return nil, errUpload
	}
	if _, err := f.WriteAt(data, p.Offset); err != nil {
		return nil, err
	}
	if !p.Final {
		keep = true
		return map[string]string{"token": p.Token}, nil
	}
	return publishUpload(dir, name, rel, f, p.Offset+int64(len(data)))
}

func validUploadID(id string) bool {
	if len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func lockUpload(stage *os.Root, id string, create bool) (*os.File, os.FileInfo, error) {
	flags := readFlags | os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	} else if info, err := stage.Lstat(id); err != nil || !info.Mode().IsRegular() || !safeEntry(info) {
		return nil, nil, errUpload
	}
	f, err := stage.OpenFile(id, flags, 0600)
	if err != nil {
		return nil, nil, err
	}
	if lockFile(f) == nil {
		info, err := f.Stat()
		current, statErr := stage.Lstat(id)
		if err == nil && statErr == nil && info.Mode().IsRegular() && safeOpened(f, info) && os.SameFile(info, current) {
			return f, info, nil
		}
	}
	f.Close()
	if create {
		stage.Remove(id)
	}
	return nil, nil, errUpload
}

// A lost connection may prevent the desktop from sending its abort request.
func pruneUploads(stage *os.Root) {
	entries, err := fs.ReadDir(stage.FS(), ".")
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".part"); !ok || !validUploadID(id) {
			continue
		}
		info, err := stage.Lstat(e.Name())
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if f, current, err := lockUpload(stage, e.Name(), false); err == nil {
			f.Close()
			if current.ModTime().Before(cutoff) {
				stage.Remove(e.Name())
			}
		}
	}
}

// A workspace can be on a different volume. Publish from a new file in the
// destination directory, without ever replacing an existing name.
func publishUpload(dir *os.Root, name, rel string, src io.Reader, size int64) (any, error) {
	tmp := ".apla-" + rand.Text() + ".tmp"
	out, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	info, err := out.Stat()
	if err == nil {
		_, err = io.CopyN(out, src, size)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if now, statErr := dir.Lstat(tmp); statErr != nil || !safeEntry(now) || !os.SameFile(info, now) {
		return nil, errUpload
	}
	if err == nil {
		var parent *os.File
		if parent, err = dir.Open("."); err == nil {
			err = renameExclusive(parent, tmp, parent, name)
			parent.Close()
		}
	}
	if err != nil {
		dir.Remove(tmp)
		return nil, err
	}
	return map[string]string{"path": rel}, nil
}

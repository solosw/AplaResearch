package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func unpackRuntime(ctx context.Context, parent *os.Root, stage, target string, src io.ReaderAt, size int64) error {
	archive, err := zip.NewReader(src, size)
	if err != nil {
		return err
	}
	if len(archive.File) > 20000 {
		return errors.New("浏览器压缩包文件过多")
	}
	dir, err := parent.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer dir.Close()
	prefix := "chrome-" + target + "/"
	links := make(map[string]string)
	remaining := uint64(2 << 30)
	for _, entry := range archive.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Name == prefix && entry.Mode().IsDir() {
			continue
		}
		name, ok := strings.CutPrefix(entry.Name, prefix)
		name = strings.TrimSuffix(name, "/")
		if !ok || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
			return fmt.Errorf("浏览器压缩包路径无效：%q", entry.Name)
		}
		local, err := filepath.Localize(name)
		if err != nil {
			return err
		}
		if entry.UncompressedSize64 > remaining {
			return errors.New("浏览器解压大小超限")
		}
		remaining -= entry.UncompressedSize64
		if entry.Mode().IsDir() {
			if err := dir.MkdirAll(local, 0700); err != nil {
				return err
			}
			continue
		}
		if err := dir.MkdirAll(filepath.Dir(local), 0700); err != nil {
			return err
		}
		if entry.Mode().Type() == os.ModeSymlink && strings.HasPrefix(target, "mac-") {
			link, err := runtimeLink(entry, local)
			if err != nil {
				return err
			}
			if _, exists := links[local]; exists {
				return errors.New("浏览器压缩包包含重复链接")
			}
			links[local] = link
		} else if !entry.Mode().IsRegular() {
			return errors.New("浏览器压缩包包含特殊文件")
		} else if err := writeRuntimeFile(ctx, dir, local, entry); err != nil {
			return err
		}
	}
	// Apple framework bundles use relative symlinks. Write them last, then
	// resolve each complete chain inside the same root before publication.
	for name, link := range links {
		if err := dir.Symlink(link, name); err != nil {
			return err
		}
	}
	for name := range links {
		if _, err := dir.Stat(name); err != nil {
			return fmt.Errorf("浏览器框架链接越界或无效：%w", err)
		}
	}
	return ctx.Err()
}

func runtimeLink(entry *zip.File, name string) (string, error) {
	if entry.UncompressedSize64 > 4096 {
		return "", errors.New("浏览器框架链接过长")
	}
	in, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil {
		return "", err
	}
	link := string(data)
	if link == "" || strings.HasPrefix(link, "/") || strings.ContainsAny(link, "\\:") || !filepath.IsLocal(filepath.Join(filepath.Dir(name), link)) {
		return "", errors.New("浏览器框架链接目标无效")
	}
	return link, nil
}

type runtimeReader struct {
	ctx context.Context
	io.Reader
}

func (r runtimeReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buf)
}

func writeRuntimeFile(ctx context.Context, dir *os.Root, name string, entry *zip.File) error {
	in, err := entry.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0600)
	if entry.Mode()&0111 != 0 {
		mode = 0700
	}
	out, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, runtimeReader{ctx, in})
	return errors.Join(err, out.Close())
}

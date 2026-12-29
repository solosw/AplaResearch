package main

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func packageServers() error {
	for _, goos := range systems {
		for _, arch := range architectures {
			t := target{goos, arch}
			name := "apla-core-" + goos + "-" + arch
			err := buildArchive("servers", name, t.exe("apla-core"), func(output string) error {
				return t.build("./cmd/apla-core", output, buildOptions{})
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Isolate targets so the two macOS bundles can both be named AplaResearch.app.
func buildArchive(group, name, entry string, build func(string) error) error {
	out := filepath.Join("dist", group)
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(out, ".build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := build(filepath.Join(dir, entry)); err != nil {
		return err
	}
	_, err = zipDir(dir, filepath.Join(out, name+".zip"))
	return err
}

func zipDir(dir, dest string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(dest), ".zip-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	hash := sha256.New()
	w := zip.NewWriter(io.MultiWriter(f, hash))
	// AddFS records the Unix mode of each executable in the ZIP header.
	if err := errors.Join(w.AddFS(os.DirFS(dir)), w.Close(), f.Close()); err != nil {
		return "", err
	}
	if err := os.Rename(f.Name(), dest); err != nil {
		return "", err
	}
	fmt.Println(dest)
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

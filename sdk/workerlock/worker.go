// Package workerlock shares installation locks between the core and detached workers.
package workerlock

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrRunning = errors.New("插件仍在运行，请等待调用完成或结束相关会话后重试")

// HoldWorker takes over a shared pin while the launching RPC still holds its own.
// Standalone runs outside the installed Data/<plugin> tree have no registry.
func HoldWorker(dataDir, pluginID string) (io.Closer, error) {
	dir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if !filepath.IsLocal(pluginID) || filepath.Base(pluginID) != pluginID || pluginID == "." {
		return nil, errors.New("invalid worker plugin ID")
	}
	if filepath.Base(dir) != pluginID || filepath.Base(filepath.Dir(dir)) != "Data" {
		return io.NopCloser(strings.NewReader("")), nil
	}
	config := filepath.Join(filepath.Dir(filepath.Dir(dir)), "Config")
	fi, err := os.Lstat(config)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, errors.New("invalid plugin configuration directory")
	}
	path := filepath.Join(config, ".run-"+pluginID)
	fi, err = os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("invalid worker lock")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := LockFile(f, false, true); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

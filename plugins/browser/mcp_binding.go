package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Only the path is stable. Each tab owns a slot lock and publishes its own
// short-lived capability in Data/browser/mcp-<workspace hash>-<slot>/mcp.json.
type mcpBinding string

type mcpRecord struct {
	connection
	Slot string
}

var errMCPBinding = errors.New("浏览器绑定无效或权限不安全")
var errMCPClosed = errors.New("浏览器标签未打开，请在该工作区打开对应的浏览器标签")

func mcpPrefix(workspace string) string {
	return fmt.Sprintf("mcp-%x-", sha256.Sum256([]byte(filepath.Clean(workspace))))
}

func (b mcpBinding) validate() error {
	path := string(b)
	if !filepath.IsAbs(path) || path != filepath.Clean(path) || filepath.Base(path) != "mcp.json" {
		return errMCPBinding
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	slot, ok := strings.CutPrefix(filepath.Base(filepath.Dir(path)), mcpPrefix(cwd))
	n, err := strconv.Atoi(slot)
	if !ok || err != nil || n < 1 || strconv.Itoa(n) != slot {
		return errors.New("请在绑定的工作区目录启动 MCP")
	}
	return nil
}

func openMCPDir(path string) (*os.Root, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errMCPBinding
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	if current, err := dir.Stat("."); err != nil || !os.SameFile(info, current) {
		dir.Close()
		return nil, errMCPBinding
	}
	return dir, nil
}

func openMCPFile(dir *os.Root, name string, flags int) (*os.File, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errMCPBinding
	}
	f, err := dir.OpenFile(name, flags, 0)
	if err != nil {
		return nil, err
	}
	if current, err := f.Stat(); err != nil || !os.SameFile(info, current) {
		f.Close()
		return nil, errMCPBinding
	}
	return f, nil
}

func registerMCP(workspace, endpoint string, slotID int) (string, func(), error) {
	if !filepath.IsAbs(workspace) {
		return "", nil, errMCPBinding
	}
	prefix := mcpPrefix(workspace)
	base, err := os.Getwd()
	if err != nil {
		return "", nil, err
	}
	slot := prefix + strconv.Itoa(slotID)
	path := filepath.Join(base, slot)
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", nil, err
	}
	dir, err := openMCPDir(path)
	if err != nil {
		return "", nil, err
	}
	lock, err := dir.OpenFile("slot.lock", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) || errors.Is(err, os.ErrNotExist) {
		lock, err = openMCPFile(dir, "slot.lock", os.O_RDWR)
	}
	if err != nil {
		dir.Close()
		return "", nil, err
	}
	locked, err := tryRuntimeLock(lock)
	if !locked {
		lock.Close()
		dir.Close()
		if err != nil {
			return "", nil, err
		}
		return "", nil, errors.New("浏览器 MCP 绑定正在使用中")
	}
	// Keep the empty lock file so competing workers always lock the same inode.
	cleanup := sync.OnceFunc(func() {
		dir.Remove("mcp.json")
		lock.Close()
		dir.Close()
	})
	record := mcpRecord{connection{Endpoint: endpoint, Workspace: workspace}, slot}
	if err := publishMCP(dir, record); err != nil {
		cleanup()
		return "", nil, err
	}
	return filepath.Join(path, "mcp.json"), cleanup, nil
}

func publishMCP(dir *os.Root, record mcpRecord) error {
	name := ".binding-" + rand.Text()
	f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(name)
	if err := json.NewEncoder(f).Encode(record); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return dir.Rename(name, "mcp.json")
}

func (b mcpBinding) resolve() (connection, error) {
	if err := b.validate(); err != nil {
		return connection{}, err
	}
	path := filepath.Dir(string(b))
	dir, err := openMCPDir(path)
	if err != nil {
		return connection{}, err
	}
	defer dir.Close()
	f, err := openMCPFile(dir, "mcp.json", os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return connection{}, errMCPClosed
	}
	if err != nil {
		return connection{}, errMCPBinding
	}
	defer f.Close()
	var record mcpRecord
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(data) > 8192 || json.Unmarshal(data, &record) != nil || record.Slot != filepath.Base(path) {
		return connection{}, errMCPBinding
	}
	if !filepath.IsAbs(record.Workspace) || !strings.HasPrefix(record.Slot, mcpPrefix(record.Workspace)) {
		return connection{}, errMCPBinding
	}
	// Verify the actual directory as well as the path used by the core.
	here, err := os.Stat(".")
	if err != nil {
		return connection{}, err
	}
	workspace, err := os.Stat(record.Workspace)
	if err != nil || !os.SameFile(here, workspace) {
		return connection{}, errMCPBinding
	}
	// A killed worker may leave a file behind, but loses its OS lock.
	lock, err := openMCPFile(dir, "slot.lock", os.O_RDWR)
	if err != nil {
		return connection{}, errMCPBinding
	}
	defer lock.Close()
	if idle, err := tryRuntimeLock(lock); err != nil || idle {
		return connection{}, errMCPClosed
	}
	// The slot may have closed and reopened while we read the old file.
	info, err := f.Stat()
	if err != nil {
		return connection{}, errMCPBinding
	}
	if current, err := dir.Lstat("mcp.json"); err != nil || !os.SameFile(info, current) {
		return connection{}, errMCPClosed
	}
	return record.connection, nil
}

func (b mcpBinding) call(a action) (result, error) {
	c, err := b.resolve()
	if err != nil {
		return result{}, err
	}
	return c.call(a)
}

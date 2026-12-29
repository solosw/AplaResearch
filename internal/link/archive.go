package link

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Only an explicit ready reply permits switching from control frames to
// ArchiveSize bytes of raw ZIP data on this dedicated stream.
const (
	ArchiveOp      = "archive.v1"
	MaxArchiveSize = 128 << 20
	ArchiveTimeout = 5 * time.Minute
)

func (req Request) ValidateArchive() error {
	if (req.Method == "sync" || req.Method == "dependency") && (req.ID == "" || req.ArchiveVersion == "") {
		return errors.New("同步及安装依赖必须指定插件 ID 和版本")
	}
	if req.Op != ArchiveOp || req.Path != "" || (req.Method != "install" && req.Method != "update" && req.Method != "sync" && req.Method != "dependency") {
		return errors.New("无效的 ZIP 安装或更新请求")
	}
	if req.ID == "" && (req.Method == "update" || req.ArchiveVersion != "") {
		return errors.New("更新或指定 ZIP 版本时必须提供插件 ID")
	}
	if req.ArchiveSize <= 0 || req.ArchiveSize > MaxArchiveSize {
		return fmt.Errorf("ZIP 文件不能为空或超过 %d MiB", MaxArchiveSize>>20)
	}
	return nil
}

// UpdateArchive uploads a desktop-local ZIP. The core never sees its path.
// ID and ArchiveVersion, when supplied, must match the manifest exactly.
func (c *Client) UpdateArchive(ctx context.Context, req Request, zipPath string) (*Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Path != "" || !filepath.IsAbs(zipPath) {
		return nil, errors.New("请单独指定桌面本机 ZIP 文件的绝对路径")
	}
	info, err := os.Stat(zipPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("ZIP 必须是普通文件")
	}
	header := Request{Version: Version, Op: ArchiveOp, Method: req.Op, ID: req.ID,
		ArchiveVersion: req.ArchiveVersion, ArchiveSize: info.Size(), Enabled: req.Op == "sync" && req.Enabled}
	if err := header.ValidateArchive(); err != nil {
		return nil, err
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || opened.Size() != info.Size() {
		return nil, errors.New("ZIP 文件已更改，请重新选择")
	}
	return c.uploadArchive(ctx, header, f)
}

// UpdateArchiveData sends the exact bytes verified against a local drop preview.
func (c *Client) UpdateArchiveData(ctx context.Context, req Request, data []byte) (*Snapshot, error) {
	header := Request{Version: Version, Op: ArchiveOp, Method: req.Op, ID: req.ID, ArchiveVersion: req.ArchiveVersion, ArchiveSize: int64(len(data))}
	if err := header.ValidateArchive(); err != nil {
		return nil, err
	}
	return c.uploadArchive(ctx, header, bytes.NewReader(data))
}

func (c *Client) uploadArchive(ctx context.Context, header Request, f io.Reader) (*Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, ArchiveTimeout)
	defer cancel()
	// Opening a yamux stream can itself block on the transport before we
	// have a stream deadline. Do not close other streams to interrupt it.
	var snap *Snapshot
	done := make(chan error, 1)
	go func() {
		var err error
		snap, err = c.sendArchive(ctx, header, f)
		done <- err
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-done:
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return snap, err
	}
}

func (c *Client) sendArchive(ctx context.Context, header Request, f io.Reader) (*Snapshot, error) {
	stream, err := c.session.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { stream.SetDeadline(time.Now()); stream.Close() })
	defer stop()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := Write(stream, header); err != nil {
		return nil, err
	}
	var ready Reply
	if err := Read(stream, &ready); err != nil {
		return nil, fmt.Errorf("内核未确认 ZIP 上传，请检查内核版本: %w", err)
	}
	if ready.Error != "" {
		return nil, errors.New(ready.Error)
	}
	if !ready.ArchiveReady || ready.Callback != nil || ready.Snapshot != nil {
		return nil, errors.New("内核不支持 ZIP 上传，请升级内核")
	}
	// A remote disk error can arrive before the write window reopens.
	sent := make(chan error, 1)
	go func() {
		_, err := io.CopyN(stream, f, header.ArchiveSize)
		if err != nil {
			stream.SetReadDeadline(time.Now())
		}
		sent <- err
	}()
	var reply Reply
	err = Read(stream, &reply)
	stream.SetWriteDeadline(time.Now())
	sendErr := <-sent
	if err == nil && reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	if sendErr != nil {
		return nil, fmt.Errorf("上传 ZIP 失败: %w", sendErr)
	}
	if err != nil {
		return nil, err
	}
	if reply.Snapshot == nil || reply.Callback != nil || reply.ArchiveReady {
		return nil, errors.New("内核未返回插件列表")
	}
	return reply.Snapshot, nil
}

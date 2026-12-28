package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"aplaresearch/internal/link"
)

func (srv *server) receiveArchive(ctx context.Context, stream net.Conn, req link.Request) error {
	if err := req.ValidateArchive(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, link.ArchiveTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	stream.SetDeadline(deadline)
	interrupt := context.AfterFunc(ctx, func() { stream.SetReadDeadline(time.Now()) })
	defer interrupt()
	if req.Method == "update" {
		if err := srv.checkUpdate(req.ID); err != nil {
			return err
		}
	}
	f, err := os.CreateTemp("", "apla-plugin-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := link.Write(stream, link.Reply{ArchiveReady: true}); err != nil {
		return err
	}
	if _, err := io.CopyN(f, stream, req.ArchiveSize); err != nil {
		return fmt.Errorf("接收 ZIP 失败: %w", err)
	}
	// Start the FIN watcher only after consuming the entire binary body.
	ctx, stop := watchStream(ctx, stream, nil)
	defer stop()
	return srv.store.PutArchive(ctx, req, f, srv.packageLock(ctx))
}

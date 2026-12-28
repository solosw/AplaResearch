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
	lock := func(id string) (func(), error) {
		unlock, err := srv.packageLock(ctx, id)
		if err != nil {
			return nil, err
		}
		// Retire only this connection's unused RPC processes. Workers and
		// pages hold separate run locks that the store checks before replacement.
		idle := srv.retire(func(r *resident) bool { return r.info.Plugin == id && r.users == 0 })
		if len(idle) == 0 {
			return unlock, nil
		}
		// Monitors need the mutex to exit. Recheck calls after reacquiring it.
		unlock()
		closeResidents(idle)
		return srv.packageLock(ctx, id)
	}
	if req.Method == "update" {
		unlock, err := lock(req.ID)
		if err != nil {
			return err
		}
		err = srv.store.CheckUpdate(req.ID)
		unlock()
		if err != nil {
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
	return srv.store.PutArchive(ctx, req, f, lock)
}

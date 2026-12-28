// Package transport connects the desktop to one local or SSH-hosted core.
package transport

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Start launches the local sibling apla-core. Remote callers must use StartSSH.
func Start(ctx context.Context, sshTarget string) (io.ReadWriteCloser, error) {
	if sshTarget != "" {
		return nil, errors.New("remote targets require StartSSH")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	name := "apla-core"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return start(ctx, filepath.Join(filepath.Dir(exe), name))
}

type stream struct {
	in     io.WriteCloser
	out    *os.File
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
}

func start(parent context.Context, name string, args ...string) (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = os.Stderr
	// Wait must not close our read end before the last bytes have been read.
	out, childOut, err := os.Pipe()
	if err != nil {
		cancel()
		return nil, err
	}
	defer childOut.Close()
	cmd.Stdout = childOut
	in, err := cmd.StdinPipe()
	if err != nil {
		out.Close()
		cancel()
		return nil, err
	}
	s := &stream{in: in, out: out, cancel: cancel, done: make(chan struct{})}
	// Give the core a chance to handle EOF before enforcing shutdown.
	cmd.Cancel = s.Close
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Start(); err != nil {
		s.Close()
		return nil, err
	}
	go func() {
		_ = cmd.Wait()
		cancel()
		close(s.done)
	}()
	return s, nil
}

func (s *stream) Read(p []byte) (int, error) {
	n, err := s.out.Read(p)
	if err == io.EOF {
		s.Close()
	}
	return n, err
}
func (s *stream) Write(p []byte) (int, error) { return s.in.Write(p) }

// Close interrupts pending I/O without waiting for the child to exit.
func (s *stream) Close() error {
	s.once.Do(func() { s.cancel(); s.in.Close(); s.out.Close() })
	return nil
}

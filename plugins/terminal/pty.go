package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Wait and Close are separate so callers can drain output after the shell exits.
type shell struct {
	name    string
	process *os.Process
	input   *os.File
	output  *os.File
	wait    func() error
	resize  func(cols, rows int) error
	release func() error

	mu       sync.Mutex // serialize resize and release, never held during I/O or Wait
	closed   bool
	closeErr error
}

func checkShellSize(cols, rows int) error {
	// ConPTY uses signed 16-bit coordinates.
	if cols < 1 || rows < 1 || cols > 32767 || rows > 32767 {
		return errors.New("终端行列数必须在 1 到 32767 之间")
	}
	return nil
}

func startShell(workspace string, cols, rows int) (*shell, error) {
	if !filepath.IsAbs(workspace) {
		return nil, errors.New("终端需要工作区绝对路径")
	}
	if err := checkShellSize(cols, rows); err != nil {
		return nil, err
	}
	s, err := openShell(workspace, cols, rows)
	if err != nil {
		return nil, err
	}
	s.wait = sync.OnceValue(s.wait)
	return s, nil
}

func (s *shell) Name() string { return s.name }
func (s *shell) Wait() error  { return s.wait() }

func (s *shell) Write(p []byte) (int, error) { return s.input.Write(p) }

func (s *shell) Resize(cols, rows int) error {
	if err := checkShellSize(cols, rows); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return os.ErrClosed
	}
	return s.resize(cols, rows)
}

func (s *shell) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		err := s.process.Kill()
		if errors.Is(err, os.ErrProcessDone) {
			err = nil
		}
		s.closeErr = errors.Join(err, s.release())
	}
	return s.closeErr
}

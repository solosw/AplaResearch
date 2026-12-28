//go:build darwin || linux

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func shellExecutable() string {
	path := "/bin/bash"
	if runtime.GOOS == "darwin" {
		path = "/bin/zsh"
	}
	if err := unix.Access(path, unix.X_OK); err != nil {
		return "/bin/sh"
	}
	return path
}

func shellCommand(workspace string) (*exec.Cmd, error) {
	u, err := user.Current()
	if err != nil {
		return nil, err
	}
	path, lang := shellExecutable(), "C.UTF-8"
	if runtime.GOOS == "darwin" {
		lang = "en_US.UTF-8"
	}
	cmd := exec.Command(path, "-i")
	cmd.Dir = workspace
	cmd.Env = []string{
		"HOME=" + u.HomeDir, "USER=" + u.Username, "LOGNAME=" + u.Username,
		"SHELL=" + path, "PWD=" + workspace, "LANG=" + lang,
		"PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/local/sbin:/usr/sbin:/sbin",
		"TERM=xterm-256color", "COLORTERM=truecolor",
	}
	return cmd, nil
}

// Register a nonblocking descriptor with Go's poller. Closing a blocking
// master alone cannot interrupt a read while a descendant holds the slave.
func pollableMaster(master *os.File) (*os.File, error) {
	defer master.Close()
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return nil, err
	}
	file := os.NewFile(uintptr(fd), master.Name())
	if err := file.SetDeadline(time.Time{}); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func openShell(workspace string, cols, rows int) (*shell, error) {
	cmd, err := shellCommand(workspace)
	if err != nil {
		return nil, err
	}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	file, err := pollableMaster(master)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	return &shell{
		name: filepath.Base(cmd.Path), process: cmd.Process, wait: cmd.Wait,
		input: file, output: file, release: file.Close,
		resize: func(cols, rows int) error {
			// Avoid File.Fd, which may switch the master back to blocking I/O.
			raw, err := file.SyscallConn()
			if err != nil {
				return err
			}
			var resizeErr error
			if err := raw.Control(func(fd uintptr) {
				resizeErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
			}); err != nil {
				return err
			}
			return resizeErr
		},
	}, nil
}

func (s *shell) Read(p []byte) (int, error) {
	n, err := s.output.Read(p)
	// Linux reports EIO when the last slave closes.
	if errors.Is(err, unix.EIO) {
		err = io.EOF
	}
	return n, err
}

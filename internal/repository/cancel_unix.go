//go:build !windows

package repository

import (
	"os/exec"
	"syscall"
)

// Cancel the HTTPS transport and index-pack along with their parent Git process.
func configureCancellation(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

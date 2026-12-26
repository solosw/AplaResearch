package repository

import "os/exec"

// CommandContext terminates the Git process directly on Windows.
func configureCancellation(cmd *exec.Cmd) {}

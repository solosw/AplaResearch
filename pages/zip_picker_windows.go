package pages

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

func init() {
	nativeZIP = func(ctx context.Context) (string, error) {
		dir, err := windows.GetSystemDirectory()
		if err != nil {
			return "", err
		}
		const script = `$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$dialog = [System.Windows.Forms.OpenFileDialog]::new()
$dialog.Filter = 'ZIP (*.zip)|*.zip'
if ($dialog.ShowDialog() -eq 'OK') { [Console]::Write($dialog.FileName) }`
		exe := filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe")
		cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, err := cmd.Output()
		return string(out), err
	}
}

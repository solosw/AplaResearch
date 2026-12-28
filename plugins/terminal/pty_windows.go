package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Rebuild the user's environment from their token. The plugin process only
// receives workspace and control metadata. Inheriting it would lose PATH,
// SystemRoot, USERPROFILE, TEMP and the user's configured tools.
func shellEnvironment() ([]uint16, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token); err != nil {
		return nil, err
	}
	defer token.Close()
	env, err := token.Environ(false)
	if err != nil {
		return nil, err
	}
	var block []uint16
	for _, entry := range env {
		v, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		block = append(block, v...)
	}
	if len(block) == 0 {
		return nil, errors.New("无法获取 Windows 用户环境")
	}
	return append(block, 0), nil
}

func shellExecutable() string { return "cmd.exe" }

func launchConsole(console windows.Handle, workspace string) (*os.Process, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(system, shellExecutable())
	exe, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(windows.EscapeArg(path) + " /D")
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(workspace)
	if err != nil {
		return nil, err
	}
	env, err := shellEnvironment()
	if err != nil {
		return nil, err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE expects the opaque HPCON itself,
	// unlike attributes which take the address of a handle.
	hpc := *(*unsafe.Pointer)(unsafe.Pointer(&console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, hpc, unsafe.Sizeof(console)); err != nil {
		return nil, err
	}
	var start windows.StartupInfoEx
	start.Cb = uint32(unsafe.Sizeof(start))
	start.ProcThreadAttributeList = attrs.List()
	var info windows.ProcessInformation
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT
	if err := windows.CreateProcess(exe, line, nil, nil, false, flags, &env[0], dir, &start.StartupInfo, &info); err != nil {
		return nil, err
	}
	windows.CloseHandle(info.Thread)
	defer windows.CloseHandle(info.Process)
	proc, err := os.FindProcess(int(info.ProcessId))
	if err != nil {
		windows.TerminateProcess(info.Process, 1)
	}
	return proc, err
}

func openShell(workspace string, cols, rows int) (*shell, error) {
	if err := windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find(); err != nil {
		return nil, fmt.Errorf("终端需要 Windows 10 1809 或更高版本的 ConPTY 支持: %w", err)
	}
	in, input, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	output, out, err := os.Pipe()
	if err != nil {
		in.Close()
		input.Close()
		return nil, err
	}
	var console windows.Handle
	size := windows.Coord{X: int16(cols), Y: int16(rows)}
	err = windows.CreatePseudoConsole(size, windows.Handle(in.Fd()), windows.Handle(out.Fd()), 0, &console)
	in.Close()
	out.Close()
	if err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	// Older Windows builds flush the console synchronously during shutdown.
	// Close the client pipes concurrently so a full output pipe, a blocked
	// writer or a reader waiting for EOF cannot hold up the other endpoints.
	release := func() error {
		done := make(chan error, 2)
		go func() { done <- output.Close() }()
		go func() { done <- input.Close() }()
		windows.ClosePseudoConsole(console)
		return errors.Join(<-done, <-done)
	}
	proc, err := launchConsole(console, workspace)
	if err != nil {
		release()
		return nil, err
	}
	return &shell{
		name: shellExecutable(), process: proc, input: input, output: output, release: release,
		wait: func() error {
			state, err := proc.Wait()
			if err == nil && !state.Success() {
				return &exec.ExitError{ProcessState: state}
			}
			return err
		},
		resize: func(cols, rows int) error {
			return windows.ResizePseudoConsole(console, windows.Coord{X: int16(cols), Y: int16(rows)})
		},
	}, nil
}

func (s *shell) Read(p []byte) (int, error) { return s.output.Read(p) }

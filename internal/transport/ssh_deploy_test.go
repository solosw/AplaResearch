package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestBundledCoreDir(t *testing.T) {
	for exe, want := range map[string]string{
		"dist/aplaresearch":                                 "dist/cores",
		"dist/aplaresearch.exe":                             "dist/cores",
		"dist/AplaResearch.app/Contents/MacOS/AplaResearch": "dist/AplaResearch.app/Contents/Resources/cores",
	} {
		if got := bundledCoreDir(filepath.FromSlash(exe)); got != filepath.FromSlash(want) {
			t.Errorf("bundle %q: %q", exe, got)
		}
	}
}

// Only run the commands received over the private loopback connection, using
// an isolated home and a small Linux command environment for macOS builders.
func linuxShell(t *testing.T, arch string) (string, sshExec) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "测试 home ' $(exit 1)")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	tools := t.TempDir()
	script(t, tools, "uname", `case "$1" in -s) echo Linux ;; -m) echo `+arch+` ;; *) exit 1 ;; esac`)
	if runtime.GOOS == "darwin" {
		script(t, tools, "sha256sum", "exec /usr/bin/shasum -a 256")
		script(t, tools, "stat", `case "$2" in
        %u:%a) exec /usr/bin/stat -f %u:%Lp "$3" ;;
        %u:%h) exec /usr/bin/stat -f %u:%l "$3" ;;
        %a) exec /usr/bin/stat -f %Lp "$3" ;;
        *) exit 1 ;; esac`)
		script(t, tools, "mv", `[ "$1" = -fT ] && [ ! -d "$3" ] && exec /bin/mv -f "$2" "$3"`)
	}
	return home, func(ch ssh.Channel, req *ssh.Request, command string) {
		req.Reply(true, nil)
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", command)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + home, "PATH=" + tools + ":/usr/bin:/bin"}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
		err := cmd.Run()
		if err != nil && cmd.ProcessState == nil {
			t.Error(err)
			return
		}
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(cmd.ProcessState.ExitCode())}))
	}
}

func TestSSHUnsafeHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(filepath.Join(dir, "home"), alias); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{"", "home", alias, dir + "/home/../home"} {
		cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", checkScript+strings.Repeat("a", 64))
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		if err := cmd.Run(); err == nil {
			t.Fatalf("accepted unsafe HOME %q", home)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "home")); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected write: %v %v", entries, err)
	}
}

func TestSSHDeploymentResponses(t *testing.T) {
	for _, tc := range []struct{ name, platform, check, want string }{
		{"non-linux", "Darwin arm64\n", "", "Linux"},
		{"unsupported", "Linux riscv64\n", "", "架构"},
		{"extra-output", "Linux x86_64\nsensitive", "", "架构"},
		{"missing-core", "Linux arm64\n", "", "apla-core-linux-arm64"},
		{"bad-check", "Linux amd64\n", "ready\nsensitive", "校验响应"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := deploymentFixture(t, func(ch ssh.Channel, req *ssh.Request, cmd string) {
				req.Reply(true, nil)
				io.WriteString(ch.Stderr(), "sensitive")
				switch {
				case cmd == probeScript:
					io.WriteString(ch, tc.platform)
				case strings.HasPrefix(cmd, checkScript) && tc.check != "":
					io.WriteString(ch, tc.check)
				default:
					t.Error("unexpected deployment stage")
				}
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			})
			stream, err := StartSSH(t.Context(), cfg)
			if err == nil {
				stream.Close()
				t.Fatal("invalid response accepted")
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), cfg.CoreDir) {
				t.Fatal(err)
			}
		})
	}
}

func TestSSHDeployAndReuse(t *testing.T) {
	for arch, name := range map[string]string{"x86_64": "apla-core-linux-amd64", "aarch64": "apla-core-linux-arm64"} {
		t.Run(arch, func(t *testing.T) {
			home, run := linuxShell(t, arch)
			bin := filepath.Join(home, "AplaResearch", "bin")
			payload := []byte("#!/bin/sh\nexec /bin/cat\n#" + strings.Repeat("x", 3<<20) + "\n")
			target := filepath.Join(bin, fmt.Sprintf("apla-core-%x", sha256.Sum256(payload)))
			var previous os.FileInfo
			for _, phase := range []string{"first", "reuse", "repair"} {
				cfg := deploymentFixture(t, run)
				if err := os.WriteFile(filepath.Join(cfg.CoreDir, name), payload, 0600); err != nil {
					t.Fatal(err)
				}
				if phase == "repair" {
					if err := os.WriteFile(target, []byte("bad"), 0700); err != nil {
						t.Fatal(err)
					}
				}
				var progress []string
				cfg.Progress = func(msg string) { progress = append(progress, msg) }
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				stream, err := StartSSH(ctx, cfg)
				if err != nil {
					t.Fatal(phase, err)
				}
				defer stream.Close()
				if _, err = stream.Write([]byte("ok")); err != nil {
					t.Fatal(err)
				}
				var b [2]byte
				if _, err = io.ReadFull(stream, b[:]); err != nil || string(b[:]) != "ok" {
					t.Fatalf("%s: %q %v", phase, b, err)
				}
				stream.Close()
				info, err := os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, payload) || info.Mode().Perm() != 0700 {
					t.Fatalf("bad publication %s: %v %v", phase, info.Mode(), err)
				}
				if phase == "reuse" && !os.SameFile(previous, info) {
					t.Fatal("replaced a valid core")
				}
				previous = info
				stages := strings.Join(progress, " ")
				if strings.Contains(stages, "上传") != (phase != "reuse") || !strings.Contains(stages, "检测") || !strings.Contains(stages, "校验") || !strings.Contains(stages, "启动") {
					t.Fatalf("%s progress %v", phase, progress)
				}
			}
		})
	}
}

func TestSSHDeploymentFailure(t *testing.T) {
	for _, phase := range []string{"checksum", "disconnect", "root-link", "bin-link", "file-link", "writable"} {
		t.Run(phase, func(t *testing.T) {
			home, run := linuxShell(t, "x86_64")
			root := filepath.Join(home, "AplaResearch")
			bin := filepath.Join(root, "bin")
			outside := t.TempDir()
			if err := os.MkdirAll(bin, 0700); err != nil {
				t.Fatal(err)
			}
			old := script(t, bin, "apla-core-old", "exit 0")
			expected, err := os.ReadFile(old)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			finished := make(chan struct{})
			cfg := deploymentFixture(t, func(ch ssh.Channel, req *ssh.Request, command string) {
				if phase == "disconnect" && strings.HasPrefix(command, uploadScript) {
					defer close(finished)
					// Let the receiver see an EOF in the middle of the file.
					ch = &interruptedUpload{Channel: ch, cancel: cancel}
				}
				run(ch, req, command)
			})
			path := filepath.Join(cfg.CoreDir, "apla-core-linux-amd64")
			data := bytes.Repeat([]byte("x"), 4<<20)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			switch phase {
			case "checksum":
				cfg.Progress = func(stage string) {
					if strings.Contains(stage, "上传") {
						if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
			case "root-link", "bin-link":
				dir := bin
				if phase == "root-link" {
					dir = root
				}
				if err := os.Rename(dir, dir+".saved"); err != nil {
					t.Fatal(err)
				}
				old = filepath.Join(strings.Replace(bin, dir, dir+".saved", 1), filepath.Base(old))
				if err := os.Symlink(outside, dir); err != nil {
					t.Fatal(err)
				}
			case "file-link":
				target := filepath.Join(bin, fmt.Sprintf("apla-core-%x", sha256.Sum256(data)))
				if err := os.Symlink(old, target); err != nil {
					t.Fatal(err)
				}
			case "writable":
				if err := os.Chmod(bin, 0777); err != nil {
					t.Fatal(err)
				}
			}
			stream, err := StartSSH(ctx, cfg)
			if err == nil {
				stream.Close()
				t.Fatal("unsafe deployment accepted")
			}
			if phase == "disconnect" {
				waitDone(t, finished)
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			} else if strings.Contains(err.Error(), home) || !strings.Contains(err.Error(), "校验") {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(old); err != nil || !bytes.Equal(got, expected) {
				t.Fatal("previous version changed", err)
			}
			if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
				t.Fatal("wrote outside home", err)
			}
			if phase == "disconnect" || phase == "checksum" {
				if files, err := os.ReadDir(bin); err != nil || len(files) != 1 {
					t.Fatalf("unexpected files after failure: %v %v", files, err)
				}
			}
		})
	}
}

type interruptedUpload struct {
	ssh.Channel
	cancel context.CancelFunc
}

func (c *interruptedUpload) Read(p []byte) (int, error) {
	n, _ := c.Channel.Read(p)
	c.cancel()
	return n, io.EOF
}

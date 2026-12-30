// Package backend adapts GitForge's Go git layer to AplaResearch.
package backend

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// AplaResearch starts plugins with an empty environment. Never resolve Git
// from the worktree, or inherit GIT_DIR, credential variables or APLA_OWNER.
func gitBin() (string, string) {
	dirs := []string{"/usr/bin", "/bin", "/opt/homebrew/bin", "/usr/local/bin"}
	if runtime.GOOS == "windows" {
		dirs = []string{`C:\Program Files\Git\cmd`, `C:\Program Files (x86)\Git\cmd`, `C:\Windows\System32`}
	}
	for _, dir := range dirs {
		if exe, err := exec.LookPath(filepath.Join(dir, "git")); err == nil {
			return exe, strings.Join(dirs, string(os.PathListSeparator))
		}
	}
	return "", ""
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	exe, path := gitBin()
	base := []string{"--no-pager", "--literal-pathspecs", "-c", "core.quotepath=false", "-c", "color.ui=false", "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false", "-c", "diff.ignoreSubmodules=all", "-c", "log.showSignature=false", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	if dir != "" {
		base = append(base, "--git-dir="+filepath.Join(dir, ".git"), "--work-tree="+dir)
	}
	if len(args) > 0 {
		switch args[0] {
		case "status":
			base = append(base, "--no-optional-locks")
		case "blame":
			args = append([]string{"blame", "--no-textconv"}, args[1:]...)
		case "diff", "diff-tree", "show", "log":
			args = append([]string{args[0], "--no-ext-diff", "--no-textconv"}, args[1:]...)
		}
	}
	cmd := exec.CommandContext(ctx, exe, append(base, args...)...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Env = []string{"PATH=" + path, "LC_ALL=C", "GIT_PAGER=cat", "GIT_EDITOR=:", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "GIT_ALLOW_PROTOCOL=https:ssh:file"}
	if u, err := user.Current(); err == nil {
		cmd.Env = append(cmd.Env, "HOME="+u.HomeDir, "USERPROFILE="+u.HomeDir)
	}
	return cmd
}

// Gate reads before the first status or diff, including included local config.
func checkConfig(ctx context.Context, path string) error {
	res, err := RunGit(ctx, path, "config", "--local", "--includes", "--name-only", "--null", "--list")
	if err != nil || !res.Ok() {
		return errors.New("无法读取 Git 配置，请检查主机上的 Git 和目录权限")
	}
	for k := range strings.SplitSeq(res.Stdout, "\x00") {
		if strings.HasPrefix(k, "filter.") && (strings.HasSuffix(k, ".clean") || strings.HasSuffix(k, ".process") || strings.HasSuffix(k, ".smudge")) {
			return errors.New("当前 Git 配置有外部过滤器，不能安全读取工作区")
		}
	}
	return nil
}

// Keep draining both pipes even after the capture limit to avoid deadlocks.
type output struct {
	strings.Builder
	overflow bool
}

func (b *output) Write(data []byte) (int, error) {
	n := min(len(data), maxActionOutput-b.Len())
	b.Builder.Write(data[:n])
	b.overflow = b.overflow || n < len(data)
	return len(data), nil
}

type GitResult struct {
	Stdout, Stderr string
	Exit           int
	Spawned        bool
}

func (r GitResult) Ok() bool { return r.Spawned && r.Exit == 0 }
func RunGit(ctx context.Context, dir string, args ...string) (GitResult, error) {
	return runGitInput(ctx, dir, "", args...)
}

func readGitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := gitCommand(ctx, dir, args...)
	if dir != "" {
		cmd.Args = append([]string{cmd.Path, "-c", "core.hooksPath=" + os.DevNull}, cmd.Args[1:]...)
	}
	return cmd
}

func runGitInput(ctx context.Context, dir, input string, args ...string) (GitResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := readGitCommand(ctx, dir, args...)
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr output
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if stdout.overflow || stderr.overflow {
		return GitResult{Stderr: "Git 输出超过 8 MiB"}, errors.New("Git 输出过大")
	}
	res := GitResult{Stdout: stdout.String(), Stderr: stderr.String(), Spawned: true}
	if exit, ok := err.(*exec.ExitError); ok {
		res.Exit = exit.ExitCode()
		return res, nil
	}
	if err != nil {
		return GitResult{Stderr: err.Error()}, err
	}
	return res, nil
}
func gitText(ctx context.Context, dir string, args ...string) (bool, string, string, error) {
	res, err := RunGit(ctx, dir, args...)
	return res.Ok(), res.Stdout, res.Stderr, err
}
func gitVersion(ctx context.Context) string {
	res, _ := RunGit(ctx, "", "--version")
	return strings.TrimSpace(res.Stdout)
}

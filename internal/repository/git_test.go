//go:build unix

package repository

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const source = "https://example.invalid/group/plugin"

// As a local Git stand-in, this test executable only permits file transport.
// Production still has to validate the original URL and isolate every command.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) != "git" {
		os.Exit(m.Run())
	}
	base := filepath.Dir(os.Args[0])
	args := os.Args[1:]
	if os.Getenv("GIT_CONFIG_NOSYSTEM") != "1" || os.Getenv("GIT_CONFIG_GLOBAL") != os.DevNull ||
		os.Getenv("GIT_ALLOW_PROTOCOL") != "https" || os.Getenv("GIT_TERMINAL_PROMPT") != "0" ||
		os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_ASKPASS") != "" || os.Getenv("HTTPS_PROXY") != "" ||
		os.Getenv("GIT_CONFIG_COUNT") != "" || os.Getenv("HOME") == base {
		os.Exit(2)
	}
	for _, arg := range []string{"core.hooksPath=" + os.DevNull, "credential.helper=", "http.followRedirects=false"} {
		if !slices.Contains(args, arg) {
			os.Exit(3)
		}
	}
	if slices.Contains(args, "clone") {
		for _, arg := range []string{"--depth=1", "--single-branch", "--no-tags", "--bare", "--no-recurse-submodules", "--template="} {
			if !slices.Contains(args, arg) {
				os.Exit(4)
			}
		}
		i := slices.Index(args, "--") + 1
		switch args[i] {
		case source, source + ".git":
			args[i] = (&url.URL{Scheme: "file", Path: filepath.Join(base, "fixture")}).String()
		case source + "/secret":
			fmt.Fprintln(os.Stderr, args[i])
			os.Exit(5)
		case source + "/cancel":
			if os.WriteFile(filepath.Join(base, "started"), nil, 0600) != nil {
				os.Exit(6)
			}
			time.Sleep(time.Minute)
			os.Exit(7)
		default:
			os.Exit(8)
		}
	}
	real, err := os.Readlink(filepath.Join(base, "real"))
	if err != nil || os.Setenv("GIT_ALLOW_PROTOCOL", "file") != nil {
		os.Exit(9)
	}
	if err := syscall.Exec(real, append([]string{real}, args...), os.Environ()); err != nil {
		os.Exit(10)
	}
}

func fixture(t *testing.T) (string, func(...string) string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("requires Git")
	}
	base := t.TempDir()
	tmp := t.TempDir()
	repo := filepath.Join(base, "fixture")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"git": bin, "real": git} {
		if err := os.Symlink(path, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, append([]string{"-c", "user.name=fixture", "-c", "user.email=test@example.invalid", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = repo
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1", "HOME=" + base, "GIT_ALLOW_PROTOCOL=file", "GIT_CEILING_DIRECTORIES=" + base}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "--template=", "-b", "release")
	run("commit", "--allow-empty", "-m", "initial")
	t.Setenv("TMPDIR", tmp)
	t.Setenv("PATH", base)
	t.Setenv("HOME", base)
	t.Setenv("GIT_DIR", repo)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_ASKPASS", "unexpected")
	t.Setenv("HTTPS_PROXY", "unexpected")
	t.Cleanup(func() {
		if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
			t.Errorf("temporary files left behind: %v, %v", entries, err)
		}
	})
	return repo, run
}

func TestFetch(t *testing.T) {
	repo, git := fixture(t)
	if err := os.Mkdir(filepath.Join(repo, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"plugin.json":    `{"id":"demo","name":"demo","entry":"bin/tool"}`,
		"bin/tool":       "\x00\xffprebuilt\r\n",
		".gitattributes": "bin/tool ident export-ignore\nasset* text eol=crlf\n",
		"asset name":     "original\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("update-index", "--chmod=+x", "bin/tool")
	git("commit", "-m", "release")
	for _, address := range []string{source, source + ".git"} {
		dir, cleanup, err := Fetch(t.Context(), address)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		if !filepath.IsAbs(dir) {
			t.Fatal(dir)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("exported .git: %v", err)
		}
		for name, want := range files {
			path := filepath.Join(dir, name)
			got, err := os.ReadFile(path)
			if err != nil || string(got) != want {
				t.Fatalf("%s: got %q, %v", name, got, err)
			}
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || info.Mode()&0222 != 0 || (info.Mode()&0111 != 0) != (name == "bin/tool") {
				t.Fatalf("%s: %v, %v", name, info, err)
			}
		}
		cleanup()
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func TestFetchRejectsLinks(t *testing.T) {
	for _, kind := range []string{"symlink", "gitlink"} {
		t.Run(kind, func(t *testing.T) {
			repo, git := fixture(t)
			if kind == "symlink" {
				if err := os.Symlink("../escape", filepath.Join(repo, "link")); err != nil {
					t.Fatal(err)
				}
				git("add", "link")
			} else {
				git("update-index", "--add", "--cacheinfo", "160000,"+git("rev-parse", "HEAD")+",link")
			}
			git("commit", "-m", kind)
			dir, cleanup, err := Fetch(t.Context(), source)
			if !errors.Is(err, errTree) || dir != "" || cleanup != nil {
				t.Fatalf("dir=%q err=%v", dir, err)
			}
		})
	}
}

func TestFailure(t *testing.T) {
	fixture(t)
	dir, cleanup, err := Fetch(t.Context(), source+"/secret")
	if err == nil || dir != "" || cleanup != nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("dir=%q err=%v", dir, err)
	}
}

func TestCancelDuringClone(t *testing.T) {
	repo, _ := fixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := Fetch(ctx, source+"/cancel")
		done <- err
	}()
	for {
		select {
		case err := <-done:
			t.Fatalf("clone stopped before cancellation: %v", err)
		case <-time.After(10 * time.Millisecond):
			if _, err := os.Stat(filepath.Join(filepath.Dir(repo), "started")); err == nil {
				cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				return
			}
		}
	}
}

// Package repository exports prebuilt plugin packages from public HTTPS Git repositories.
package repository

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var hostLabel = regexp.MustCompile("^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$")

var errInvalidURL = errors.New("请输入不含凭证、查询或片段的 HTTPS Git 仓库地址")

// ValidateURL checks the HTTPS clone URL without contacting the host or echoing the input.
func ValidateURL(source string) error {
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" ||
		strings.ContainsAny(source, "?#\\<>\"{}|^`") || strings.IndexFunc(source, unicode.IsSpace) >= 0 ||
		strings.Contains(u.Path, "\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return errInvalidURL
	}
	path := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
	if path == "." || !fs.ValidPath(path) || strings.HasSuffix(u.Host, ":") {
		return errInvalidURL
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errInvalidURL
		}
	}
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return errInvalidURL
		}
		return nil
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if len(host) > 253 {
		return errInvalidURL
	}
	for label := range strings.SplitSeq(host, ".") {
		if !hostLabel.MatchString(label) {
			return errInvalidURL
		}
	}
	return nil
}

// Fetch exports the default branch without checking it out or running filters.
// The caller must defer cleanup on success. The store still validates the package.
func Fetch(ctx context.Context, source string) (dir string, cleanup func(), err error) {
	if err := ValidateURL(source); err != nil {
		return "", nil, err
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	git, err := exec.LookPath("git")
	if err != nil {
		return "", nil, errors.New("内核主机未找到 Git")
	}
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", nil, err
	}
	work, err := os.MkdirTemp(tmp, "apla-repository-*")
	if err != nil {
		return "", nil, err
	}
	remove := func() { os.RemoveAll(work) }
	defer func() {
		if err != nil {
			remove()
		}
	}()

	r := repository{git: git, work: work}
	// Normalize the scheme for Git's case-sensitive protocol allowlist.
	source = "https" + source[len("https"):]
	err = r.run(ctx, nil, nil, "clone", "--bare", "--no-checkout", "--template=", "--no-local",
		"--depth=1", "--single-branch", "--no-tags", "--no-recurse-submodules", "--", source, "repo.git")
	if err != nil {
		return "", nil, err
	}
	dir = filepath.Join(work, "package")
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", nil, err
	}
	if err = r.export(ctx, dir); err != nil {
		return "", nil, err
	}
	return dir, remove, nil
}

type repository struct {
	git, work string
}

func (r repository) run(ctx context.Context, input io.Reader, read func(*bufio.Reader) error, args ...string) error {
	commandCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	options := []string{
		"-c", "core.hooksPath=" + os.DevNull, "-c", "credential.helper=", "-c", "credential.interactive=false",
		"-c", "http.followRedirects=false", "-c", "http.emptyAuth=false", "-c", "fetch.fsckObjects=true",
	}
	cmd := exec.CommandContext(commandCtx, r.git, append(options, args...)...)
	cmd.Dir = r.work
	cmd.Env = []string{
		"HOME=" + r.work, "XDG_CONFIG_HOME=" + r.work, "TMPDIR=" + r.work,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1",
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(r.work), "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0",
	}
	configureCancellation(cmd)
	cmd.Stdin = input
	// Git diagnostics can include the URL, credentials or remote-controlled text.
	var out io.ReadCloser
	var err error
	if read != nil {
		out, err = cmd.StdoutPipe()
		if err != nil {
			return err
		}
	}
	if err = cmd.Start(); err == nil {
		var readErr error
		if read != nil {
			readErr = read(bufio.NewReaderSize(out, 8192))
			if readErr != nil {
				cancel()
			}
		}
		err = cmd.Wait()
		if readErr != nil && ctx.Err() == nil {
			return readErr
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("无法读取 Git 仓库，请检查地址、匿名访问权限和默认分支")
	}
	return nil
}

package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/ssh"
)

// Config describes one SSH connection. Port zero selects 22.
type Config struct {
	Host, User, Password, KeyPath, Passphrase, Fingerprint string
	Port                                                   int
	CoreDir                                                string       // Optional directory containing the bundled Linux cores.
	Progress                                               func(string) // Called synchronously during connection setup.
}

// HostKeyError reports an untrusted host key before authentication.
type HostKeyError struct {
	Fingerprint string
	Changed     bool
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return "SSH host key changed: " + e.Fingerprint
	}
	return "unverified SSH host key: " + e.Fingerprint
}

var targetPattern = regexp.MustCompile(`^(?:[a-zA-Z0-9_][a-zA-Z0-9_.-]*@)?[a-zA-Z0-9_][a-zA-Z0-9_-]*(?:\.[a-zA-Z0-9_][a-zA-Z0-9_-]*)*$`)

// ValidateTarget checks a destination of the form [user@]host[:port].
func ValidateTarget(target string) error {
	host, port, explicit := strings.Cut(target, ":")
	if len(target) > 320 || !targetPattern.MatchString(host) {
		return errors.New("invalid SSH target: expected host or user@host with optional port")
	}
	if explicit {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return errors.New("invalid SSH port: expected 1-65535")
		}
	}
	return nil
}

const maxPrivateKeySize = 1 << 20

// ReadPrivateKey reads a private key for authentication. The caller must clear the
// returned bytes after use. SSH parses the key only after verifying the host.
func ReadPrivateKey(path string) ([]byte, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, path[2:])
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, errors.New("无法读取 SSH 私钥，请检查文件路径和权限")
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPrivateKeySize {
		return nil, errors.New("SSH 私钥必须是非空普通文件，且不超过 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法打开 SSH 私钥，请检查文件权限")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		return nil, errors.New("SSH 私钥文件已更改，请重新选择")
	}
	// Reserve one extra byte to detect growth without an unbounded read.
	data := make([]byte, info.Size()+1)
	n, err := io.ReadFull(f, data)
	if n != len(data)-1 || err != io.ErrUnexpectedEOF {
		clear(data)
		return nil, errors.New("无法完整读取 SSH 私钥，请重新选择")
	}
	return data[:n], nil
}

func (cfg Config) privateKey() ([]ssh.Signer, error) {
	data, err := ReadPrivateKey(cfg.KeyPath)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	var signer ssh.Signer
	if cfg.Passphrase == "" {
		signer, err = ssh.ParsePrivateKey(data)
	} else {
		passphrase := []byte(cfg.Passphrase)
		defer clear(passphrase)
		signer, err = ssh.ParsePrivateKeyWithPassphrase(data, passphrase)
	}
	if err != nil {
		return nil, err
	}
	return []ssh.Signer{signer}, nil
}

func (cfg Config) progress(message string) {
	if cfg.Progress != nil {
		cfg.Progress(message)
	}
}

// StartSSH deploys and runs apla-core over one pinned SSH connection without a PTY.
func StartSSH(ctx context.Context, cfg Config) (io.ReadWriteCloser, error) {
	if cfg.Port == 0 {
		cfg.Port = 22
	}
	if strings.Contains(cfg.Host, ":") || cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("invalid SSH host or port")
	}
	if err := ValidateTarget(cfg.User + "@" + cfg.Host); err != nil {
		return nil, err
	}
	pin := cfg.Fingerprint
	clientConfig := &ssh.ClientConfig{
		User: cfg.User,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp := ssh.FingerprintSHA256(key)
			if fp != pin {
				return &HostKeyError{Fingerprint: fp, Changed: pin != ""}
			}
			return nil
		},
	}
	var keyFailed bool
	if cfg.KeyPath != "" {
		clientConfig.Auth = []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			keys, err := cfg.privateKey()
			keyFailed = err != nil
			return keys, err
		})}
	} else if cfg.Password != "" {
		clientConfig.Auth = []ssh.AuthMethod{ssh.Password(cfg.Password)}
	}

	cfg.progress("正在连接 SSH…")
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	deadline := time.Now().Add(10 * time.Second)
	dialer := net.Dialer{Deadline: deadline}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, sshStageError(ctx, "SSH 建连", "请检查主机、端口和网络", err)
	}
	// Closing the socket also interrupts a blocked handshake or session request.
	closeConn := sync.OnceFunc(func() { raw.Close() })
	stop := context.AfterFunc(ctx, closeConn)
	defer func() {
		if err != nil {
			stop()
			closeConn()
		}
	}()
	if err = raw.SetDeadline(deadline); err != nil {
		return nil, sshStageError(ctx, "SSH 建连", "无法设置连接期限", err)
	}
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, clientConfig)
	if err != nil {
		var key *HostKeyError
		if errors.As(err, &key) {
			return nil, fmt.Errorf("SSH 主机指纹验证失败，%w", key)
		}
		// x/crypto/ssh has no exported error type for exhausted client authentication.
		if keyFailed || strings.HasPrefix(err.Error(), "ssh: handshake failed: ssh: unable to authenticate,") {
			err = &authFailure{err}
		}
		return nil, sshStageError(ctx, "SSH 握手或认证", "请检查 SSH 服务、用户名和认证方式", err)
	}
	// Deployment has its own budget, independent of the handshake deadline.
	if err = raw.SetDeadline(time.Now().Add(2 * time.Minute)); err != nil {
		return nil, sshStageError(ctx, "远端部署", "无法设置传输期限", err)
	}
	client := ssh.NewClient(conn, chans, reqs)
	digest, err := deployCore(ctx, client, cfg)
	if err != nil {
		return nil, err
	}
	cfg.progress("正在启动远端 apla-core…")
	session, err := client.NewSession()
	if err != nil {
		return nil, sshStageError(ctx, "SSH 会话创建", "请检查服务器是否允许打开会话", err)
	}
	in, err := session.StdinPipe()
	if err != nil {
		return nil, sshStageError(ctx, "SSH 会话创建", "无法打开标准输入", err)
	}
	out, err := session.StdoutPipe()
	if err != nil {
		return nil, sshStageError(ctx, "SSH 会话创建", "无法打开标准输出", err)
	}
	var stderr sshStderr
	session.Stderr = &stderr
	if err = session.Start(startScript + digest); err != nil {
		return nil, sshStageError(ctx, "远端 apla-core 启动", "请检查 SSH 服务是否允许执行命令", err)
	}
	err = raw.SetDeadline(time.Time{})
	s := &sshStream{out: out, Writer: in, ctx: ctx, close: closeConn, done: make(chan struct{})}
	go func() {
		// Wait also joins the stderr copier. Publish both results together.
		s.waitErr = session.Wait()
		s.hint = stderr.hint()
		clear(stderr)
		close(s.done)
		stop()
		closeConn()
	}()
	// A fast exit can close the socket before SetDeadline. The buffered
	// channel data and exit status are still available through the stream.
	if errors.Is(err, net.ErrClosed) {
		err = ctx.Err()
	}
	if err != nil {
		return nil, sshStageError(ctx, "远端 apla-core 启动", "无法清除连接期限", err)
	}
	return s, nil
}

type authFailure struct{ error }

func (e *authFailure) Unwrap() error { return e.error }

// IsSSHAuthError distinguishes rejected credentials from connection and deployment errors.
func IsSSHAuthError(err error) bool {
	var rejected *authFailure
	return errors.As(err, &rejected)
}

// SSH peers can supply arbitrary disconnect text, signal messages and paths.
// Preserve the causes for errors.Is/As without formatting them for the UI.
type sshFailure struct {
	message string
	cause   error
}

func (e *sshFailure) Error() string { return e.message }
func (e *sshFailure) Unwrap() error { return e.cause }

func sshTimeout(err error) bool {
	var e net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, yamux.ErrConnectionWriteTimeout) ||
		errors.Is(err, yamux.ErrKeepAliveTimeout) || errors.As(err, &e) && e.Timeout()
}

func sshStageError(ctx context.Context, stage, hint string, err error) error {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case sshTimeout(err):
		return &sshFailure{stage + "超时，" + hint, err}
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return &sshFailure{stage + "时连接提前关闭，" + hint, err}
	default:
		return &sshFailure{stage + "失败，" + hint, err}
	}
}

// Always accept the entire write so even noisy commands cannot stall stdout.
type sshStderr []byte

const sshStderrLimit = 4096

func (b *sshStderr) Write(p []byte) (int, error) {
	*b = append(*b, p[:min(len(p), sshStderrLimit-len(*b))]...)
	return len(p), nil
}

const (
	missingCore  = "远端 apla-core 缺失或校验失败，请检查 ~/AplaResearch/bin 权限并重新连接以自动部署。"
	unusableCore = "远端无法执行 apla-core，请检查执行权限、操作系统和 CPU 架构。"
	initCore     = "远端 apla-core 初始化失败，请检查主目录、~/AplaResearch 的读写权限及插件配置。"
)

func (b sshStderr) hint() string {
	text := strings.ToLower(string(b))
	switch {
	case strings.Contains(text, "invalid plugin configuration"), strings.Contains(text, "/aplaresearch"), strings.Contains(text, "$home is not defined"):
		return initCore
	case !strings.Contains(text, "apla-core"):
		return ""
	case strings.Contains(text, "not found"), strings.Contains(text, "no such file or directory"):
		return missingCore
	case strings.Contains(text, "permission denied"), strings.Contains(text, "exec format error"), strings.Contains(text, "cannot execute"):
		return unusableCore
	}
	return ""
}

type sshStream struct {
	out io.Reader
	io.Writer
	ctx     context.Context
	close   func()
	done    chan struct{}
	waitErr error // read only after done closes
	hint    string
}

func (s *sshStream) awaitExit() bool {
	select {
	case <-s.done:
		return true
	case <-s.ctx.Done():
	case <-time.After(250 * time.Millisecond):
	}
	return false
}

func (s *sshStream) Read(p []byte) (int, error) {
	n, err := s.out.Read(p)
	if err == io.EOF {
		// yamux closes the socket on EOF, possibly before SSH exit-status arrives.
		s.awaitExit()
	}
	return n, err
}

func (s *sshStream) Close() error {
	s.close()
	return nil
}

// DiagnoseSSH adds safe startup guidance to transport failures from link.New
// or the first list request. Pass the original stream before closing the client.
func DiagnoseSSH(stream io.ReadWriteCloser, err error) error {
	s, ok := stream.(*sshStream)
	if !ok || err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if sshTimeout(err) {
		return &sshFailure{"等待远端 apla-core 响应超时，请检查网络和远端内核启动情况。", err}
	}
	// Leave explicit protocol and application errors intact.
	var op *net.OpError
	if !errors.As(err, &op) && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) &&
		!errors.Is(err, io.ErrClosedPipe) && !errors.Is(err, net.ErrClosed) && !errors.Is(err, yamux.ErrSessionShutdown) &&
		!errors.Is(err, yamux.ErrStreamClosed) && !errors.Is(err, yamux.ErrConnectionReset) {
		return err
	}
	exited := s.awaitExit()
	if s.ctx.Err() != nil {
		return sshStageError(s.ctx, "远端 apla-core 启动", "未收到内核响应", err)
	}
	if !exited {
		return &sshFailure{"远端 apla-core 提前关闭输出，等待退出状态超时。", err}
	}
	return &sshFailure{s.exitMessage(), errors.Join(err, s.waitErr)}
}

func (s *sshStream) exitMessage() string {
	var exit *ssh.ExitError
	if errors.As(s.waitErr, &exit) {
		if sig := ssh.Signal(exit.Signal()); sig != "" {
			switch sig {
			case ssh.SIGABRT, ssh.SIGALRM, ssh.SIGFPE, ssh.SIGHUP, ssh.SIGILL, ssh.SIGINT, ssh.SIGKILL,
				ssh.SIGPIPE, ssh.SIGQUIT, ssh.SIGSEGV, ssh.SIGTERM, ssh.SIGUSR1, ssh.SIGUSR2:
				return "远端 apla-core 被信号 SIG" + string(sig) + " 终止。"
			}
			return "远端 apla-core 被信号终止。"
		}
		code := exit.ExitStatus()
		hint := s.hint
		switch code {
		case 127:
			hint = missingCore
		case 126:
			hint = unusableCore
		case 1:
			if hint == "" {
				hint = initCore
			}
		}
		return fmt.Sprintf("远端 apla-core 提前退出（退出码 %d）。%s", code, hint)
	}
	if s.waitErr == nil {
		return "远端 apla-core 在返回插件列表前退出（退出码 0），请检查内核版本和标准输出。"
	}
	return "远端 apla-core 连接提前关闭，未收到退出码。" + s.hint
}

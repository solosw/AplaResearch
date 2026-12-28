package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aplaresearch/internal/link"

	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/ssh"
)

type sshExec func(ssh.Channel, *ssh.Request, string)

// A single connection must carry all of the independent exec sessions.
func sshFixture(t *testing.T, server *ssh.ServerConfig, execCommand sshExec) (Config, <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	done := make(chan struct{})
	go func() {
		defer close(done)
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		raw.SetDeadline(time.Now().Add(10 * time.Second))
		conn, chans, reqs, err := ssh.NewServerConn(raw, server)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		for ch := range chans {
			if ch.ChannelType() != "session" {
				return
			}
			if execCommand == nil {
				ch.Reject(ssh.Prohibited, "sensitive-server-detail")
				return
			}
			stream, commands, err := ch.Accept()
			if err != nil {
				return
			}
			cmd := <-commands
			var exec struct{ Command string }
			if cmd == nil || cmd.Type != "exec" || ssh.Unmarshal(cmd.Payload, &exec) != nil {
				return
			}
			execCommand(stream, cmd, exec.Command)
			stream.Close()
		}
	}()
	dir := t.TempDir()
	script(t, dir, "apla-core-linux-amd64", "exit 0")
	return Config{Host: "127.0.0.1", User: "alice", Port: ln.Addr().(*net.TCPAddr).Port, CoreDir: dir}, done
}

func readyCore(t *testing.T, run func(ssh.Channel, *ssh.Request)) sshExec {
	if run == nil {
		return nil
	}
	return func(ch ssh.Channel, req *ssh.Request, cmd string) {
		var output string
		switch {
		case cmd == probeScript:
			output = "Linux x86_64\n"
		case strings.HasPrefix(cmd, checkScript):
			output = "ready\n"
		case strings.HasPrefix(cmd, startScript):
			run(ch, req)
			return
		default:
			t.Error("unexpected SSH command")
			req.Reply(false, nil)
			return
		}
		req.Reply(true, nil)
		io.WriteString(ch, output)
		ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
	}
}

func TestReadPrivateKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private-key")
	for _, size := range []int{0, maxPrivateKeySize, maxPrivateKeySize + 1} {
		want := bytes.Repeat([]byte{'k'}, size)
		if err := os.WriteFile(path, want, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadPrivateKey(path)
		if size == maxPrivateKeySize {
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("read %d bytes: %v", len(got), err)
			}
			clear(got)
		} else if err == nil || got != nil {
			t.Fatalf("accepted %d bytes", size)
		}
	}
	for _, invalid := range []string{dir, filepath.Join(dir, "missing")} {
		if got, err := ReadPrivateKey(invalid); got != nil || err == nil || strings.Contains(err.Error(), dir) {
			t.Fatalf("invalid key path: %v", err)
		}
	}
}

func TestSSH(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("PATH", dir)
	_, host, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(host)
	if err != nil {
		t.Fatal(err)
	}
	pin := ssh.FingerprintSHA256(signer.PublicKey())
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	server := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if meta.User() == "alice" && string(password) == "test-password" {
				return nil, nil
			}
			return nil, errors.New("bad password")
		},
		PublicKeyCallback: func(meta ssh.ConnMetadata, got ssh.PublicKey) (*ssh.Permissions, error) {
			if meta.User() == "alice" && bytes.Equal(got.Marshal(), allowed.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("bad key")
		},
	}
	server.AddHostKey(signer)
	for _, name := range []string{"unknown", "changed", "wrong-password", "password", "key", "encrypted-key", "memory-key", "memory-encrypted-key", "wrong-passphrase", "invalid-memory-key"} {
		t.Run(name, func(t *testing.T) {
			cfg, done := sshFixture(t, server, readyCore(t, func(stream ssh.Channel, cmd *ssh.Request) {
				cmd.Reply(true, nil)
				io.Copy(stream, stream)
			}))
			cfg.Fingerprint = pin
			var original []byte
			switch name {
			case "unknown":
				cfg.Fingerprint = ""
			case "changed":
				cfg.Fingerprint = ssh.FingerprintSHA256(allowed)
				cfg.PrivateKey = []byte("must not parse before pin verification")
			case "wrong-password":
				cfg.Password = "wrong"
			case "password":
				cfg.Password = "test-password"
			case "invalid-memory-key":
				cfg.PrivateKey = []byte("invalid PEM")
				cfg.Password = "test-password"
			case "key", "encrypted-key", "memory-key", "memory-encrypted-key", "wrong-passphrase":
				var block *pem.Block
				var err error
				if strings.HasSuffix(name, "encrypted-key") || name == "wrong-passphrase" {
					cfg.Passphrase = "key-passphrase"
					block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte(cfg.Passphrase))
				} else {
					block, err = ssh.MarshalPrivateKey(key, "")
				}
				if err != nil {
					t.Fatal(err)
				}
				original = pem.EncodeToMemory(block)
				defer clear(original)
				if err := os.WriteFile(filepath.Join(dir, name), original, 0600); err != nil {
					t.Fatal(err)
				}
				cfg.KeyPath = "~/" + name
				if strings.HasPrefix(name, "memory-") || name == "wrong-passphrase" {
					cfg.PrivateKey, err = ReadPrivateKey(cfg.KeyPath)
					if err != nil {
						t.Fatal(err)
					}
					defer clear(cfg.PrivateKey)
					if err := os.Remove(filepath.Join(dir, name)); err != nil {
						t.Fatal(err)
					}
					if name == "memory-encrypted-key" {
						cfg.KeyPath = ""
					}
					if name == "wrong-passphrase" {
						cfg.Passphrase = "wrong-passphrase"
					}
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			stream, err := StartSSH(ctx, cfg)
			if original != nil && cfg.PrivateKey != nil && !bytes.Equal(cfg.PrivateKey, original) {
				t.Fatal("connection modified caller-owned private key")
			}
			var keyErr *HostKeyError
			switch name {
			case "unknown", "changed":
				if !errors.As(err, &keyErr) || keyErr.Fingerprint != pin || keyErr.Changed != (name == "changed") {
					t.Fatalf("expected host key rejection, got %v", err)
				}
			case "wrong-password", "wrong-passphrase", "invalid-memory-key":
				if err == nil || errors.As(err, &keyErr) || !strings.Contains(err.Error(), "认证") ||
					cfg.Password != "" && strings.Contains(err.Error(), cfg.Password) ||
					cfg.Passphrase != "" && strings.Contains(err.Error(), cfg.Passphrase) {
					t.Fatalf("expected authentication failure, got %v", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				defer stream.Close()
				payload := bytes.Repeat([]byte{0, 255, 13, 10, 128}, 8192)
				if _, err := stream.Write(payload); err != nil {
					t.Fatal(err)
				}
				got := make([]byte, len(payload))
				if _, err := io.ReadFull(stream, got); err != nil || !bytes.Equal(got, payload) {
					t.Fatalf("binary round trip failed: %v", err)
				}
				if name == "password" {
					cancel()
				} else {
					stream.Close()
				}
			}
			waitDone(t, done)
		})
	}
}

func TestSSHCancelHandshake(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			defer conn.Close()
			conn.Read(make([]byte, 1))
			cancel()
			io.Copy(io.Discard, conn)
		}
	}()
	cfg := Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "alice"}
	if _, err := StartSSH(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled handshake, got %v", err)
	}
}

func startupFixture(t *testing.T, run func(ssh.Channel, *ssh.Request)) Config {
	t.Helper()
	return deploymentFixture(t, readyCore(t, run))
}

func deploymentFixture(t *testing.T, run sshExec) Config {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	// Some fixtures execute the scripts. Only accept this test's client.
	password := rand.Text()
	server := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, got []byte) (*ssh.Permissions, error) {
		if string(got) != password {
			return nil, errors.New("unexpected test client")
		}
		return nil, nil
	}}
	server.AddHostKey(signer)
	cfg, done := sshFixture(t, server, run)
	cfg.Password = password
	cfg.Fingerprint = ssh.FingerprintSHA256(signer.PublicKey())
	t.Cleanup(func() { waitDone(t, done) })
	return cfg
}

func TestSSHStartupStages(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			c.Read(make([]byte, 256))
		}
	}()
	cfg := Config{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "alice"}
	if _, err = StartSSH(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "握手") || !errors.Is(err, io.EOF) {
		t.Fatalf("handshake EOF: %v", err)
	}
	ln.Close()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err = StartSSH(ctx, cfg); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "建连超时") {
		t.Fatalf("dial timeout: %v", err)
	}
	var rejected *ssh.OpenChannelError
	if _, err = StartSSH(t.Context(), startupFixture(t, nil)); !errors.As(err, &rejected) || !strings.Contains(err.Error(), "会话") || strings.Contains(err.Error(), "sensitive-server-detail") {
		t.Fatalf("session rejection: %v", err)
	}
	cfg = startupFixture(t, func(ch ssh.Channel, req *ssh.Request) { req.Reply(false, nil) })
	if _, err = StartSSH(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "apla-core 启动") {
		t.Fatalf("exec rejection: %v", err)
	}
}

func TestSSHFirstListExit(t *testing.T) {
	for _, tc := range []struct {
		name           string
		code           int
		signal, stderr string
		want           []string
	}{
		{"delayed-status", 127, "", "", []string{"127", "自动部署"}},
		{"not-executable", 126, "", "", []string{"126", "权限", "架构"}},
		{"init", 1, "", "invalid plugin configuration: /sensitive/Config/enabled.json", []string{"初始化", "配置"}},
		{"signal", -1, "TERM", "", []string{"SIGTERM"}},
		{"untrusted-signal", -1, "sensitive-signal", "", []string{"信号"}},
		{"no-exit-status", -1, "", "", []string{"未收到退出码"}},
		{"stderr-only", -1, "", "sh: apla-core: command not found", []string{"未收到退出码", "自动部署"}},
		{"other", 42, "", "", []string{"退出码 42"}},
		{"zero", 0, "", "", []string{"退出码 0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := startupFixture(t, func(ch ssh.Channel, req *ssh.Request) {
				req.Reply(true, nil)
				io.WriteString(ch.Stderr(), tc.stderr+"\nsensitive-token")
				ch.CloseWrite()
				if tc.name == "delayed-status" {
					time.Sleep(40 * time.Millisecond)
				}
				if tc.code >= 0 {
					ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(tc.code)}))
				} else if tc.signal != "" {
					ch.SendRequest("exit-signal", false, ssh.Marshal(struct {
						Signal        string
						Core          bool
						Message, Lang string
					}{tc.signal, false, "sensitive-message", "en"}))
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			stream, err := StartSSH(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			client, err := link.New(stream)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.Update(ctx, link.Request{Op: "list"})
			got := DiagnoseSSH(stream, err)
			if got == nil || !errors.Is(got, err) || strings.Contains(got.Error(), "sensitive") {
				t.Fatalf("unsafe diagnosis or lost original error: %v", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got.Error(), want) {
					t.Fatalf("want %q in %q (cause %v)", want, got, err)
				}
			}
			var exit *ssh.ExitError
			if tc.code > 0 && (!errors.As(got, &exit) || exit.ExitStatus() != tc.code) {
				t.Fatal("lost SSH exit status")
			}
			if tc.signal != "" && (!errors.As(got, &exit) || exit.Signal() != tc.signal) {
				t.Fatal("lost SSH signal")
			}
			for _, explicit := range []error{nil, context.Canceled, yamux.ErrInvalidVersion, errors.New("内核协议版本不兼容")} {
				if DiagnoseSSH(stream, explicit) != explicit {
					t.Errorf("overrode explicit error %v", explicit)
				}
			}
		})
	}
}

func TestSSHStderrDrain(t *testing.T) {
	// Larger than the SSH channel window shared by stderr and stdout.
	noise := bytes.Repeat([]byte("x"), 3<<20)
	var buf sshStderr
	if n, err := buf.Write(noise); err != nil || n != len(noise) || len(buf) != sshStderrLimit {
		t.Fatal("stderr not bounded")
	}
	cfg := startupFixture(t, func(ch ssh.Channel, req *ssh.Request) {
		req.Reply(true, nil)
		ch.Stderr().Write(noise)
		io.WriteString(ch, "ok")
		io.Copy(io.Discard, ch)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	stream, err := StartSSH(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var b [2]byte
	if _, err = io.ReadFull(stream, b[:]); err != nil || string(b[:]) != "ok" {
		t.Fatalf("blocked or corrupted stdout: %q, %v", b, err)
	}
	for _, cause := range []error{yamux.ErrTimeout, context.DeadlineExceeded} {
		if got := DiagnoseSSH(stream, cause); !strings.Contains(got.Error(), "超时") || !errors.Is(got, cause) {
			t.Fatalf("timeout: %v", got)
		}
	}
	if DiagnoseSSH(nil, io.EOF) != io.EOF {
		t.Fatal("non-SSH error changed")
	}
}

func TestSSHBoundedEOFAndConcurrentClose(t *testing.T) {
	cfg := startupFixture(t, func(ch ssh.Channel, req *ssh.Request) {
		req.Reply(true, nil)
		ch.CloseWrite()
		io.Copy(io.Discard, ch)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	stream, err := StartSSH(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	start := time.Now()
	_, err = stream.Read(make([]byte, 1))
	if err != io.EOF || time.Since(start) > time.Second {
		t.Fatalf("unbounded EOF: %v", err)
	}
	if got := DiagnoseSSH(stream, err); !strings.Contains(got.Error(), "超时") {
		t.Fatalf("expected status timeout, got %v", got)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() { DiagnoseSSH(stream, io.EOF) })
		wg.Go(func() { stream.Close() })
		wg.Go(func() { stream.Read(make([]byte, 1)) })
	}
	cancel()
	wg.Wait()
	waitDone(t, stream.(*sshStream).done)
	if !errors.Is(DiagnoseSSH(stream, io.EOF), context.Canceled) {
		t.Fatal("cancellation not preserved")
	}
}

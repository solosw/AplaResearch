package transport

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("child was not reaped")
	}
}

func TestMain(m *testing.M) {
	// The sibling core launched by Start has no command-line arguments.
	if len(os.Args) == 1 {
		switch os.Getenv("APLA_TRANSPORT_FIXTURE") {
		case "echo":
			if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
				os.Exit(1)
			}
			return
		case "block":
			os.Stdout.WriteString("R")
			time.Sleep(20 * time.Second)
			return
		case "eof":
			os.Stdout.WriteString("tail")
			os.Stdout.Close()
			io.Copy(io.Discard, os.Stdin)
			return
		}
	}
	os.Exit(m.Run())
}

func TestLocal(t *testing.T) {
	// Relaunch a copy in a private directory so Start must use the sibling core.
	if os.Getenv("APLA_TRANSPORT_FIXTURE") == "" {
		dir := t.TempDir()
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		suffix := ""
		if runtime.GOOS == "windows" {
			suffix = ".exe"
		}
		if err := os.WriteFile(filepath.Join(dir, "apla-core"+suffix), data, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "desktop"+suffix)
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, "-test.run=^TestLocal$")
		cmd.Env = append(os.Environ(), "APLA_TRANSPORT_FIXTURE=echo")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("local: %v %s", err, out)
		}
		return
	}
	c, err := Start(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	payload := bytes.Repeat([]byte{0, 255, 10, 13, 0x80, 1}, 200000)
	sent := make(chan error, 1)
	go func() { _, err := c.Write(payload); sent <- err }()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("binary stream changed")
	}
	c.Close()
	waitDone(t, c.(*stream).done)
}

func TestValidateTarget(t *testing.T) {
	for _, target := range []string{"lab-1", "alice@lab.example.org", "test_user@192.0.2.1", "host:22", "lab-1:1", "alice@lab.example.org:65535"} {
		if err := ValidateTarget(target); err != nil {
			t.Fatalf("rejected %q: %v", target, err)
		}
	}
	if ValidateTarget("") == nil {
		t.Error("empty SSH target accepted")
	}
	for _, target := range []string{
		"-V", "-oProxyCommand=x", "user@-V", " host", "host extra", "a;b", "user@", "@host", "a@b@c", "a\nb",
		"x/y", "a$HOME", "user@host\x00", "a..b", strings.Repeat("a", 321),
		":22", "host:", "host:0", "host:65536", "host:-1", "host:+22", "host:22:33", "user@host:22 ",
		"host: 22", "host:0x16", "host:2_2", "host:22\n", "host:22 -v", "user@:22", "-V:22",
	} {
		if ValidateTarget(target) == nil {
			t.Errorf("validated invalid target %q", target)
		}
	}
	if c, err := Start(t.Context(), "lab"); err == nil {
		c.Close()
		t.Error("local start accepted remote target")
	}
}

func TestShutdown(t *testing.T) {
	for _, mode := range []string{"cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			t.Setenv("APLA_TRANSPORT_FIXTURE", "block")
			c, err := start(ctx, os.Args[0])
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
			results := make(chan error, 2)
			go func() { _, err := c.Read(make([]byte, 1)); results <- err }()
			go func() { _, err := c.Write(make([]byte, 2<<20)); results <- err }()
			deadline := time.After(800 * time.Millisecond)
			if mode == "cancel" {
				cancel()
			} else {
				var wg sync.WaitGroup
				for range 8 {
					wg.Go(func() { c.Close() })
				}
				closed := make(chan struct{})
				go func() { wg.Wait(); close(closed) }()
				select {
				case <-closed:
				case <-deadline:
					t.Fatal("Close waited for child")
				}
			}
			for range 2 {
				select {
				case err := <-results:
					if err == nil {
						t.Fatal("expected interrupted I/O")
					}
				case <-deadline:
					t.Fatal("blocked I/O")
				}
			}
			waitDone(t, c.(*stream).done)
		})
	}
}

func TestOutputEOF(t *testing.T) {
	t.Setenv("APLA_TRANSPORT_FIXTURE", "eof")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := start(ctx, os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "tail" {
		t.Fatalf("tail: %q %v", got, err)
	}
	waitDone(t, c.(*stream).done)
}

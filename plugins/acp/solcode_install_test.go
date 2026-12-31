package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type solCodeTransport func(*http.Request) (*http.Response, error)

func (f solCodeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func solCodeFixture(t *testing.T, platform, filename string, link bool) (solCodeRelease, []byte) {
	t.Helper()
	var buf bytes.Buffer
	payload := []byte("offline executable fixture")
	release := solCodeReleases[platform]
	if strings.HasSuffix(release.archive, ".zip") {
		w := zip.NewWriter(&buf)
		if _, err := w.Create("solcode-tui.exe"); err != nil {
			t.Fatal(err)
		}
		h := &zip.FileHeader{Name: filename, Method: zip.Deflate}
		if link {
			h.SetMode(os.ModeSymlink | 0777)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		gz := gzip.NewWriter(&buf)
		w := tar.NewWriter(gz)
		if err := w.WriteHeader(&tar.Header{Name: "codegraph-notices/LICENSE", Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		h := &tar.Header{Name: filename, Typeflag: tar.TypeReg, Size: int64(len(payload))}
		if link {
			h.Typeflag = tar.TypeSymlink
			h.Linkname = "elsewhere"
			h.Size = 0
			payload = nil
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteHeader(&tar.Header{Name: "solcode-tui", Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	release.digest = fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
	return release, buf.Bytes()
}

func solCodeResponse(body []byte) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1}
}

func TestSolCodeReleases(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, platform := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		release := solCodeReleases[platform]
		ext := ".tar.gz"
		if strings.HasPrefix(platform, "windows-") {
			ext = ".zip"
		}
		digest, err := hex.DecodeString(release.digest)
		if err != nil || len(digest) != sha256.Size || release.archive != "solcode_master_"+strings.Replace(platform, "-", "_", 1)+"_computeruse"+ext {
			t.Fatalf("invalid release for %s", platform)
		}
		name := "solcode"
		if strings.HasPrefix(platform, "windows-") {
			name += ".exe"
		}
		_, body := solCodeFixture(t, platform, name, false)
		var out bytes.Buffer
		src := io.NewSectionReader(bytes.NewReader(body), 0, int64(len(body)))
		if err := extractSolCode(t.Context(), src, release.archive, name, &out); err != nil || out.String() != "offline executable fixture" {
			t.Fatalf("%s: %v %q", platform, err, out.String())
		}
	}
	path, err := solCodePath()
	dir, _ := os.Getwd()
	name := "solcode"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err != nil || path != filepath.Join(dir, "solcode", solCodeVersion+"-"+runtime.GOOS+"-"+runtime.GOARCH, name) {
		t.Fatal(path, err)
	}
	if _, err := os.Stat("solcode"); !os.IsNotExist(err) {
		t.Fatal("path lookup created the installation")
	}
}

func TestSolCodeInstall(t *testing.T) {
	t.Chdir(t.TempDir())
	path, _ := solCodePath()
	release, body := solCodeFixture(t, solCodePlatform, filepath.Base(path), false)
	var calls atomic.Int32
	started := make(chan struct{})
	finish := make(chan struct{})
	transport := solCodeTransport(func(req *http.Request) (*http.Response, error) {
		if calls.Add(1) != 1 || req.URL.String() != solCodeBaseURL+release.archive {
			return nil, errors.New("unexpected download")
		}
		close(started)
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-finish:
		}
		return solCodeResponse(body), nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var progress []string
	first := make(chan error, 1)
	go func() {
		first <- release.install(ctx, func(msg string) { progress = append(progress, msg) }, transport)
	}()
	select {
	case err := <-first:
		t.Fatal(err)
	case <-started:
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("partial file became visible")
	}
	waiting, stop := context.WithCancel(ctx)
	defer stop()
	if err := release.install(waiting, func(string) { stop() }, transport); !errors.Is(err, context.Canceled) {
		t.Fatal("wait did not cancel", err)
	}
	second := make(chan error, 1)
	ready := make(chan struct{})
	go func() { second <- release.install(ctx, func(string) { close(ready) }, transport) }()
	select {
	case <-ready:
	case err := <-second:
		t.Fatal(err)
	}
	close(finish)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if len(progress) != 3 || calls.Load() != 1 {
		t.Fatal(progress, calls.Load())
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "offline executable fixture" {
		t.Fatal(string(data), err)
	}
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}
	if err := release.install(ctx, nil, transport); err != nil || calls.Load() != 1 {
		t.Fatal("did not reuse", err)
	}
}

func TestSolCodeCrossProcessLock(t *testing.T) {
	if os.Getenv("APLA_TEST_SOLCODE_WAITER") == "1" {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var message string
		err := solCodeReleases[solCodePlatform].install(ctx, func(msg string) { message = msg; cancel() }, solCodeTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("unexpected download") }))
		if !strings.Contains(message, "等待") || !errors.Is(err, context.Canceled) {
			t.Fatal(message, err)
		}
		return
	}
	t.Chdir(t.TempDir())
	path, _ := solCodePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, "install.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = lockFile(lock); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSolCodeCrossProcessLock$")
	cmd.Env = append(os.Environ(), "APLA_TEST_SOLCODE_WAITER=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestSolCodeFailures(t *testing.T) {
	for _, kind := range []string{"digest", "http", "large", "redirect", "traversal", "link", "cancel", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			t.Chdir(t.TempDir())
			path, _ := solCodePath()
			name := filepath.Base(path)
			if kind == "traversal" {
				name = "../" + name
			}
			release, body := solCodeFixture(t, solCodePlatform, name, kind == "link")
			if kind == "digest" {
				release.digest = "wrong"
			}
			if kind == "malformed" {
				body = body[:5]
				release.digest = fmt.Sprintf("%x", sha256.Sum256(body))
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			transport := solCodeTransport(func(req *http.Request) (*http.Response, error) {
				r := solCodeResponse(body)
				switch kind {
				case "http":
					r.StatusCode = http.StatusNotFound
				case "large":
					r.ContentLength = solCodeArchiveLimit + 1
				case "redirect":
					r.StatusCode = http.StatusFound
					r.Header = http.Header{"Location": []string{"https://github.com.invalid/?signature=private"}}
				case "cancel":
					cancel()
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				return r, nil
			})
			err := release.install(ctx, nil, transport)
			if err == nil || strings.Contains(err.Error(), "private") || kind == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			files, err := os.ReadDir(filepath.Dir(path))
			if err != nil || len(files) != 1 || files[0].Name() != "install.lock" {
				t.Fatal(files, err)
			}
		})
	}
}

func TestSolCodeDirectorySwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("open directory handles may prevent rename on Windows")
	}
	t.Chdir(t.TempDir())
	path, _ := solCodePath()
	release, body := solCodeFixture(t, solCodePlatform, filepath.Base(path), false)
	transport := solCodeTransport(func(req *http.Request) (*http.Response, error) {
		if err := os.Rename("solcode", "original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("original", "solcode"); err != nil {
			t.Fatal(err)
		}
		return solCodeResponse(body), nil
	})
	if err := release.install(t.Context(), nil, transport); err == nil {
		t.Fatal("accepted a symlink installed during download")
	}
}

func TestSolCodeRejectLinks(t *testing.T) {
	for _, kind := range []string{"parent", "version", "lock", "binary", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			t.Chdir(t.TempDir())
			path, _ := solCodePath()
			target := t.TempDir()
			switch kind {
			case "parent":
				path = "solcode"
			case "version":
				path = filepath.Dir(path)
			case "lock", "binary", "hardlink":
				if kind == "lock" {
					path = filepath.Join(filepath.Dir(path), "install.lock")
				}
				target = filepath.Join(target, "original")
				if err := os.WriteFile(target, []byte("test"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			link := os.Symlink
			if kind == "hardlink" {
				link = os.Link
			}
			if err := link(target, path); err != nil {
				t.Skip(err)
			}
			transport := solCodeTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected download"); return nil, nil })
			if err := solCodeReleases[solCodePlatform].install(t.Context(), nil, transport); err == nil {
				t.Fatal("accepted link")
			}
		})
	}
}

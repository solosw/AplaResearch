package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type runtimeTransport func(*http.Request) (*http.Response, error)

func (fn runtimeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

type runtimeEntry struct {
	name, data string
	mode       os.FileMode
}

func runtimeZip(t *testing.T, target string, entries ...runtimeEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, entry := range entries {
		h := &zip.FileHeader{Name: "chrome-" + target + "/" + entry.name}
		h.SetMode(entry.mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func runtimeMock(archive []byte, hash string, requests *atomic.Int32) runtimeTransport {
	return func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		const url = runtimeBucket + "123.0.1.2/linux64/chrome-linux64.zip"
		data := archive
		header := make(http.Header)
		switch req.URL.String() {
		case runtimeIndex:
			data = fmt.Appendf(nil, `{"channels":{"Stable":{"version":"123.0.1.2","downloads":{"chrome":[{"platform":"linux64","url":%q}]}}}}`, url)
		case url:
			if hash != "" {
				header.Set("X-Goog-Hash", hash)
			}
		default:
			return nil, errors.New("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: header, ContentLength: int64(len(data))}, nil
	}
}

func runtimeHash(data []byte) string {
	sum := crc32.New(crc32.MakeTable(crc32.Castagnoli))
	sum.Write(data)
	return "md5=unused, crc32c=" + base64.StdEncoding.EncodeToString(sum.Sum(nil))
}

func TestRuntimeConcurrentInstallAndCache(t *testing.T) {
	t.Chdir(t.TempDir())
	data := runtimeZip(t, "linux64", runtimeEntry{"chrome", "fixture", 0755})
	var requests atomic.Int32
	mock := runtimeMock(data, runtimeHash(data), &requests)
	want, err := filepath.Abs("runtime/chrome-linux64/chrome")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			got, err := installRuntime(ctx, nil, "linux/amd64", mock)
			if err != nil || got != want {
				t.Errorf("got %q, %v, want %q", got, err, want)
			}
		})
	}
	wg.Wait()
	if got, err := installRuntime(ctx, nil, "linux/amd64", mock); err != nil || got != want || requests.Load() != 2 {
		t.Fatalf("cached path %q, error %v, HTTP requests %d", got, err, requests.Load())
	}
	if b, err := os.ReadFile(want); err != nil || string(b) != "fixture" {
		t.Fatalf("bad cached data %q, %v", b, err)
	}
}

func TestRuntimeRefusesInvalidDownloads(t *testing.T) {
	t.Chdir(t.TempDir())
	data := runtimeZip(t, "linux64", runtimeEntry{"chrome", "fixture", 0755})
	for _, hash := range []string{"", "crc32c=AAAAAA=="} {
		got, err := installRuntime(t.Context(), nil, "linux/amd64", runtimeMock(data, hash, new(atomic.Int32)))
		if got != "" || err == nil || !strings.Contains(err.Error(), "CRC32C") {
			t.Fatalf("accepted hash %q or unexpected error: %q, %v", hash, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := installRuntime(ctx, func(s string) {
		if strings.Contains(s, "解压") {
			cancel()
		}
	}, "linux/amd64", runtimeMock(data, runtimeHash(data), new(atomic.Int32)))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	entries, err := os.ReadDir("runtime")
	if err != nil || len(entries) != 1 || entries[0].Name() != "install.lock" {
		t.Fatalf("partial install %v, %v", entries, err)
	}
}

func TestRuntimeNoFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	var requests atomic.Int32
	mock := runtimeMock(nil, "", &requests)
	if got, err := installRuntime(t.Context(), nil, "linux/arm64", mock); err == nil || got != "" {
		t.Fatalf("unsupported platform: %q, %v", got, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := os.MkdirAll("runtime/chrome-linux64", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("runtime/other", []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../other", "runtime/chrome-linux64/chrome"); err != nil {
		t.Fatal(err)
	}
	if got, err := installRuntime(t.Context(), nil, "linux/amd64", mock); err == nil || got != "" || requests.Load() != 0 {
		t.Fatalf("linked cache entry: %q, %v, requests %d", got, err, requests.Load())
	}
}

func TestRuntimeRejectsUntrustedMetadata(t *testing.T) {
	for _, status := range []int{200, 302} {
		mock := runtimeTransport(func(*http.Request) (*http.Response, error) {
			body := `{"channels":{"Stable":{"version":"123.0.1.2","downloads":{"chrome":[{"platform":"linux64","url":"https://invalid.example/chrome.zip"}]}}}}`
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		if _, err := runtimeURL(t.Context(), &http.Client{Transport: mock}, "linux64"); err == nil {
			t.Fatal("accepted invalid metadata")
		}
	}
}

func TestRuntimeArchiveBoundaries(t *testing.T) {
	for _, entry := range []runtimeEntry{
		{"../outside", "outside", 0644},
		{"/absolute", "outside", 0644},
		{"bad\\path", "outside", 0644},
		{"Contents/link", "../../outside", os.ModeSymlink | 0777},
		{"Contents/link", "/tmp", os.ModeSymlink | 0777},
		{"Contents/link", "missing", os.ModeSymlink | 0777},
		{"Contents/pipe", "", os.ModeNamedPipe},
	} {
		if err := runtimeTestUnpack(t, t.TempDir(), entry); err == nil {
			t.Errorf("accepted %+v", entry)
		}
	}
}

func runtimeTestUnpack(t *testing.T, base string, entries ...runtimeEntry) error {
	t.Helper()
	dir, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := dir.Mkdir("stage", 0700); err != nil {
		t.Fatal(err)
	}
	data := runtimeZip(t, "mac-arm64", entries...)
	return unpackRuntime(t.Context(), dir, "stage", "mac-arm64", bytes.NewReader(data), int64(len(data)))
}

func TestRuntimeMacFrameworkLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("macOS framework symlinks require Unix")
	}
	base := t.TempDir()
	err := runtimeTestUnpack(t, base,
		runtimeEntry{"Resources", "Versions/Current/Resources", os.ModeSymlink | 0777},
		runtimeEntry{"Versions/Current", "123", os.ModeSymlink | 0777},
		runtimeEntry{"Versions/123/Resources/test", "ok", 0644},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(base, "stage/Resources/test")); err != nil || string(got) != "ok" {
		t.Fatalf("framework links failed: %q, %v", got, err)
	}
}

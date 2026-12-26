package repository

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestSource(t *testing.T) {
	for _, source := range []string{
		"https://example.invalid/project", "https://example.invalid/a/b.git",
		"HTTPS://example.invalid:8443/a/b/", "https://[2001:db8::1]/a/b%20c",
	} {
		if err := ValidateURL(source); err != nil {
			t.Errorf("rejected %q", source)
		}
	}
	t.Setenv("PATH", t.TempDir())
	for _, source := range []string{
		"", "file:///secret", "ssh://example.invalid/secret", "git://example.invalid/secret",
		"git@example.invalid:secret", "http://example.invalid/secret", "--upload-pack=secret",
		"https://example.invalid", "https://example.invalid/", "https:///secret", "https://:443/secret",
		"https://@example.invalid/secret", "https://secret@example.invalid/repo", "https://user:secret@example.invalid/repo",
		"https://example.invalid/repo?secret", "https://example.invalid/secret?", "https://example.invalid/repo#secret",
		"https://example.invalid/secret#", "https://example.invalid:65536/secret", "https://example.invalid:/secret",
		"https://bad..host/secret", "https://[bad]/secret", "https://example.invalid/secret%0a",
		"https://example.invalid/secret bad", "https://example.invalid/<secret>", "https://example.invalid/secret\\bad", "https://example.invalid/%2e%2e/secret",
	} {
		validationErr := ValidateURL(source)
		if validationErr == nil || strings.Contains(validationErr.Error(), "secret") || !strings.Contains(validationErr.Error(), "HTTPS") {
			t.Errorf("invalid source %q: validation error=%v", source, validationErr)
		}
		dir, cleanup, err := Fetch(t.Context(), source)
		if err == nil || err != validationErr || dir != "" || cleanup != nil {
			t.Errorf("invalid source %q: dir=%q err=%v", source, dir, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Fetch(ctx, "https://example.invalid/repo"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestExportLimits(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	id := strings.Repeat("a", 40)
	var tree strings.Builder
	for i := 0; i <= maxEntries; i++ {
		fmt.Fprintf(&tree, "100644 blob %s\tfile%d\x00", id, i)
	}
	e := exporter{root: root}
	if err := e.readTree(bufio.NewReader(strings.NewReader(tree.String()))); !errors.Is(err, errLimit) || len(e.files) != maxEntries {
		t.Fatalf("entries=%d error=%v", len(e.files), err)
	}
	// The same object can occur at multiple paths. Charge each occurrence.
	stream := fmt.Sprintf("%s blob 1\nx\n%s blob %d\n", id, id, maxBytes)
	if err := e.writeFiles(bufio.NewReader(strings.NewReader(stream))); !errors.Is(err, errLimit) {
		t.Fatal(err)
	}
	if _, err := root.Stat("file1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("opened oversized blob: %v", err)
	}
}

func TestRejectTreeEntries(t *testing.T) {
	id := strings.Repeat("a", 40)
	for _, path := range []string{"", ".", "/abs", "../outside", "a/../../b", "a//b", "a/./b", "C:/bin", "a\\b", ".git", "a/.Git/config"} {
		if _, err := parseEntry("100644 blob " + id + "\t" + path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	for _, mode := range []string{"120000 blob", "160000 commit", "100600 blob", "010644 blob", "040000 blob", "100755 tree"} {
		if _, err := parseEntry(mode + " " + id + "\tentry"); err == nil {
			t.Errorf("accepted %q", mode)
		}
	}
}

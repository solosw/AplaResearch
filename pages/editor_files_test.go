package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
)

func TestEditorUploadAndRevealPaths(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sample files")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "图 片.png")
	if err := os.WriteFile(name, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"", "sample files", "sample files/图 片.png"} {
		cmd, err := revealCommand(root, rel, rel != "sample files/图 片.png")
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, filepath.FromSlash(rel))
		if runtime.GOOS == "linux" && target == name {
			target = dir
		}
		if cmd.Args[len(cmd.Args)-1] != target {
			t.Fatal(cmd.Args)
		}
	}
	for _, rel := range []string{"..", "../sample files", "/absolute", "sample files/missing.txt", "sample files/../file.txt", "sample files/图 片.png:stream"} {
		if _, err := revealCommand(root, rel, false); err == nil {
			t.Errorf("allowed %q", rel)
		}
	}
	if _, err := openUploadSource(dir); err == nil {
		t.Fatal("allowed directory")
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "symlink")
		if err := os.Symlink(name, link); err != nil {
			t.Fatal(err)
		}
		if _, err := openUploadSource(link); err == nil {
			t.Fatal("uploaded symlink")
		}
		if _, err := revealCommand(root, "symlink", false); err == nil {
			t.Fatal("revealed symlink")
		}
	}
}

func TestEditorUploadSSHBinding(t *testing.T) {
	client, server := sidebarClient(t)
	w := &workspaceSession{client: client, path: "/remote", endpoint: sshPrefix + "test", ctx: t.Context()}
	w.uiSources.Store(&uiSources{"reader": {Version: "2"}})
	ctx, cancel := context.WithTimeout(w.bind(t.Context()), 5*time.Second)
	defer cancel()
	src := filepath.Join(t.TempDir(), "name.bin")
	data := bytes.Repeat([]byte{0, 1, 255}, 145000)
	if err := os.WriteFile(src, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openUploadSource(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	done := make(chan error, 1)
	go func() { done <- sendUpload(ctx, w, "reader", "dst", f) }()
	var got []byte
	for i := 0; i < 2; i++ {
		stream, err := server.AcceptStreamWithContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var req link.Request
		if err := link.Read(stream, &req); err != nil {
			t.Fatal(err)
		}
		if req.ID != "reader" || req.PluginVersion != "2" || req.Method != "reader.upload" || req.Workspace == nil || *req.Workspace != "/remote" || strings.Contains(string(req.Params), filepath.Base(filepath.Dir(src))) {
			t.Fatalf("incorrect binding %s", req.Method)
		}
		var part struct {
			Destination, Name, Token string
			Data                     []byte
			Offset                   int
			Final                    bool
		}
		if err := json.Unmarshal(req.Params, &part); err != nil || part.Name != "name.bin" || part.Destination != "dst" || part.Offset != len(got) || part.Final != (i == 1) || part.Token != []string{"", "abc"}[i] {
			t.Fatalf("incorrect chunk %d", i)
		}
		got = append(got, part.Data...)
		result := []string{`{"token":"abc"}`, `{"path":"dst/name.bin"}`}[i]
		if err := link.Write(stream, link.Reply{Result: json.RawMessage(result)}); err != nil {
			t.Fatal(err)
		}
		stream.Close()
	}
	if err := <-done; err != nil || !bytes.Equal(got, data) {
		t.Fatalf("upload %d %v", len(got), err)
	}
	w.uiSources.Store(&uiSources{"reader": {Version: "3"}})
	if err := sendUpload(ctx, w, "reader", "dst", f); !errors.Is(err, context.Canceled) {
		t.Fatal("replacement provider allowed", err)
	}
}

func TestTreeExternalOnlyOnDirectClick(t *testing.T) {
	p, reply := fileTreeProvider(t)
	p.openFile("no.bin", 0, 0)
	reply("read", `{"path":"no.bin"}`, `{"external":true}`, p.completed)
	if p.busy || p.message == "" || len(p.docs) != 0 {
		t.Fatal("an indirect jump tried to launch a native document")
	}
	p.openTreeFile("no.bin")
	reply("read", `{"externalFallback":true,"path":"no.bin"}`, `{"external":true}`, p.completed)
	if !p.busy {
		t.Fatal("native open was not requested")
	}
	select {
	case complete := <-p.completed:
		complete()
	case <-time.After(3 * time.Second):
		t.Fatal("unrecognized file did not fail closed")
	}
	if p.message == "" || p.busy || len(p.docs) != 0 {
		t.Fatal("unsupported file opened as an empty document")
	}
	p.openTreeFile("readme.md")
	reply("read", `{"externalFallback":true,"path":"readme.md"}`, `{"text":"hello","revision":"1"}`, p.completed)
	if p.activePath() != "readme.md" {
		t.Fatal("text did not open in editor")
	}
}

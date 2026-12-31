package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUIUploadBoundary(t *testing.T) {
	wd := t.TempDir()
	other := t.TempDir()
	if err := os.Mkdir(filepath.Join(wd, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	for f, content := range map[string]string{"sub/note.txt": "ok", "bad.txt": "api_key=example", ".env": "a", "credentials.json": "{}", "key.pem": "private", "src": "-----BEGIN RSA PRIVATE KEY-----"} {
		if err := os.WriteFile(filepath.Join(wd, f), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(other, "out")
	if err := os.WriteFile(outside, []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	rejected := []string{"../out", outside, "sub", "sub/../src", "bad.txt", ".env", "credentials.json", "key.pem", "src"}
	if os.Symlink(other, filepath.Join(wd, "dir")) == nil {
		rejected = append(rejected, "dir/out")
	}
	if os.Symlink("sub/note.txt", filepath.Join(wd, "link")) == nil {
		rejected = append(rejected, "link")
	}
	if os.Link(outside, filepath.Join(wd, "hard")) == nil {
		rejected = append(rejected, "hard")
	}
	for _, path := range rejected {
		if _, err := uiUpload(wd, fields{"files": []any{"sub/note.txt", path}}); err == nil {
			t.Errorf("accepted %s", path)
		}
	}
	for _, path := range []string{"sub/note.txt", filepath.Join(wd, "sub/note.txt")} {
		files, err := uiUpload(wd, fields{"files": []any{path}})
		if err != nil || len(files) != 1 || files[0].Name != "note.txt" || files[0].Data != "b2s=" {
			t.Fatal(files, err)
		}
	}
}

func TestUIBatchFailure(t *testing.T) {
	p := &browserPage{}
	_, err := p.interact("act", fields{"steps": []any{map[string]any{"action": "wait", "ms": 0}, map[string]any{"action": "navigate", "url": "file:///etc/hosts"}, map[string]any{"action": "click"}}}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "1/3") || !strings.Contains(err.Error(), "navigate") {
		t.Fatal(err)
	}
	if _, err = p.interact("wait", fields{"ms": 26000}, ""); err == nil {
		t.Fatal("accepted excessive wait")
	}
	if !p.until.IsZero() {
		t.Fatal("leaked deadline")
	}
}

func TestUIChrome(t *testing.T) {
	chrome := os.Getenv("APLA_VUE_BROWSER")
	if chrome == "" {
		t.Skip("requires APLA_VUE_BROWSER")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>fixture</title><style>button{color:red}</style><body>
 <input placeholder="Name" value="old"><button id="go">Go</button>
 <span id="out">Pending</span><input type="file" id="file" hidden>
 <div style="height:1500px"></div><button>Bottom</button>
 <script>
 const field=document.querySelector('input'),msg=document.getElementById('out');
 document.querySelector('button').addEventListener('click',()=>msg.textContent='Clicked '+field.value)
 document.querySelector('#file').onchange=async e=>msg.textContent='Uploaded '+await e.target.files[0].text()
 document.addEventListener('keydown',e=>{if(e.key==='Escape'){const b=document.querySelector('button');b.replaceWith(b.cloneNode(true))}})
 </script>`)
	}))
	defer site.Close()
	profile := t.TempDir()
	wd := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 28*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-background-networking", "--no-first-run", "--no-default-browser-check", "--disable-sync", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--remote-debugging-port=0", "--user-data-dir="+profile, "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeChrome(profile) != nil {
			cancel()
		}
		cmd.Wait()
	}()
	p, err := connectPage(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer p.disconnect()
	run := func(name string, a fields) result {
		t.Helper()
		r, err := p.interact(name, a, wd)
		if err != nil {
			t.Fatalf("%s(%v) %v", name, a, err)
		}
		return r
	}
	navigate := func() {
		t.Helper()
		run("act", fields{"steps": []any{map[string]any{"action": "navigate", "url": site.URL}, map[string]any{"action": "wait", "text": "Pending", "timeout": 3000}}})
	}
	navigate()
	snap := run("snapshot", fields{}).Text
	if !strings.Contains(snap, "[2] button Go") || strings.Contains(snap, "Bottom") {
		t.Fatalf("viewport: %q", snap)
	}
	all := run("snapshot", fields{"scope": "page"}).Text
	if !strings.Contains(all, "[2] button Go") || !strings.Contains(all, "Bottom") {
		t.Fatal(all)
	}
	run("hover", fields{"ref": 2})
	run("type", fields{"text": "你好", "into": "Name"})
	run("press", fields{"key": "End"})
	run("type", fields{"text": "!", "clear": false, "ref": 1})
	run("click", fields{"text": "Go", "role": "button", "nth": 1})
	run("wait", fields{"text": "Clicked 你好!", "timeout": 700})
	info := run("inspect", fields{"selector": "#go", "properties": []any{"color"}})
	if !strings.Contains(info.Text, "rgb(255, 0, 0)") || !strings.Contains(info.Text, "click") {
		t.Fatal(info.Text)
	}
	if err := os.WriteFile(filepath.Join(wd, "note.txt"), []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	run("upload", fields{"files": []any{"note.txt"}, "selector": "#file"})
	run("wait", fields{"text": "Uploaded hello", "timeout": 1000})
	run("press_key", fields{"key": "Escape"})
	if _, err = p.interact("click", fields{"ref": 2}, wd); err == nil {
		t.Fatal("clicked replacement element")
	}
	run("drag", fields{"x": 300, "y": 100, "to": map[string]any{"x": 320, "y": 120}})
	run("scroll", fields{"x": 300, "y": 120, "dy": 200})
	shot := run("scroll", fields{"ref": 3, "screenshot": true})
	if shot.Frame == "" {
		t.Fatal("no screenshot")
	}
	navigate()
	if _, err = p.interact("click", fields{"ref": 2}, wd); err == nil {
		t.Fatal("stale ref clicked")
	}
	if next := run("snapshot", fields{}).Text; strings.Contains(next, "[2] button") {
		t.Fatal("reused stale ref", next)
	}
}

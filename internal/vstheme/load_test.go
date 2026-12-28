package vstheme

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, root, name, data string) string {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func vsix(t *testing.T, files map[string]string, extra ...string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range files {
		f, err := w.Create("extension/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range extra {
		h := &zip.FileHeader{Name: name}
		if name == "extension/link" {
			h.SetMode(os.ModeSymlink | 0777)
		}
		if _, err := w.CreateHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return write(t, t.TempDir(), "sample.VSIX", buf.String())
}

func TestDirectoryAndVSIX(t *testing.T) {
	files := map[string]string{
		"package.json": `{
			"publisher":"Acme", "name":"Sample", "displayName":"%title%", "version":"release 2",
			"main":"./extension.js", "scripts":{"postinstall":"ignore"},
			"contributes":{"themes":[
				{"id":"dark","label":"%dark%","uiTheme":"vs-dark","path":"./themes/dark.jsonc"},
				{"label":"Light","uiTheme":"vs","path":"themes/base/light.json"},
				{"id":"Contrast +","label":"高对比","uiTheme":"hc-black","path":"hc.json"},
				{"uiTheme":"hc-light","path":"hc.json"},
			]},
		}`,
		"package.nls.json":       `{"title":{"message":"Color Pack"},"dark":"Dark"}`,
		"package.nls.zh-cn.json": `{"dark":"暗色"}`,
		"themes/dark.jsonc": "\ufeff" + `{
			"include":"./base/light.json", "tokenColors":"../../ignored.tmTheme",
			"semanticTokenColors":{"class":"ignored"},
			"colors":{"editor.background":"#222", "foreground":null,},
		}`,
		"themes/base/light.json": `{"include":"../../shared.json","type":"light", "colors":{"editor.background":"#fff", "foreground":"#123"}}`,
		"shared.json":            `{"colors":{"extension.accent":"#FED7"}}`,
		"hc.json":                `{"colors":{"foreground":"#AAA"}}`,
		"extension.js":           "invalid JS",
	}
	root := t.TempDir()
	for file, data := range files {
		write(t, root, file, data)
	}
	p, err := Load(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "acme.sample" || p.Name != "Color Pack" || p.Version != "release 2" || len(p.Themes) != 4 {
		t.Fatalf("bad pack: %+v", p)
	}
	for i, want := range []string{"vs-dark", "vs", "hc-black", "hc-light"} {
		if p.Themes[i].Kind != want {
			t.Fatalf("theme %d: %+v", i, p.Themes[i])
		}
	}
	first := p.Themes[0]
	if first.ID != "dark" || first.Label != "暗色" || !maps.Equal(first.Colors, map[string]string{"extension.accent": "#ffeedd77", "editor.background": "#222222"}) || p.Themes[1].Colors["foreground"] != "#112233" {
		t.Fatalf("bad inheritance: %+v", p.Themes)
	}
	for _, source := range []string{filepath.Join(root, "package.json"), vsix(t, files, "[Content_Types].xml", "extension.vsixmanifest")} {
		q, err := Load(t.Context(), source)
		if err != nil || !reflect.DeepEqual(q, p) {
			t.Fatalf("%s: %+v %v", source, q, err)
		}
	}
	write(t, root, "package.nls.zh-cn.json", `{"dark":"深色"}`)
	write(t, root, "package.json", strings.ReplaceAll(files["package.json"], "release 2", "release 3"))
	q, err := Load(t.Context(), root)
	if err != nil || p.ID != q.ID || q.Themes[0].Label != "深色" {
		t.Fatalf("reload: %+v %v", q, err)
	}
	for i, theme := range p.Themes {
		if theme.ID != q.Themes[i].ID {
			t.Fatalf("unstable ID %d", i)
		}
	}
}

func TestStandalone(t *testing.T) {
	dir := t.TempDir()
	file := write(t, dir, "one.jsonc", `{"name":"a\"b // /* */ ,}","colors":{"editor.background":"#fff"}}`)
	p, err := Load(t.Context(), file)
	if err != nil || p.Name != `a"b // /* */ ,}` || p.Themes[0].Kind != "vs" {
		t.Fatalf("%+v, %v", p, err)
	}
	write(t, dir, "one.jsonc", `{"type":"hcLight","colors":{"editor.background":"#112233"}}`)
	q, err := Load(t.Context(), file)
	if err != nil || q.ID != p.ID || q.Name != "one" || q.Themes[0].Kind != "hc-light" {
		t.Fatalf("%+v, %v", q, err)
	}
	write(t, dir, "two.json", `{"include":"one.jsonc"}`)
	q, err = Load(t.Context(), filepath.Join(dir, "two.json"))
	if err != nil || q.ID == p.ID || q.Themes[0].Kind != "hc-light" {
		t.Fatalf("%+v, %v", q, err)
	}
}

func TestRejectPathsAndLimits(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	const base = `{"colors":{"foreground":"#111"}}`
	outside := write(t, dir, "out.json", base)
	file := write(t, root, "one.json", base)
	for _, name := range []string{"one.json", "./sub/../one.json", "../out.json", outside, "C:/out.json", `..\out.json`, "https://example.invalid/out.json", "missing.json", "file.js"} {
		doc, _ := json.Marshal(map[string]string{"include": name})
		write(t, root, "one.json", string(doc))
		if _, err := Load(t.Context(), file); err == nil {
			t.Errorf("accepted include %q", name)
		}
	}
	for i := 0; i < 16; i++ {
		write(t, root, fmt.Sprintf("%d.json", i), fmt.Sprintf(`{"include":"%d.json"}`, i+1))
	}
	write(t, root, "16.json", base)
	if _, err := Load(t.Context(), filepath.Join(root, "0.json")); err == nil {
		t.Fatal("excessive includes")
	}
	write(t, root, "one.json", strings.Repeat(" ", maxFileBytes)+base)
	if _, err := Load(t.Context(), file); err == nil {
		t.Fatal("oversized file")
	}
	for _, doc := range []string{`{}`, `{"colors":{"x":"#ab"}}`, `{"colors":{"x;":"#abc"}}`, `{"colors":{"x":1}}`, `{"tokenColors":[]}`} {
		write(t, root, "one.json", doc)
		if _, err := Load(t.Context(), file); err == nil {
			t.Errorf("accepted %s", doc)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.json")); err != nil {
		t.Skip(err)
	}
	write(t, root, "one.json", `{"include":"link.json"}`)
	if _, err := Load(t.Context(), file); err == nil {
		t.Fatal("accepted link")
	}
	write(t, root, "sub/a.json", base)
	if err := os.Symlink("sub", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	write(t, root, "one.json", `{"include":"alias/a.json"}`)
	if _, err := Load(t.Context(), file); err == nil {
		t.Fatal("accepted directory symlink")
	}
}

func TestUnsafeVSIX(t *testing.T) {
	files := map[string]string{"package.json": `{"name":"demo","contributes":{"themes":[{"path":"one.json"}]}}`, "one.json": `{"colors":{"x":"#f00"}}`}
	for _, name := range []string{"extension/../escape.json", "extension/one.json", "extension/link", "/root.json", `C:\out.json`} {
		if _, err := Load(t.Context(), vsix(t, files, name)); err == nil {
			t.Fatalf("accepted archive entry %q", name)
		}
	}
	files["one.json"] = strings.Repeat(" ", maxFileBytes) + files["one.json"]
	if _, err := Load(t.Context(), vsix(t, files)); err == nil {
		t.Fatal("accepted oversized compressed file")
	}
	if _, err := openVSIX(bytes.NewReader(nil), maxArchive+1); err == nil {
		t.Fatal("accepted oversized archive")
	}
}

// Stub only Git, leaving Fetch's temporary export and cleanup in the call path.
func TestGitSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires /bin/sh")
	}
	bin, tmp := t.TempDir(), t.TempDir()
	stub := write(t, bin, "git", `#!/bin/sh
set -eu
a=1111111111111111111111111111111111111111
b=2222222222222222222222222222222222222222
manifest='{"name":"demo","contributes":{"themes":[{"path":"one.json"}]}}'
colors='{"colors":{"editor.background":"#fff"}}'
for arg do
    case "$arg" in
        clone) exit 0;;
        ls-tree) printf '100644 blob %s\tpackage.json\000100644 blob %s\tone.json\000' "$a" "$b"; exit 0;;
        cat-file) printf '%s blob %d\n%s\n' "$a" "${#manifest}" "$manifest" "$b" "${#colors}" "$colors"; exit 0;;
    esac
done
exit 1
`)
	if err := os.Chmod(stub, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	t.Setenv("PATH", bin)
	p, err := Load(t.Context(), "https://example.invalid/theme.git")
	if err != nil || p.ID != "demo" || p.Themes[0].Colors["editor.background"] != "#ffffff" {
		t.Fatalf("git import: %+v %v", p, err)
	}
	if files, err := os.ReadDir(tmp); err != nil || len(files) != 0 {
		t.Fatalf("temporary export leaked: %v %v", files, err)
	}
}

func TestSource(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Load(ctx, "https://example.invalid/repo"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	for _, src := range []string{"http://example.invalid/secret", "https://user:secret@example.invalid/pack", "file:///secret", "https://example.invalid/project?secret"} {
		if _, err := Load(t.Context(), src); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe URL: %v", err)
		}
	}
}

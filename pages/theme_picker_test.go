package pages

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestThemePickerLocal(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	pack := filepath.Join(home, "主题 1")
	if err := os.Mkdir(pack, 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"night.VSIX", "theme.jsonc", "ignore.js", "主题 1/package.json"} {
		if err := os.WriteFile(filepath.Join(home, file), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	wake := make(chan struct{}, 1)
	d := newDesktop(t.Context(), func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer d.Close()
	d.endpoint = "SSH · lab"
	p := d.newThemePicker("~/theme.jsonc")
	defer p.close()
	var ops op.Ops
	var router input.Router
	var results []string
	draw := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(620, 420))}
		p.draw(g, d, func(path string) { results = append(results, path) })
		router.Frame(&ops)
	}
	await := func() {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for p.pending != nil {
			select {
			case <-wake:
				draw()
			case <-deadline:
				t.Fatal("theme picker stalled")
			}
		}
		draw()
	}
	click := func(id string) {
		t.Helper()
		if d.buttons[id] == nil {
			t.Fatalf("missing control %q", id)
		}
		d.buttons[id].Click()
		draw()
		await()
	}
	await()
	if p.current.path != home || p.current.selected != "theme.jsonc" || p.current.manifest || len(p.current.entries) != 3 {
		t.Fatalf("bad initial selection: %+v, %s", p.current, p.problem)
	}
	click("layout:theme-file:" + pack)
	if p.current.path != pack || !p.current.manifest {
		t.Fatalf("missing theme pack: %+v", p.current)
	}
	click("theme-picker:confirm")
	click("theme-picker:parent")
	if p.current.path != home {
		t.Fatal("parent did not use local filesystem")
	}
	click("theme-picker:confirm")
	p.address.SetText(filepath.Join(home, "ignore.js"))
	click("theme-picker:go")
	if p.problem == "" || p.current.path != home {
		t.Fatal("unsupported file accepted or current directory lost")
	}
	file := filepath.Join(home, "night.VSIX")
	click("layout:theme-file:" + file)
	click("theme-picker:confirm")
	click("theme-picker:cancel")
	if len(results) != 3 || results[0] != pack || results[1] != file || results[2] != "" {
		t.Fatalf("unexpected selections: %q", results)
	}
	p.browse(d, "~")
	p.close()
	draw()
	if p.pending != nil || p.cancel != nil || p.current.selected != "night.VSIX" {
		t.Fatal("cancelled browse replaced previous selection")
	}
}

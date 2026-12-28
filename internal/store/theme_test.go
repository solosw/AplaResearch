package store

import (
	"path/filepath"
	"testing"
)

func TestThemePackage(t *testing.T) {
	s := openStore(t)
	src := t.TempDir()
	manifest := func(fields string) {
		write(t, filepath.Join(src, "plugin.json"), `{"id":"ocean","name":"海蓝","version":"1.0.0","protocol":"theme",`+fields+"}")
	}
	const colors = `"colors":{"accent":"#17599c"}`
	for _, fields := range []string{
		`"colors":null`, `"colors":{}`, `"colors":{"Accent":"#17599C"}`,
		`"colors":{"text":"#abc"}`, `"colors":{"text":"#00000000"}`,
		`"colors":{"text":"#zz0000"}`, `"colors":{"panel":123}`,
		colors + `,"entry":"run"`, colors + `,"entries":{}`,
		colors + `,"platform":"linux-amd64"`, colors + `,"sidebar":{"folders":true}`,
	} {
		manifest(fields)
		if err := s.Install(src); err == nil {
			t.Fatalf("accepted invalid theme: %s", fields)
		}
	}
	manifest(colors)
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	p, err := s.Plugins()
	if err != nil || len(p) != 1 || p[0].Protocol != "theme" || p[0].Colors["accent"] != "#17599c" || p[0].Enabled || p[0].Executable != "" {
		t.Fatalf("theme package: %+v, %v", p, err)
	}
}

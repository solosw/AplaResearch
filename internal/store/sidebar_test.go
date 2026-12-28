package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"aplaresearch/internal/testplugin"
)

func TestSidebarManifest(t *testing.T) {
	s := openStore(t)
	src := t.TempDir()
	testplugin.Write(t, filepath.Join(src, "run.exe"))
	version := 0
	manifest := func(protocol, sidebar string) {
		version++
		write(t, filepath.Join(src, "plugin.json"), fmt.Sprintf(`{"id":"demo","name":"Demo","version":"%d","entry":"run.exe","protocol":%q,"sidebar":%s}`, version, protocol, sidebar))
	}
	manifest("", `{"plugin":"forged","buttons":[{"id":"info","title":" 系统信息 "}],"folders":true}`)
	if err := s.Install(src); err != nil {
		t.Fatal(err)
	}
	ps, err := s.Plugins()
	if err != nil || len(ps) != 1 || ps[0].Sidebar == nil {
		t.Fatalf("plugin: %+v %v", ps, err)
	}
	sidebar := ps[0].Sidebar
	if sidebar.Plugin != "demo" || len(sidebar.Buttons) != 1 || sidebar.Buttons[0].Title != "系统信息" || sidebar.Buttons[0].ID != "info" || !sidebar.Folders {
		t.Fatalf("sidebar: %+v", sidebar)
	}
	manifest("jsonrpc", `{"folders":true}`)
	if err := s.Update("demo", src); err != nil {
		t.Fatal(err)
	}
	manifest("stream", `{"folders":true}`)
	if err := s.Update("demo", src); err == nil {
		t.Fatal("accepted stream sidebar")
	}
	for _, buttons := range []string{
		``, `{"id":"","title":"X"}`, `{"id":"../a","title":"X"}`,
		`{"id":"a","title":" "}`, `{"id":"a","title":"A\nB"}`,
		`{"id":"a","title":"A"},{"id":"a","title":"B"}`,
		fmt.Sprintf(`{"id":%q,"title":"A"}`, strings.Repeat("a", 65)),
		fmt.Sprintf(`{"id":"a","title":%q}`, strings.Repeat("字", 65)),
	} {
		manifest("jsonrpc", `{"buttons":[`+buttons+`]}`)
		if err := s.Update("demo", src); err == nil {
			t.Errorf("invalid buttons accepted: %s", buttons)
		}
	}
	var buttons []string
	for i := range 17 {
		buttons = append(buttons, fmt.Sprintf(`{"id":"b%d","title":"Title"}`, i))
	}
	manifest("jsonrpc", `{"buttons":[`+strings.Join(buttons, ",")+`]}`)
	if err := s.Update("demo", src); err == nil {
		t.Fatal("accepted excessive buttons")
	}
	manifest("jsonrpc", `{"buttons":[`+strings.Join(buttons[:16], ",")+`]}`)
	if err := s.Update("demo", src); err != nil {
		t.Fatal(err)
	}
}

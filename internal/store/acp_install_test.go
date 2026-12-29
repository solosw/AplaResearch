package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/solosw/AplaResearch/sdk/rpc"
)

func TestInstallACPPackage(t *testing.T) {
	path := os.Getenv("ACP_TEST_PACKAGE")
	if path == "" {
		t.Skip("set ACP_TEST_PACKAGE to a built package directory")
	}
	if path == "1" {
		path = filepath.Join("..", "..", "plugins", "acp")
	}
	s := openStore(t)
	if err := s.Install(path); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled("acp", true); err != nil {
		t.Fatal(err)
	}
	plugin, release, err := s.Acquire("acp")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if plugin.Sidebar == nil || !plugin.Sidebar.Folders || len(plugin.Sidebar.Buttons) != 1 || plugin.Sidebar.Buttons[0].ID != "chat" {
		t.Fatal(plugin.Sidebar)
	}
	var registration struct{ Methods []string }
	if err := rpc.Call(t.Context(), plugin.Executable, plugin.DataPath, plugin.LogPath, t.TempDir(), "", nil, &registration); err != nil || !slices.Contains(registration.Methods, "chat.info") {
		t.Fatalf("installed entry: %v, %v", registration, err)
	}
}

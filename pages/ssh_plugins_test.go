package pages

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"github.com/hashicorp/yamux"
	"golang.org/x/crypto/ssh"
)

func TestSSHPluginSync(t *testing.T) {
	// A theme exercises the real archive receiver on any desktop OS.
	connectionHome(t)
	remote, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	install := func(s *store.Store, id, version string, enabled bool) {
		t.Helper()
		dir := t.TempDir()
		manifest := fmt.Sprintf(`{"id":%q,"name":"Demo","version":%q,"protocol":"theme","colors":{"accent":"#17599c"}}`, id, version)
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.Install(dir); err != nil {
			t.Fatal(err)
		}
		if err := s.SetEnabled(id, enabled); err != nil {
			t.Fatal(err)
		}
	}
	install(remote, "only.remote", "1", true)
	install(remote, "newer", "1.10", true)
	install(remote, "same", "v2.0.0", false)
	install(remote, "upgrade", "1.9", false)
	install(remote, "busy", "1", true)
	_, release, err := remote.Acquire("busy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if release != nil {
			release()
		}
	})
	var uploads atomic.Int32
	p := connectionServerWithCore(t, func(int) string { return "" }, func(ch ssh.Channel, _ string) {
		defer ch.Close()
		session, err := yamux.Server(ch, nil)
		if err != nil {
			return
		}
		defer session.Close()
		for {
			rpc, err := session.Accept()
			if err != nil {
				return
			}
			var req link.Request
			if link.Read(rpc, &req) != nil {
				return
			}
			switch req.Op {
			case "list":
			case link.ArchiveOp:
				if req.Method != "sync" || req.ValidateArchive() != nil || req.ArchiveSize > 4096 {
					return
				}
				uploads.Add(1)
				if link.Write(rpc, link.Reply{ArchiveReady: true}) != nil {
					return
				}
				data := make([]byte, req.ArchiveSize)
				if _, err := io.ReadFull(rpc, data); err != nil {
					return
				}
				if err := remote.PutArchive(t.Context(), req, bytes.NewReader(data), nil); err != nil {
					link.Write(rpc, link.Reply{Error: err.Error()})
					rpc.Close()
					continue
				}
			default:
				return
			}
			ps, err := remote.Plugins()
			if err != nil {
				return
			}
			snap := &link.Snapshot{Platform: "linux-amd64", Root: remote.Root, OpenWorkspaces: []string{}}
			for _, p := range ps {
				snap.Plugins = append(snap.Plugins, link.Plugin{ID: p.ID, Name: p.Name, Version: p.Version, Protocol: p.Protocol, Enabled: p.Enabled})
			}
			if link.Write(rpc, link.Reply{Snapshot: snap}) != nil {
				return
			}
			rpc.Close()
		}
	})
	d, _, click := passwordDesktop(t, p)
	local, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	install(local, "newer", "1.9", false)
	install(local, "same", "2", true)
	install(local, "upgrade", "1.10", true)
	install(local, "busy", "2", false)
	install(local, "fresh", "1", true)
	install(local, "off", "1", false)
	connect := func() {
		t.Helper()
		click("0.connect")
		d.ssh.secret.Insert(fixturePassword)
		click("confirm")
		completeOperation(t, d)
		if d.client == nil || d.connectionError != "" || d.disconnected {
			t.Fatalf("connection: %s", d.connectionError)
		}
	}
	connect()
	if uploads.Load() != 0 || len(d.plugins) != 5 {
		t.Fatal("sync must be opt-in")
	}
	click("0.edit")
	d.ssh.syncPlugins.Value = true
	click("confirm")
	saved := newDesktop(t.Context(), func() {})
	t.Cleanup(saved.Close)
	if len(saved.prefs.Servers) != 1 || !saved.prefs.Servers[0].SyncPlugins {
		t.Fatal("sync preference not persisted")
	}
	connect()
	if uploads.Load() != 4 || !strings.Contains(d.warning, "busy") || len(d.plugins) != 7 {
		t.Fatalf("uploads=%d, plugins=%+v, warning=%s", uploads.Load(), d.plugins, d.warning)
	}
	checkPasswordPrivacy(t, d)
	want := map[string]string{"only.remote": "1 true", "newer": "1.10 true", "same": "v2.0.0 false", "upgrade": "1.10 false", "busy": "1 true", "fresh": "1 true", "off": "1 false"}
	for _, plugin := range d.plugins {
		if fmt.Sprint(plugin.Version, " ", plugin.Enabled) != want[plugin.ID] {
			t.Fatalf("unexpected remote state %+v", plugin)
		}
	}
	release()
	release = nil
	connect()
	if uploads.Load() != 5 || d.warning != "" || !remote.Enabled("busy") {
		t.Fatalf("retry: %d %s", uploads.Load(), d.warning)
	}
	connect()
	if uploads.Load() != 5 || len(d.plugins) != 7 || d.warning != "" {
		t.Fatal("unchanged packages uploaded again")
	}
}

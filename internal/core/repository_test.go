package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
	"aplaresearch/internal/testplugin"
)

func TestRepositoryChanges(t *testing.T) {
	setTestHome(t, t.TempDir())
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	srv := &server{store: s, running: make(map[string]int)}
	const source = "https://example.invalid/a/b.git"
	install := link.Request{Op: "install", Path: source}
	update := link.Request{Op: "update", Path: source, ID: "demo"}
	marker := filepath.Join(s.Root, "Data", "demo", "ran")
	var fetched, cleaned int
	version := "1"
	var during func(context.Context, net.Conn)
	change := func(req link.Request) error {
		t.Helper()
		stream, client := net.Pipe()
		defer stream.Close()
		defer client.Close()
		srv.fetch = func(ctx context.Context, url string) (string, func(), error) {
			t.Helper()
			fetched++
			deadline, ok := ctx.Deadline()
			if left := time.Until(deadline); !ok || left > 100*time.Second || left < 95*time.Second || url != source {
				t.Fatalf("fetch %q, timeout %v", url, left)
			}
			if !srv.mu.TryLock() {
				t.Fatal("server locked during fetch")
			}
			srv.mu.Unlock()
			dir := t.TempDir()
			manifest := fmt.Sprintf(`{"id":"demo","name":"Demo","entry":"marker.exe","version":%q}`, version)
			if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0600); err != nil {
				t.Fatal(err)
			}
			testplugin.Write(t, filepath.Join(dir, "marker.exe"))
			if during != nil {
				during(ctx, client)
			}
			return dir, func() { cleaned++ }, nil
		}
		err := srv.changePackage(t.Context(), stream, req)
		if cleaned != fetched {
			t.Fatalf("cleaned %d of %d downloads", cleaned, fetched)
		}
		return err
	}
	check := func(version string) {
		t.Helper()
		p, err := srv.find("demo")
		if err != nil || p.Version != version || s.Enabled("demo") {
			t.Fatalf("installation: %+v, %v", p, err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("unexpected plugin execution: %v", err)
		}
	}
	enable := func(enabled bool) {
		t.Helper()
		if err := s.SetEnabled("demo", enabled); err != nil {
			t.Fatal(err)
		}
	}
	if err := change(update); err == nil || fetched != 0 {
		t.Fatal("downloaded an update for a missing plugin")
	}
	if err := change(install); err != nil {
		t.Fatal(err)
	}
	check("1")
	version = "2"
	enable(true)
	if err := change(update); err == nil || fetched != 1 {
		t.Fatal("downloaded an update for an enabled plugin")
	}
	enable(false)
	srv.running["demo"] = 1
	if err := change(update); !errors.Is(err, errRunning) || fetched != 1 {
		t.Fatal("downloaded an update for a running plugin")
	}
	delete(srv.running, "demo")

	during = func(context.Context, net.Conn) { enable(true) }
	if err := change(update); err == nil || !s.Enabled("demo") {
		t.Fatal("replaced a plugin enabled during fetch")
	}
	enable(false)
	check("1")
	during = func(context.Context, net.Conn) { srv.running["demo"] = 1 }
	if err := change(update); !errors.Is(err, errRunning) {
		t.Fatalf("running after fetch: %v", err)
	}
	delete(srv.running, "demo")
	check("1")

	// Even if a fetch returns a complete package after FIN, never publish it.
	disconnect := func(ctx context.Context, client net.Conn) {
		client.Close()
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("FIN did not cancel the download")
		}
	}
	during = disconnect
	if err := change(update); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled update: %v", err)
	}
	check("1")
	during = nil
	if err := change(update); err != nil {
		t.Fatal(err)
	}
	check("2")
	version = "v2.0.0+rebuild"
	if err := change(install); !errors.Is(err, os.ErrExist) {
		t.Fatalf("same version: %v", err)
	}
	version = "3"
	during = func(context.Context, net.Conn) { srv.running["demo"] = 1 }
	if err := change(install); !errors.Is(err, errRunning) {
		t.Fatalf("install over running plugin: %v", err)
	}
	delete(srv.running, "demo")
	during = func(context.Context, net.Conn) { enable(true) }
	if err := change(install); err == nil || !s.Enabled("demo") {
		t.Fatal("installed over a plugin enabled during fetch")
	}
	enable(false)
	check("2")
	during = nil
	if err := change(install); err != nil {
		t.Fatal(err)
	}
	check("3")
	version = "2.9"
	if err := change(update); err == nil {
		t.Fatal("downgraded plugin via repository update")
	}
	check("3")
	if err := s.Uninstall("demo"); err != nil {
		t.Fatal(err)
	}
	during = disconnect
	if err := change(install); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled install: %v", err)
	}
	if ps, err := s.Plugins(); err != nil || len(ps) != 0 {
		t.Fatalf("installed after FIN: %+v %v", ps, err)
	}
}

func TestRepositorySystemHostInfo(t *testing.T) {
	if runtime.GOOS == "windows" || testing.Short() {
		t.Skip("requires a POSIX shell and building the system plugin")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("requires Git")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	base := t.TempDir()
	repo := filepath.Join(base, "fixture")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	setTestHome(t, base)
	entry := "bin/" + store.Platform + "/system"
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", filepath.Join(repo, entry), "../../plugins/system")
	build.Env = []string{"HOME=" + base, "GOCACHE=" + filepath.Join(cache, "go-build"), "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0"}
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build system: %v: %s", err, out)
	}
	manifest, err := os.ReadFile("../../plugins/system/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "plugin.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, git, append([]string{"-c", "user.name=fixture", "-c", "user.email=test@example.invalid", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = repo
		cmd.Env = []string{"HOME=" + base, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL=file", "GIT_CEILING_DIRECTORIES=" + base}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "--template=", "-b", "release")
	run("add", "plugin.json", entry)
	run("commit", "-m", "prebuilt system plugin")
	// An uncommitted file must not affect the exported default branch.
	if err := os.WriteFile(filepath.Join(repo, "plugin.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}

	// Only this test's Git wrapper rewrites the fixture URL. Deny all network transports.
	const source = "https://example.invalid/a/b.git"
	if err := os.Mkdir(filepath.Join(base, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(base, "bin", "git")); err != nil {
		t.Fatal(err)
	}
	wrapper := `#!/bin/sh
base=${0%/*}
export GIT_ALLOW_PROTOCOL=file
exec "$base/bin/git" -c "url.file://$base/fixture.insteadOf=` + source + `" "$@" 2>>"$base/git.log"
`
	if err := os.WriteFile(filepath.Join(base, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", base)
	t.Setenv("TMPDIR", t.TempDir())
	s, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	server, desktop := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(server, s) }()
	client, err := link.New(desktop)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		client.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-ctx.Done():
			t.Error(ctx.Err())
		}
	}()
	snap, err := client.Update(ctx, link.Request{Op: "install", Path: source})
	if err != nil || len(snap.Plugins) != 1 || snap.Plugins[0].ID != "system" || snap.Plugins[0].Enabled || snap.Warning != "" {
		logs, _ := os.ReadFile(filepath.Join(base, "git.log"))
		t.Fatalf("install: %+v, %v: %s", snap, err, logs)
	}
	if err := client.Call(ctx, "system", "info", struct{}{}, nil); err == nil {
		t.Fatal("ran disabled system plugin")
	}
	if _, err := client.Update(ctx, link.Request{Op: "enable", ID: "system", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const workspace = `{"folders":["/example"]}`
	const layout = `{"left":true,"right":false}`
	var methods []string
	client.SetHostHandler(func(_ context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
		if id != "system" || string(params) != "{}" {
			return nil, fmt.Errorf("unexpected callback: %q %s %s", id, method, params)
		}
		methods = append(methods, method)
		switch method {
		case "apla.workspace.current":
			return json.RawMessage(workspace), nil
		case "apla.layout.get":
			return json.RawMessage(layout), nil
		default:
			return nil, fmt.Errorf("unexpected callback method %s", method)
		}
	})
	var got map[string]json.RawMessage
	if err := client.Call(ctx, "system", "hostInfo", struct{}{}, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(methods, []string{"apla.workspace.current", "apla.layout.get"}) || len(got) != 2 || string(got["workspace"]) != workspace || string(got["layout"]) != layout {
		t.Fatalf("hostInfo: methods=%v, result=%s", methods, got)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/solosw/AplaResearch/sdk/pluginworker"
)

func takeProfile(t *testing.T, workspace string, slot int) *browserProfile {
	t.Helper()
	p, err := acquireProfile(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.lock.Close() })
	if p.slot != slot {
		t.Fatalf("slot %d, want %d", p.slot, slot)
	}
	return p
}

func TestProfileReuse(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	one := takeProfile(t, workspace, 1)
	two := takeProfile(t, workspace+string(os.PathSeparator)+".", 2)
	other := takeProfile(t, t.TempDir(), 1)
	if one.dir == other.dir || one.dir == two.dir || filepath.Dir(one.dir) != filepath.Dir(two.dir) || !filepath.IsAbs(one.dir) {
		t.Fatal(one.dir, two.dir, other.dir)
	}
	for _, p := range []*browserProfile{one, two} {
		for _, file := range []string{"Cookies", "DevToolsActivePort"} {
			if err := os.WriteFile(filepath.Join(p.dir, file), []byte(p.dir), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, p := range []*browserProfile{one, two} {
		if _, err := os.Stat(filepath.Join(p.dir, "DevToolsActivePort")); err != nil {
			t.Fatal("touched busy slot", err)
		}
		p.lock.Close()
		got := takeProfile(t, workspace, p.slot)
		data, err := os.ReadFile(filepath.Join(got.dir, "Cookies"))
		if err != nil || string(data) != p.dir {
			t.Fatal("profile lost or exchanged", err)
		}
		if _, err := os.Stat(filepath.Join(got.dir, "DevToolsActivePort")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("stale port", err)
		}
	}
}

func TestProfileConcurrentStart(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	var group sync.WaitGroup
	var slots [8]int
	for i := range slots {
		group.Go(func() {
			p, err := acquireProfile(t.Context(), workspace)
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(func() { p.lock.Close() })
			slots[i] = p.slot
		})
	}
	group.Wait()
	slices.Sort(slots[:])
	for i, n := range slots {
		if n != i+1 {
			t.Fatal("non-exclusive slots", slots)
		}
	}
}

func TestProfileRejectsSymlinks(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, "profiles"); err != nil {
		t.Skip(err)
	}
	if _, err := acquireProfile(t.Context(), workspace); err == nil {
		t.Fatal("accepted linked profile directory")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("wrote outside profile root", entries, err)
	}
}

func TestProfileStartFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	for _, invalid := range []string{"", "relative"} {
		if _, err := acquireProfile(t.Context(), invalid); err == nil {
			t.Fatal("accepted invalid workspace")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := acquireProfile(ctx, workspace); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	tab := &tab{workspace: workspace, profile: takeProfile(t, workspace, 1)}
	if err := tab.runBrowser(t.Context(), filepath.Join(workspace, "missing")); err == nil {
		t.Fatal("started nonexistent Chrome")
	}
	tab.profile.lock.Close()
	p := takeProfile(t, workspace, 1)
	p.lock.Close()
	marker := filepath.Join(p.dir, "DevToolsActivePort")
	if err := os.Mkdir(marker, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := acquireProfile(t.Context(), workspace); err == nil {
		t.Fatal("unexpected marker type accepted")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal("marker directory lost", err)
	}
	takeProfile(t, workspace, 1)
}

// The test executable stands in for Chrome. The parent serves loopback CDP
// and controls when the process finishes flushing the profile after close.
func TestMain(m *testing.M) {
	if dir := os.Getenv("TEST_CHROME_PROFILE"); dir != "" && len(os.Args) > 1 && os.Args[1] == "--headless=new" {
		if !slices.Contains(os.Args, "--user-data-dir="+dir) || os.Args[len(os.Args)-1] != "about:blank" {
			os.Exit(2)
		}
		if os.WriteFile(filepath.Join(dir, "DevToolsActivePort"), []byte(os.Getenv("TEST_CHROME_PORT")+"\n/devtools/browser/test"), 0600) != nil {
			os.Exit(3)
		}
		for {
			if _, err := os.Stat(filepath.Join(dir, "exit")); err == nil {
				os.Exit(0)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	os.Exit(m.Run())
}

func TestProfileBrowserLifecycle(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	profile := takeProfile(t, workspace, 1)
	var homes, policies, navigations atomic.Int32
	closed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/list" {
			json.NewEncoder(w).Encode([]fields{{"type": "page", "webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/page/test"}})
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		var pending int
		for {
			var cmd struct {
				ID     int
				Method string
				Params fields
			}
			if ws.ReadJSON(&cmd) != nil {
				return
			}
			res := fields{}
			switch cmd.Method {
			case "Browser.setDownloadBehavior":
				if cmd.Params["behavior"] != "deny" {
					t.Error("missing download policy")
				}
				policies.Add(1)
			case "Page.navigate":
				if cmd.Params["url"] == "https://www.baidu.com/" {
					if policies.Load() != 1 || homes.Add(1) != 1 {
						t.Error("unexpected startup navigation")
					}
					pending = cmd.ID
					continue // Simulate slow response headers until the user intervenes.
				}
				if pending == 0 || cmd.Params["url"] != "http://localhost:5173/" {
					t.Error("unexpected user navigation")
				}
				navigations.Add(1)
				ws.WriteJSON(fields{"id": pending, "result": fields{"errorText": "aborted"}})
			case "Page.captureScreenshot":
				res["data"] = "YWJj"
			case "Browser.close":
				if r.URL.Path != "/devtools/browser/test" {
					t.Error("wrong shutdown endpoint")
				}
				closed <- struct{}{}
				return
			}
			if ws.WriteJSON(fields{"id": cmd.ID, "result": res}) != nil {
				return
			}
		}
	}))
	defer srv.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CHROME_PROFILE", profile.dir)
	t.Setenv("TEST_CHROME_PORT", strings.TrimPrefix(srv.URL, "http://127.0.0.1:"))
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	ctx, cancel := context.WithCancel(t.Context())
	tab := &tab{workspace: workspace, worker: &pluginworker.Worker{}, profile: profile}
	done := make(chan error, 1)
	go func() { done <- tab.runBrowser(ctx, exe) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		profile.lock.Close()
		takeProfile(t, workspace, 1)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		tab.mu.Lock()
		page := tab.page
		tab.mu.Unlock()
		if page != nil {
			if page.profileSlot != 1 {
				t.Fatal(page.profileSlot)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("page not published during slow startup navigation")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := tab.dispatch(request{Method: "browser.action", Params: action{Action: "navigate", URL: "http://localhost:5173/"}}, false); err != nil {
		t.Fatal(err)
	}
	tab.mu.Lock()
	tab.page.disconnect()
	tab.mu.Unlock()
	if r, err := tab.dispatch(request{Method: "browser.poll", Params: action{Width: 800, Height: 600}}, false); err != nil || r.Frame == "" {
		t.Fatal(r, err)
	}
	if homes.Load() != 1 || navigations.Load() != 1 || policies.Load() != 2 {
		t.Fatal("unexpected CDP calls", homes.Load(), navigations.Load(), policies.Load())
	}
	tab.mu.Lock()
	cancel()
	select {
	case <-closed:
		tab.mu.Unlock()
	case <-time.After(time.Second):
		tab.mu.Unlock()
		t.Fatal("shutdown blocked behind page command")
	}
	takeProfile(t, workspace, 2)
	if err := os.WriteFile(filepath.Join(profile.dir, "exit"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

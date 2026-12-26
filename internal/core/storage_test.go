package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"aplaresearch/internal/store"
)

func setTestHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func storageHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	setTestHome(t, home)
	return home
}

func startStorageCore(t *testing.T) (*link.Client, func()) {
	t.Helper()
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
	client.SetHostHandler(func(_ context.Context, id, method string, _ json.RawMessage) (json.RawMessage, error) {
		err := fmt.Errorf("%s forwarded %s to the desktop", id, method)
		t.Error(err)
		return nil, err
	})
	stop := sync.OnceFunc(func() {
		client.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("core did not stop")
		}
	})
	t.Cleanup(stop)
	return client, stop
}

func TestStorageDemo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the system plugin")
	}
	home := storageHome(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	pkg := t.TempDir()
	entry := "bin/" + store.Platform + "/system"
	if runtime.GOOS == "windows" {
		entry += ".exe"
	}
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", filepath.Join(pkg, entry), "../../plugins/system")
	build.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "GOCACHE=" + filepath.Join(home, "go-build"),
		"GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0"}
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build system: %v: %s", err, out)
	}
	data, err := os.ReadFile("../../plugins/system/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["entries"] = map[string]string{store.Platform: entry}

	client, stop := startStorageCore(t)
	update := func(req link.Request) {
		t.Helper()
		snap, err := client.Update(ctx, req)
		if err != nil || snap.Warning != "" {
			t.Fatalf("%+v: %+v, %v", req, snap, err)
		}
	}
	// Install the same executable twice so only the core knows which ID is calling.
	for _, id := range []string{"system", "other"} {
		manifest["id"] = id
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		update(link.Request{Op: "install", Path: pkg})
		update(link.Request{Op: "enable", ID: id, Enabled: true})
	}

	const global = `{"scope":"global","key":"draft"}`
	const workspace = `{"scope":"workspace","key":"draft"}`
	const shared = `{"items":[true,null,9007199254740993,"草稿"]}`
	check := func(ctx context.Context, id, params, want string) {
		t.Helper()
		var got map[string]json.RawMessage
		if err := client.Call(ctx, id, "storageDemo", json.RawMessage(params), &got); err != nil {
			t.Fatalf("%s %s: %v", id, params, err)
		}
		// An absent key omits value. A stored null must have a literal null value.
		if want == "" {
			if len(got) != 1 || string(got["found"]) != "false" {
				t.Fatalf("%s %s: expected missing key, got %s", id, params, got)
			}
		} else if len(got) != 2 || string(got["found"]) != "true" || string(got["value"]) != want {
			t.Fatalf("%s %s: want value %s, got %s", id, params, want, got)
		}
	}
	reject := func(ctx context.Context, params, want string) {
		t.Helper()
		err := client.Call(ctx, "system", "storageDemo", json.RawMessage(params), nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: want error containing %q, got %v", params, want, err)
		}
	}

	check(ctx, "system", global, "")
	check(ctx, "system", `{"scope":"global","key":"draft","value":`+shared+`}`, shared)
	reject(ctx, workspace, "apla.storage.get: RPC error -32000")
	reject(ctx, `[]`, "RPC error -32602")
	reject(ctx, `{"scope":"local","key":"draft"}`, "apla.storage.get: RPC error -32000")
	reject(ctx, `{"scope":"global","key":"draft","value":0,"id":"other"}`, "apla.storage.set: RPC error -32000")

	a, b := t.TempDir(), t.TempDir()
	update(link.Request{Op: "workspace.open", Path: a})
	check(ctx, "system", workspace, "")
	check(ctx, "system", `{"scope":"workspace","key":"draft","value":[1,false]}`, `[1,false]`)
	check(ctx, "other", workspace, "")
	check(ctx, "other", global, "")
	update(link.Request{Op: "workspace.open", Path: b})
	check(ctx, "system", workspace, "")
	check(ctx, "system", `{"scope":"workspace","key":"draft","value":"B"}`, `"B"`)
	check(ctx, "system", `{"scope":"workspace","key":"draft","value":null}`, "null")
	check(ctx, "system", global, shared)
	check(link.WithWorkspace(ctx, a), "system", workspace, `[1,false]`)
	reject(link.WithWorkspace(ctx, ""), `{"scope":"workspace","key":"draft","value":1}`, "apla.storage.set: RPC error -32000")

	stop()
	client, _ = startStorageCore(t)
	check(ctx, "system", workspace, "null")
	check(link.WithWorkspace(ctx, ""), "system", global, shared)
	update(link.Request{Op: "workspace.open", Path: a})
	check(ctx, "system", workspace, `[1,false]`)
}

func TestPluginStorage(t *testing.T) {
	dir := storageHome(t)
	workspace := t.TempDir()
	check := func(method, params, want string) {
		t.Helper()
		got, err := pluginStorage(t.Context(), dir, "system", workspace, "apla.storage."+method, json.RawMessage(params))
		if err != nil || string(got) != want {
			t.Fatalf("%s %.100s: got %.100s, %v, want %.100s", method, params, got, err, want)
		}
	}
	const ok = `{"ok":true}`
	const keys = `{"scope":"workspace"}`
	const draft = `{"scope":"workspace","key":"draft"}`
	check("keys", keys, `{"keys":[]}`)
	check("set", `{"scope":"global","key":"draft","value":false}`, ok)
	check("set", `{"scope":"workspace","key":"draft","value":null}`, ok)
	check("get", draft, `{"found":true,"value":null}`)
	check("set", `{"scope":"workspace","key":"a","value":0}`, ok)
	check("keys", keys, `{"keys":["a","draft"]}`)
	check("delete", draft, ok)
	check("delete", draft, ok)
	check("get", draft, `{"found":false}`)
	check("keys", keys, `{"keys":["a"]}`)
	check("keys", `{"scope":"global"}`, `{"keys":["draft"]}`)
	check("get", `{"scope":"global","key":"draft"}`, `{"found":true,"value":false}`)

	// Limits count UTF-8 bytes for the key and encoded JSON bytes for the value.
	key := strings.Repeat("界", 85) + "x"
	value := strings.Repeat("x", (256<<10)-2)
	set := func(k, v string) string {
		return fmt.Sprintf(`{"scope":"global","key":%q,"value":%q}`, k, v)
	}
	check("set", set(key, value), ok)
	for _, tc := range []struct{ method, params string }{
		{"get", `{`}, {"get", `[]`}, {"get", `null`},
		{"get", `{"key":"draft"}`}, {"get", `{"scope":false,"key":"draft"}`},
		{"get", keys}, {"get", `{"scope":"global","key":1}`},
		{"get", `{"scope":"global","key":""}`}, {"get", `{"scope":"global","key":" \t"}`},
		{"get", `{"scope":"global","key":"x\u0000y"}`},
		{"get", `{"scope":"global","key":"draft","value":null}`},
		{"set", draft}, {"set", `{"scope":"workspace","key":"draft","workspace":"other"}`},
		{"set", `{"scope":"workspace","key":"draft","value":1,"workspace":"other"}`},
		{"set", set(key+"x", "")}, {"set", set(key, value+"x")},
		{"delete", `{"scope":"global","key":"draft","id":"other"}`},
		{"keys", draft}, {"unknown", draft},
	} {
		if got, err := pluginStorage(t.Context(), dir, "system", workspace, "apla.storage."+tc.method, json.RawMessage(tc.params)); err == nil {
			t.Errorf("accepted %s %.100s (%d bytes): %.100s", tc.method, tc.params, len(tc.params), got)
		}
	}
	check("get", draft, `{"found":false}`)
	check("get", `{"scope":"global","key":"draft"}`, `{"found":true,"value":false}`)
	check("get", fmt.Sprintf(`{"scope":"global","key":%q}`, key), fmt.Sprintf(`{"found":true,"value":%q}`, value))
}

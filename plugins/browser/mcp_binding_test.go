package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerTestMCP(t *testing.T, workspace, endpoint string) (string, func()) {
	t.Helper()
	p, err := acquireProfile(t.Context(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	path, release, err := registerMCP(workspace, endpoint, p.slot)
	if err != nil {
		p.lock.Close()
		t.Fatal(err)
	}
	cleanup := sync.OnceFunc(func() { release(); p.lock.Close() })
	t.Cleanup(cleanup)
	return path, cleanup
}

func TestMCPBindingSlots(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace, other := t.TempDir(), t.TempDir()
	first, closeFirst := registerTestMCP(t, workspace, "first")
	if !filepath.IsAbs(first) || filepath.Base(first) != "mcp.json" {
		t.Fatal(first)
	}
	second, _ := registerTestMCP(t, workspace+string(filepath.Separator)+".", "second")
	another, _ := registerTestMCP(t, other, "other")
	if first == second || first == another || second == another {
		t.Fatal("shared a live binding")
	}
	closeFirst()
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("credential survived close", err)
	}
	reopened, _ := registerTestMCP(t, workspace, "new")
	if first != reopened {
		t.Fatal("did not reclaim first slot")
	}
	closeFirst() // Delayed repeated cleanup cannot remove the next tab's file.
	t.Chdir(workspace)
	for path, endpoint := range map[string]string{first: "new", second: "second"} {
		c, err := mcpBinding(path).resolve()
		if err != nil || c.Endpoint != endpoint {
			t.Fatal("wrong binding", err)
		}
	}
	if err := mcpBinding(another).validate(); err == nil {
		t.Fatal("accepted a path from another workspace")
	}
}

func TestMCPBindingConcurrent(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	var wg sync.WaitGroup
	paths := make(chan string, 6)
	for i := range cap(paths) {
		wg.Go(func() {
			path, cleanup, err := registerMCP(workspace, rand.Text(), i+1)
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(cleanup)
			paths <- path
		})
	}
	wg.Wait()
	close(paths)
	seen := map[string]bool{}
	for path := range paths {
		seen[filepath.Base(filepath.Dir(path))] = true
	}
	for i := 1; i <= cap(paths); i++ {
		if !seen[mcpPrefix(workspace)+strconv.Itoa(i)] {
			t.Fatal("missing slot", i)
		}
	}
}

func TestMCPBindingRejectsUnsafeFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	workspace, other := t.TempDir(), t.TempDir()
	path, cleanup := registerTestMCP(t, workspace, "private")
	second, _ := registerTestMCP(t, workspace, "second")
	t.Chdir(workspace)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reject := func(p string) {
		t.Helper()
		if _, err := mcpBinding(p).resolve(); err == nil {
			t.Fatal("accepted unsafe binding", p)
		}
	}
	reject("mcp.json")
	if runtime.GOOS != "windows" {
		for p, mode := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != mode {
				t.Fatal("unexpected permissions", p, err)
			}
			if err := os.Chmod(p, mode|0044); err != nil {
				t.Fatal(err)
			}
			reject(path)
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(second, data, 0600); err != nil {
		t.Fatal(err)
	}
	reject(second)
	var record mcpRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	record.Workspace = other
	foreign, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{foreign, append(data, '{', '}'), append(data, []byte(strings.Repeat(" ", 8192))...)} {
		if err := os.WriteFile(path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		reject(path)
	}
	if runtime.GOOS != "windows" {
		copyPath := filepath.Join(filepath.Dir(path), "copy")
		if err := os.WriteFile(copyPath, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(copyPath, path); err != nil {
			t.Fatal(err)
		}
		reject(path)
	}
	cleanup()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	reject(path) // A crashed tab no longer holds the slot lock.
}

// Run the same stdio server as --mcp in a separate process, with its own cwd.
func TestMCPBindingStdio(t *testing.T) {
	if path := os.Getenv("APLA_TEST_MCP_BINDING"); path != "" {
		if err := runMCP(path); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	path, cleanup := registerTestMCP(t, workspace, "closed")
	cleanup()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestMCPBindingStdio$")
	cmd.Dir = workspace
	cmd.Env = append(cmd.Environ(), "APLA_TEST_MCP_BINDING="+path)
	client, err := mcp.NewClient(&mcp.Implementation{Name: "binding-test", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	check := func(want string) {
		t.Helper()
		r, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "browser_snapshot", Arguments: fields{}})
		if err != nil || r.IsError != (want == "") || want != "" && r.Content[0].(*mcp.TextContent).Text != want {
			t.Fatal("unexpected snapshot", r, err)
		}
	}
	check("")
	for _, text := range []string{"first", "reopened"} {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		token := rand.Text()
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				var q request
				if json.NewDecoder(conn).Decode(&q) == nil && q.Token == token && q.Workspace == workspace && q.Method == "mcp" && q.Params.Action == "snapshot" {
					json.NewEncoder(conn).Encode(result{OK: true, Text: text})
				}
				conn.Close()
			}
		}()
		endpoint := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port) + "." + token
		binding, closeTab := registerTestMCP(t, workspace, endpoint)
		if binding != path || strings.Contains(path, token) {
			t.Fatal("unstable or sensitive configuration")
		}
		check(text)
		closeTab()
		check("") // The previous listener is still accepting calls; no cached token may reach it.
	}
}

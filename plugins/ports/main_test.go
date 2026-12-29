package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/pluginworker"
	"github.com/solosw/AplaResearch/sdk/rpc"
	"github.com/solosw/AplaResearch/sdk/sshchannel"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestBrowseRequiresLocalWorkspace(t *testing.T) {
	t.Chdir(t.TempDir())
	const params = `{"session":"ABCDEFGHIJKLMNOPQRSTUVWXYZ","id":"one"`
	call := func(extra, result string) string {
		t.Helper()
		input := `{"jsonrpc":"2.0","id":1,"method":"ports.browse","params":` + params + extra + "}}\n"
		if result != "" {
			input += `{"jsonrpc":"2.0","id":"apla.connection.sshInfo","result":` + result + "}\n"
		}
		var out bytes.Buffer
		if err := serve(strings.NewReader(input), &out, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for _, extra := range []string{`,"url":"http://example.org"`, `,"target":"dev"`, `,"command":"open"`, `,"remote":false`} {
		if out := call(extra, ""); !strings.Contains(out, "-32602") || strings.Contains(out, "apla.connection.sshInfo") {
			t.Fatal(out)
		}
	}
	for _, result := range []string{"", "null", "{}", `{"remote":null}`, `{"remote":true}`, `{"remote":"false"}`} {
		if out := call("", result); !strings.Contains(out, "apla.connection.sshInfo") || !strings.Contains(out, "本机工作区") {
			t.Fatal(out)
		}
	}
	if out := call("", `{"remote":false}`); !strings.Contains(out, "会话已关闭") {
		t.Fatal(out)
	}
}

func TestBrowseMapping(t *testing.T) {
	original := openBrowser
	t.Cleanup(func() { openBrowser = original })
	var opened string
	openBrowser = func(url string) error { opened = url; return nil }
	p := newPortForwards()
	f := &portForward{id: "one"}
	p.items = []*portForward{f}
	for _, tc := range []struct {
		state           string
		port            int
		reverse, remote bool
		want            string
	}{
		{"running", 41000, false, false, "http://localhost:41000"},
		{"running", 41000, false, true, ""},
		{"running", 41000, true, false, ""},
		{"starting", 41000, false, false, ""},
		{"failed", 41000, false, false, ""},
		{"running", 0, false, false, ""},
	} {
		opened = ""
		f.spec = forwardSpec{RemotePort: 8080, Reverse: tc.reverse}
		f.remote = tc.remote
		f.state.Store(&forwardUpdate{forwardStatus{Status: tc.state}, tc.port})
		out, err := p.Call(t.Context(), "ports.browse", json.RawMessage(`{"id":"one"}`))
		if opened != tc.want || (err == nil) != (tc.want != "") || err == nil && string(out) != `{"ok":true}` {
			t.Fatalf("%+v: opened=%q result=%s err=%v", tc, opened, out, err)
		}
	}
	f.state.Store(&forwardUpdate{forwardStatus{Status: "running"}, 41000})
	openBrowser = func(string) error { return errors.New("unavailable") }
	for _, raw := range []string{`{"id":"one"}`, `{"id":"unknown"}`, "{}"} {
		if _, err := p.Call(t.Context(), "ports.browse", json.RawMessage(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

func checkPeerProgram(t *testing.T, bin string) {
	t.Helper()
	for _, remote := range []bool{false, true} {
		func() {
			service, ipc := loopbackListener(t), loopbackListener(t)
			s := forwardSpec{Target: "alice@lab", SSHPort: 22, ConnectionID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Reverse: true, LocalPort: service.Addr().(*net.TCPAddr).Port}
			grant := channelGrant{sshchannel.NewTicket(ipc.Addr().(*net.TCPAddr).Port), &remote}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			p := newPortForwards()
			defer p.Close()
			if err := p.ensure(ctx, s, grant); err != nil {
				t.Fatal(err)
			}
			ipc.SetDeadline(time.Now().Add(3 * time.Second))
			c, err := ipc.AcceptTCP()
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			if !grant.Authenticate(c) {
				t.Fatal("missing ticket")
			}
			cmd := exec.CommandContext(ctx, bin, "--apla-peer")
			endpoint, _ := json.Marshal(s.endpoint(!remote))
			cmd.Env = []string{"APLA_PEER_REQUEST=" + string(endpoint)}
			cmd.Stdin, cmd.Stdout = c, c
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			id := p.items[0].id
			waitForward(t, p, id, "running", "")
			item := callForward(t, p, "list", nil)[0]
			if item.LocalPort != s.LocalPort || item.RemotePort == s.LocalPort || !item.Auto {
				t.Fatal(item)
			}
			client := dialForward(t, item.RemotePort)
			service.SetDeadline(time.Now().Add(3 * time.Second))
			accepted, err := service.AcceptTCP()
			if err != nil {
				t.Fatal(err)
			}
			defer accepted.Close()
			if _, err := io.WriteString(client, "q"); err != nil {
				t.Fatal(err)
			}
			accepted.SetDeadline(time.Now().Add(3 * time.Second))
			var b [1]byte
			if _, err := io.ReadFull(accepted, b[:]); err != nil || b[0] != 'q' {
				t.Fatal("request", err)
			}
			if got := callForward(t, p, "list", nil)[0].Traffic; got != "connected" {
				t.Fatal("premature reply", got)
			}
			if _, err := io.WriteString(accepted, "a"); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(client, b[:]); err != nil || b[0] != 'a' {
				t.Fatal("reply", err)
			}
			deadline := time.Now().Add(time.Second)
			for callForward(t, p, "list", nil)[0].Traffic != "reply" {
				if time.Now().After(deadline) {
					t.Fatal("missing reply")
				}
				time.Sleep(time.Millisecond)
			}
			callForward(t, p, "stop", map[string]string{"id": id})
			if err := cmd.Wait(); err != nil {
				t.Fatal("peer did not exit cleanly", err)
			}
		}()
	}
}

func TestPanelLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the ports plugin")
	}
	data, workspace := t.TempDir(), t.TempDir()
	dir := t.TempDir()
	bin, log := filepath.Join(dir, "ports.exe"), filepath.Join(dir, "log")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Cleanup(func() {
		if err := pluginworker.StopAll(context.Background(), data); err != nil {
			t.Error(err)
		}
	})
	checkRegistrationRPC(t, bin, data, log, workspace)
	checkPeerProgram(t, bin)
	var panel struct {
		ID, Title, TitleEn, Region, Entry, Source string
		Open                                      bool
		Methods                                   []string
	}
	host := func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method != "apla.layout.registerPage" {
			t.Fatalf("unexpected host callback %s", method)
		}
		return json.RawMessage(`{"ok":true}`), json.Unmarshal(raw, &panel)
	}
	activate := map[string]string{"id": "ports", "kind": "button", "folder": workspace}
	if err := rpc.CallWithHost(t.Context(), bin, data, log, workspace, "sidebar.activate", activate, nil, host); err != nil {
		t.Fatal(err)
	}
	if panel.ID != "ports" || panel.Title != "端口" || panel.TitleEn != "Ports" || !slices.Contains(panel.Methods, "ports.browse") || panel.Region != "tab" || !panel.Open || panel.Entry != "page.js" || panel.Source != pageJS || !slices.Equal(panel.Methods, methods) {
		t.Fatal("unexpected panel registration")
	}
	if err := rpc.CallWithHost(t.Context(), bin, data, log, t.TempDir(), "sidebar.activate", activate, nil, host); err == nil {
		t.Fatal("accepted another workspace's button")
	}
	call := func(ctx context.Context, method string, args json.RawMessage) (json.RawMessage, error) {
		var reply json.RawMessage
		err := rpc.Call(ctx, bin, data, log, workspace, method, args, &reply)
		return reply, err
	}
	page, err := vuepage.Open(panel.Source, panel.Methods, call)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	// Create the worker in a resident RPC process, retire that process, and
	// issue subsequent requests from fresh processes as on a legacy core.
	process, err := rpc.Start(t.Context(), bin, data, log, workspace, "owner")
	if err != nil {
		t.Fatal(err)
	}
	var info panelInfo
	err = process.Call(t.Context(), "ports.open", map[string]string{}, &info, nil)
	process.Close()
	if err != nil || info.Host == "" || !sessionID.MatchString(info.Session) {
		t.Fatal("missing panel identity", err)
	}
	args := map[string]any{"session": info.Session}
	if err := rpc.Call(t.Context(), bin, data, log, t.TempDir(), "ports.list", args, nil); err == nil {
		t.Fatal("cross-workspace session access")
	}
	for _, bad := range []map[string]any{{"session": "../other"}, {"session": info.Session, "target": "-X", "remotePort": 8080}} {
		if err := rpc.Call(t.Context(), bin, data, log, workspace, "ports.start", bad, nil); err == nil {
			t.Fatal("bad request accepted")
		}
	}
	var state struct{ Items []json.RawMessage }
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "ports.list", args, &state); err != nil || state.Items == nil || len(state.Items) != 0 {
		t.Fatal("list after RPC recycle", err)
	}
	body, _ := json.Marshal(map[string]any{"method": "ports.ping", "close": "ports.close", "params": args})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, page.URL()+"lease", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+req.Host)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !page.KeepingAlive() {
		t.Fatal("page lease failed", resp.Status)
	}
	page.Close()
	page.WaitForWorkers()
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "ports.list", args, nil); err == nil {
		t.Fatal("worker survived panel close")
	}
	if err := rpc.Call(t.Context(), bin, data, log, workspace, "ports.open", map[string]string{}, &info); err != nil {
		t.Fatal(err)
	}
	if err := pluginworker.StopAll(t.Context(), data); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, info.Session+".json")); !os.IsNotExist(err) {
		t.Fatal("endpoint survived plugin shutdown", err)
	}
}

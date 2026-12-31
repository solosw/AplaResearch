package pages

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
)

func TestDocumentCopyPinnedToSSHWorkspace(t *testing.T) {
	client, server := sidebarClient(t)
	w := &workspaceSession{client: client, endpoint: sshPrefix + "test", path: "/remote", ctx: t.Context()}
	w.uiSources.Store(&uiSources{"demo": {Version: "1.2.3"}})
	ctx, cancel := context.WithTimeout(w.bind(t.Context()), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		data, err := readDocumentCopy(ctx, w, "demo", "test.txt")
		if err == nil && string(data) != "hello" {
			err = errors.New("wrong document")
		}
		done <- err
	}()
	stream, err := server.AcceptStreamWithContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var req link.Request
	if link.Read(stream, &req) != nil || req.ID != "demo" || req.PluginVersion != "1.2.3" || req.Op != "workspace.document" || req.Method != "" || req.HostCalls || req.Workspace == nil || *req.Workspace != w.path || req.Path != "test.txt" {
		t.Fatalf("bad copy request: %+v", req)
	}
	if err := link.Write(stream, link.Reply{Result: json.RawMessage(`"aGVsbG8="`)}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := readDocumentCopy(link.WithWorkspace(ctx, "/other"), w, "demo", "test.txt"); !errors.Is(err, context.Canceled) {
		t.Fatal("allowed another workspace")
	}
	if _, err := readDocumentCopy(ctx, w, "other", "test.txt"); !errors.Is(err, context.Canceled) {
		t.Fatal("allowed an unrelated plugin")
	}
	w.uiSources.Store(&uiSources{"demo": {Version: "1.2.4"}})
	if _, err := readDocumentCopy(ctx, w, "demo", "test.txt"); !errors.Is(err, context.Canceled) {
		t.Fatal("called replacement plugin")
	}
	w.endpoint = "本机"
	if _, err := readDocumentCopy(w.bind(ctx), w, "demo", "test.txt"); !errors.Is(err, context.Canceled) {
		t.Fatal("called local copy")
	}
}

func TestDocumentVueRejectsUnconfirmedCopy(t *testing.T) {
	t.Setenv("APLA_NATIVE_VUE", "0") // Exercise the external browser bridge.
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	root := t.TempDir()
	d.attach("本机", desktopCore(t), &link.Snapshot{Workspace: root, OpenWorkspaces: []string{root}, Plugins: []link.Plugin{{ID: "demo", Version: "1.2.3", Protocol: "jsonrpc", Enabled: true}}})
	p := &pluginPage{owner: "demo", session: d.active, registration: &pageRegistration{ID: "test", Source: "export default {template:'<div/>'}", Methods: []string{"workspace.openDocument", "workspace.openURL", "workspace.openEditor"}}}
	p.start(d)
	if p.err != nil {
		t.Fatal(p.err)
	}
	defer p.close()
	for _, tt := range []struct{ body, want string }{
		{`{"method":"workspace.openEditor","params":{"path":"../outside.txt"}}`, "当前工作区"},
		{`{"method":"workspace.openEditor","params":{"path":"file:///outside.txt"}}`, "当前工作区"},
		{`{"method":"workspace.openEditor","params":{"path":"src","provider":"other"}}`, "无效"},
		{`{"method":"workspace.openEditor","params":{"path":"test.txt","column":4}}`, "无效"},
		{`{"method":"workspace.openEditor","params":{"path":"test.txt"}}`, "启用"},
		{`{"method":"workspace.openDocument","params":{"path":"../outside.txt"}}`, "当前工作区"},
		{`{"method":"workspace.openDocument","params":{"path":"test.txt","endpoint":"本机"}}`, "无效的文档路径参数"},
		{`{"method":"workspace.document","params":{"path":"plain.txt"}}`, "页面未注册此方法"},
		{`{"method":"workspace.openURL","params":{"url":"file:///tmp/test"}}`, "HTTP 或 HTTPS"},
		{`{"method":"workspace.openURL","params":{"url":"https://example.org","owner":"other"}}`, "无效的网页链接参数"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, p.server.URL()+"call", strings.NewReader(tt.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://"+req.URL.Host)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct{ Error string }
		err = json.NewDecoder(res.Body).Decode(&reply)
		res.Body.Close()
		if err != nil || !strings.Contains(reply.Error, tt.want) {
			t.Fatalf("expected %q, got %+v, %v", tt.want, reply, err)
		}
	}
}

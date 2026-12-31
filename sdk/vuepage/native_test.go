package vuepage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestOpenControls(t *testing.T) {
	if _, err := OpenControls([]string{"demo.call"}, nil); err == nil {
		t.Fatal("missing callback")
	}
	if _, err := OpenControls([]string{"plugin.initialize"}, echo); err == nil {
		t.Fatal("reserved method")
	}
	p, err := OpenControls([]string{"demo.call"}, echo)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.URL() != "" || p.DragURL() != "" || p.EditorURL() != "" {
		t.Fatal("unexpected server")
	}
	if _, err := p.CallNative(t.Context(), "demo.other", nil); err == nil {
		t.Fatal("unregistered method")
	}
	if data, err := p.CallNative(t.Context(), "demo.call", nil); err != nil || string(data) != "{}" {
		t.Fatal(string(data), err)
	}
	p.Close()
	if _, err := p.CallNative(t.Context(), "demo.call", nil); err == nil {
		t.Fatal("closed bridge")
	}
}

func TestNativePage(t *testing.T) {
	if _, err := OpenNative("", nil, nil); err == nil {
		t.Fatal("empty source")
	}
	if _, err := OpenNative(component, []string{"plugin.initialize"}, echo); err == nil {
		t.Fatal("reserved method")
	}
	if _, err := OpenNative(component, []string{"echo"}, nil); err == nil {
		t.Fatal("missing callback")
	}
	methods := []string{"echo", "workspace.editorBridge", "workspace.openEditor"}
	p, err := OpenNative(component, methods, echo)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	methods[0] = "other"
	if p.URL() != "" || p.DragURL() != "" || p.EditorURL() != "" || !strings.Contains(VueSource(), license) || !strings.HasSuffix(VueSource(), vue) {
		t.Fatal("unexpected native endpoint or Vue source")
	}
	for _, raw := range []string{"{}", "[1,2]", `{"text":"你好"}`} {
		result, err := p.CallNative(t.Context(), "echo", json.RawMessage(raw))
		if err != nil || string(result) != raw {
			t.Fatal(string(result), err)
		}
	}
	if result, err := p.CallNative(t.Context(), "echo", nil); err != nil || string(result) != "{}" {
		t.Fatal("missing default", string(result), err)
	}
	_, _, changed := p.NativeTheme()
	p.SetTheme(NewTheme("vs-dark", map[string]string{"foreground": "#112233"}))
	select {
	case <-changed:
	default:
		t.Fatal("missed theme change")
	}
	if kind, css, _ := p.NativeTheme(); kind != "vscode-dark" || !strings.Contains(css, "--vscode-foreground:#112233") {
		t.Fatal(kind, css)
	}
	_, first := p.NativeDrag()
	events, second := p.NativeDrag()
	defer second()
	first()
	if !p.HasDragHandler() || !p.SendDrag(map[string]string{"phase": "drop"}) || string(<-events) != `{"phase":"drop"}` {
		t.Fatal("drag not delivered")
	}
	p.Close()
	if p.HasDragHandler() {
		t.Fatal("active drag after close")
	}
	if _, err := p.CallNative(t.Context(), "echo", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNativeCallbackFailure(t *testing.T) {
	p, err := OpenNative(component, []string{"fail", "echo"}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if method == "fail" {
			panic("private detail")
		}
		return params, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for range 10 {
		if _, err := p.CallNative(t.Context(), "fail", nil); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	if _, err := p.CallNative(t.Context(), "echo", nil); err != nil {
		t.Fatal(err)
	}
}

func TestNativeBounds(t *testing.T) {
	calls := 0
	p, err := OpenNative(component, []string{"bad", "big"}, func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		calls++
		if method == "big" {
			return json.RawMessage(`"` + strings.Repeat("x", maxBytes) + `"`), nil
		}
		return json.RawMessage("!"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, body := range []string{"null", "true", "3", "[", "", "[\"\xff\"]", "[" + strings.Repeat(" ", maxBytes-2) + "]"} {
		if _, err := p.CallNative(t.Context(), "bad", json.RawMessage(body)); err == nil {
			t.Fatal("invalid params")
		}
	}
	if _, err := p.CallNative(t.Context(), "hidden", nil); err == nil {
		t.Fatal("undeclared call")
	}
	for _, m := range [][3]string{{"bad", "[]", "big"}, {"bad", "{}", "hidden"}, {"hidden", "{}", "big"}, {"bad", "{" + strings.Repeat(" ", 8190) + "}", "big"}} {
		if _, err := p.KeepNative(t.Context(), m[0], json.RawMessage(m[1]), m[2]); err == nil {
			t.Fatal("invalid lease")
		}
	}
	if calls != 0 || p.KeepingAlive() {
		t.Fatal("unexpected dispatch", calls)
	}
	for _, method := range []string{"bad", "big"} {
		if _, err := p.CallNative(t.Context(), method, nil); !errors.Is(err, errResult) {
			t.Fatal(err)
		}
	}
	web, err := Open(component, []string{"echo"}, echo)
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	if _, err := web.CallNative(t.Context(), "echo", nil); err == nil {
		t.Fatal("web call bypassed origin checks")
	}
}

func TestNativeCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		started := make(chan bool, 8)
		p, err := OpenNative(component, []string{"slow"}, func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			started <- true
			<-ctx.Done()
			<-release
			return json.RawMessage("true"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		start := time.Now()
		if _, err := p.CallNative(t.Context(), "slow", nil); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Second {
			t.Fatal(err)
		}
		results := make(chan error, 7)
		for range 7 {
			go func() { _, err := p.CallNative(t.Context(), "slow", nil); results <- err }()
		}
		for range 8 {
			<-started
		}
		if _, err := p.CallNative(t.Context(), "slow", nil); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("lost concurrency limit", err)
		}
		p.Close()
		for range 7 {
			if err := <-results; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
	})
}

func TestNativePinCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, err := OpenNative(component, []string{"ping", "close"}, echo)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		p.SetPin(func(ctx context.Context) (io.Closer, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
		request, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := p.KeepNative(request, "ping", json.RawMessage("{}"), "close"); !errors.Is(err, context.DeadlineExceeded) || p.KeepingAlive() {
			t.Fatal("pending pin leaked a lease", err)
		}
		p.Close()
		p.WaitForWorkers()
	})
}

func TestNativeLeases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []string
		p, err := OpenNative(component, []string{"ping", "close"}, func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
			if IsCleanup(ctx) != (method == "close") {
				t.Error("unexpected cleanup", method)
			}
			calls = append(calls, method+string(params))
			return json.RawMessage("true"), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		pin := func(context.Context) (io.Closer, error) { return io.NopCloser(strings.NewReader("")), nil }
		p.SetPin(pin)
		ctx, cancel := context.WithCancel(t.Context())
		params := json.RawMessage(`{"id":1}`)
		_, err = p.KeepNative(ctx, "ping", params, "close")
		cancel()
		if err != nil || !p.KeepingAlive() {
			t.Fatal(err)
		}
		params[6] = '2'
		p.SetPin(pin)
		synctest.Wait()
		if len(calls) != 1 || calls[0] != `ping{"id":1}` {
			t.Fatal(calls)
		}
		var releases []func()
		for range 7 {
			release, err := p.KeepNative(t.Context(), "ping", params, "close")
			if err != nil {
				t.Fatal(err)
			}
			releases = append(releases, release)
		}
		if _, err := p.KeepNative(t.Context(), "ping", params, "close"); err == nil {
			t.Fatal("lease limit")
		}
		for _, release := range releases {
			release()
			release()
		}
		p.Close()
		p.WaitForWorkers()
		if len(calls) != 2 || calls[1] != `close{"id":1}` || p.KeepingAlive() {
			t.Fatal(calls)
		}
	})
}

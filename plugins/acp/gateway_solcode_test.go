package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/plugins/acp/gatewaywire"
)

func TestGatewayDefaultSolCode(t *testing.T) {
	exe := os.Getenv("APLA_TEST_SOLCODE")
	if !filepath.IsAbs(exe) {
		t.Skip("set APLA_TEST_SOLCODE")
	}
	t.Chdir(t.TempDir())
	workspace := t.TempDir()
	initial, err := gatewaySettings(workspace, params{}, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg := initial.(gatewayConfig)
	if !cfg.Enabled || len(cfg.Providers) != 0 {
		t.Fatal("expected first setup with gateway checked and no providers")
	}
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()
	fixture := testGatewayConfig("openai", "openai", upstream.URL, "local-chat", "test-key")
	cfg.Providers, cfg.Chat = fixture.Providers, fixture.Chat
	raw, _ := json.Marshal(cfg)
	if _, err := gatewaySettings(workspace, params{Value: string(raw)}, true); err != nil {
		t.Fatal(err)
	}

	// Launch the default profile in a different workspace, with an isolated home.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	s := &session{profile: defaultAgent, actions: make(chan agentAction, 16), cancel: cancel, exited: make(chan struct{}), changed: make(chan struct{}), busy: true}
	c := &chat{workspace: t.TempDir(), running: s}
	cmd := exec.CommandContext(ctx, exe, defaultAgent.Args...)
	cmd.Dir = c.workspace
	home := t.TempDir()
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "LANG=en_US.UTF-8", "PATH=/usr/bin:/bin"}
	go c.run(ctx, s, cmd, &agentResume{})
	defer c.close()
	var model string
	for after := 0; ctx.Err() == nil; {
		result, err := c.poll(ctx, after)
		if err != nil {
			t.Fatal(err)
		}
		r := result.(map[string]any)
		after = r["after"].(int)
		for _, e := range r["events"].([]event) {
			for _, option := range e.Config {
				if option.Category == "model" {
					model = option.CurrentValue
				}
			}
			switch e.Kind {
			case "error":
				t.Fatal(archiveText(e.Text))
			case "ready":
				if model != "First/local-chat" {
					t.Fatalf("default SolCode did not receive the shared gateway model: %q", model)
				}
				return
			}
		}
	}
	t.Fatal(ctx.Err())
}

func TestGatewaySolCodeSwitch(t *testing.T) {
	exe := os.Getenv("APLA_TEST_SOLCODE")
	if !filepath.IsAbs(exe) {
		t.Skip("set APLA_TEST_SOLCODE")
	}
	t.Chdir(t.TempDir())
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var message struct {
			Model  string
			Stream bool
		}
		if json.NewDecoder(r.Body).Decode(&message) != nil || message.Model != "shared" || r.Header.Get("Authorization") != "Bearer second-key" || r.URL.Path != "/second/v1/chat/completions" {
			t.Error("did not switch matching provider, model and key", r.URL.Path)
			http.Error(w, "wrong provider", 400)
			return
		}
		if !message.Stream {
			io.WriteString(w, `{"id":"title","model":"shared","choices":[{"message":{"role":"assistant","content":"Local"},"finish_reason":"stop"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"answer","model":"shared","choices":[{"index":0,"delta":{"role":"assistant","content":"second-reply"},"finish_reason":"stop"}]}

data: [DONE]

`)
	}))
	defer upstream.Close()
	cfg := testGatewayConfig("anthropic", "anthropic", upstream.URL+"/first", "shared", "first-key")
	cfg.Providers[0].Models = append(cfg.Providers[0].Models, gatewayModel{ID: "extra"})
	cfg.Providers = append(cfg.Providers, gatewayProvider{ID: "second", Name: "Second", BaseURL: upstream.URL + "/second", Client: "openai", Upstream: "openai", APIKey: "second-key", Models: []gatewayModel{{ID: "shared"}, {ID: "vectors", ServiceOnly: true}}})
	raw, _ := json.Marshal(cfg)
	if _, err := gatewaySettings(t.TempDir(), params{Value: string(raw)}, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--acp")
	cmd.Dir = t.TempDir()
	home := t.TempDir()
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "LANG=en_US.UTF-8", "PATH=/usr/bin:/bin"}
	g, err := startGateway(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	actions := make(chan agentAction, 2)
	var selected sessionOption
	var reply strings.Builder
	err = runAgent(ctx, cmd, actions, func(e event) {
		switch e.Kind {
		case "config":
			for _, o := range e.Config {
				if o.Category == "model" {
					selected = o
				}
			}
			if e.configured {
				if selected.CurrentValue != "Second/shared" {
					t.Errorf("switch failed: %q", selected.CurrentValue)
					cancel()
					return
				}
				actions <- agentAction{Kind: "prompt", Text: "check-provider"}
			}
		case "ready":
			if len(selected.Options) != 3 || selected.CurrentValue != "First/shared" {
				t.Errorf("expected only three chat models, got %+v", selected)
				cancel()
				return
			}
			actions <- agentAction{Kind: "configure", ID: selected.ID, Text: "Second/shared"}
		case "config_error", "error":
			t.Error(archiveText(e.Text))
			cancel()
		case "text":
			reply.WriteString(e.Text)
		case "done":
			cancel()
		}
	}, &agentResume{})
	if !strings.Contains(reply.String(), "second-reply") {
		t.Fatal("missing reply from second provider", err)
	}
}

// Use an isolated home and a local model fixture. Never read a
// user's provider settings or send a prompt to a live model.
func TestGatewaySolCode(t *testing.T) {
	exe := os.Getenv("APLA_TEST_SOLCODE")
	if !filepath.IsAbs(exe) {
		t.Skip("set APLA_TEST_SOLCODE to an absolute SolCode path")
	}
	for client := range gatewayPaths {
		for upstreamProtocol := range gatewayPaths {
			t.Run(client+"_to_"+upstreamProtocol, func(t *testing.T) {
				workspace, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				t.Chdir(t.TempDir())
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil || !bytes.Contains(body, []byte("gateway-local-check")) || !bytes.Contains(body, []byte("test-model")) || r.URL.Path != "/v1"+gatewayPaths[upstreamProtocol] {
						t.Error("unexpected upstream prompt, route or credentials")
						http.Error(w, "bad request", 400)
						return
					}
					if upstreamProtocol == "anthropic" {
						if r.Header.Get("X-Api-Key") != "test-upstream" || r.Header.Get("Authorization") != "" {
							t.Error("wrong Anthropic authorization")
						}
					} else if r.Header.Get("Authorization") != "Bearer test-upstream" || r.Header.Get("X-Api-Key") != "" {
						t.Error("wrong OpenAI authorization")
					}
					var flags struct{ Stream bool }
					if json.Unmarshal(body, &flags) != nil {
						t.Error("invalid JSON")
					}
					if !flags.Stream {
						reply := []byte(`{"id":"chatcmpl-title","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":"Local test"},"finish_reason":"stop"}]}`)
						if upstreamProtocol != "openai" {
							reply, err = gatewaywire.Response("openai", upstreamProtocol, reply)
							if err != nil {
								t.Error(err)
								return
							}
						}
						w.Header().Set("Content-Type", "application/json")
						w.Write(reply)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					var stream strings.Builder
					for _, part := range []string{`{"role":"assistant","content":"local-"}`, `{"content":"reply"}`} {
						fmt.Fprintf(&stream, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","model":"test-model","choices":[{"index":0,"delta":%s,"finish_reason":null}]}`+"\n\n", part)
					}
					fmt.Fprint(&stream, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","model":"test-model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":42,"completion_tokens":3,"total_tokens":45}}

data: [DONE]

`)
					if upstreamProtocol == "openai" {
						io.WriteString(w, stream.String())
					} else if err := gatewaywire.Stream("openai", upstreamProtocol, strings.NewReader(stream.String()), w); err != nil && r.Context().Err() == nil {
						t.Error(err)
					}
				}))
				defer upstream.Close()
				cfg := testGatewayConfig(client, upstreamProtocol, upstream.URL, "test-model", "test-upstream")
				data, _ := json.Marshal(cfg)
				if _, err = gatewaySettings(t.TempDir(), params{Value: string(data)}, true); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, exe, "--acp")
				cmd.Dir = workspace
				home := t.TempDir()
				cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "LANG=en_US.UTF-8", "PATH=/usr/bin:/bin"}
				server, err := startGateway(cmd)
				if err != nil {
					t.Fatal(err)
				}
				defer server.Close()
				actions := make(chan agentAction, 1)
				actions <- agentAction{Kind: "prompt", Text: "gateway-local-check"}
				var reply strings.Builder
				complete := false
				err = runAgent(ctx, cmd, actions, func(e event) {
					switch e.Kind {
					case "text":
						reply.WriteString(e.Text)
					case "done":
						complete = true
						cancel()
					case "error":
						t.Errorf("prompt failed: %s", archiveText(e.Text))
						cancel()
					}
				}, &agentResume{})
				if !complete || !strings.Contains(reply.String(), "local-reply") {
					t.Fatalf("missing local ACP reply, runAgent: %v", err)
				}
			})
		}
	}
}

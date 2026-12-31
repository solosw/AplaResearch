package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Opt in with an absolute path to a trusted installation. Echo each current
// value so the test never selects a more permissive mode or sends a prompt.
func TestSolCodeSessionOptions(t *testing.T) {
	exe := os.Getenv("APLA_TEST_SOLCODE")
	if exe == "" {
		t.Skip("set APLA_TEST_SOLCODE to an installed SolCode executable")
	}
	if !filepath.IsAbs(exe) {
		t.Fatal("APLA_TEST_SOLCODE must be an absolute path")
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	// Exercise the default launch path when it resolves to the opted-in binary.
	if path, err := defaultAgent.executable(); err != nil || path != exe {
		if err := saveProfile(profile{Name: "SolCode", Command: exe, Args: []string{"--acp"}}); err != nil {
			t.Fatal(err)
		}
	}
	c := &chat{workspace: workspace}
	t.Cleanup(c.close)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	result, err := c.call(ctx, "chat.connect", params{Agent: profile{Name: "SolCode"}})
	if err != nil {
		t.Fatal(err)
	}
	after := result.(map[string]int)["after"]
	poll := func(operation string) []sessionOption {
		t.Helper()
		var options []sessionOption
		ready := false
		for ctx.Err() == nil {
			result, err := c.call(ctx, "chat.poll", params{After: after})
			if err != nil {
				t.Fatal(err)
			}
			state := result.(map[string]any)
			events := state["events"].([]event)
			if state["after"] != after+len(events) || state["dead"] != false {
				t.Fatalf("%s: broken cursor or disconnected session", operation)
			}
			after += len(events)
			for _, e := range events {
				switch e.Kind {
				case "ready":
					ready = true
				case "config":
					options = e.Config
				case "error", "config_error", "permission":
					t.Fatalf("%s: unexpected %s event", operation, e.Kind)
				}
			}
			if state["busy"] == false {
				if operation == "connect" && !ready || len(options) == 0 {
					t.Fatalf("%s: missing ready or config event", operation)
				}
				return options
			}
		}
		t.Fatalf("%s: %v", operation, ctx.Err())
		return nil
	}
	options := poll("connect")
	for _, category := range []string{"mode", "model", "thought_level"} {
		i := slices.IndexFunc(options, func(o sessionOption) bool { return o.Category == category })
		if i < 0 {
			t.Fatalf("missing %s option", category)
		}
		o := options[i]
		if o.ID == "" || !slices.ContainsFunc(o.Options, func(v sessionChoice) bool { return v.Value == o.CurrentValue }) {
			t.Fatalf("%s: missing ID or current value outside advertised choices", category)
		}
		ok, err := c.call(ctx, "chat.configure", params{After: after, ID: o.ID, Value: o.CurrentValue})
		if err != nil || ok != true {
			t.Fatalf("%s: configure rejected, err=%v", category, err)
		}
		options = poll(category)
		if !slices.ContainsFunc(options, func(updated sessionOption) bool {
			return updated.ID == o.ID && updated.Category == category && updated.CurrentValue == o.CurrentValue
		}) {
			t.Fatalf("%s: configuration response did not confirm selected value", category)
		}
		t.Logf("%s: confirmed current value among %d choices", category, len(o.Options))
	}
}

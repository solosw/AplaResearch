package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/solosw/AplaResearch/plugins/gitforge/backend"
)

func TestRepositoryRoutingRPC(t *testing.T) {
	root := t.TempDir()
	p := launch(t, buildPlugin(t), t.TempDir(), root)
	discover := func() backend.RepositoryList {
		t.Helper()
		var result backend.RepositoryList
		if err := p.Call(t.Context(), "gitforge.repositories", struct{}{}, &result, nil); err != nil {
			t.Fatal(err)
		}
		return result
	}
	list := discover()
	if list.Root == "" || list.Repositories == nil || len(list.Repositories) > 0 || list.Truncated {
		t.Fatal(list)
	}
	if err := p.Call(t.Context(), "gitforge.repositories", map[string]string{"root": t.TempDir()}, nil, nil); err == nil {
		t.Fatal("accepted workspace override")
	}
	a, b := filepath.Join(list.Root, "a", "same"), filepath.Join(list.Root, "b", "same")
	for _, dir := range []string{a, b} {
		git(t, root, "init", "-q", dir)
		if err := os.WriteFile(filepath.Join(dir, "sample.txt"), []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := discover(); !slices.Equal(got.Repositories, []string{a, b}) {
		t.Fatal(got)
	}
	stage := func(path string) error {
		t.Helper()
		var r reply
		args := map[string]any{"command": "git_execute_action", "path": path, "action": map[string]string{"kind": "stage", "target": "sample.txt"}}
		if err := p.Call(t.Context(), "gitforge.call", args, &r, nil); err != nil {
			return err
		}
		var out strings.Builder
		for {
			data, err := base64.StdEncoding.DecodeString(r.Part)
			if err != nil {
				t.Fatal(err)
			}
			out.Write(data)
			if r.Done {
				break
			}
			request := r.ticket
			r = reply{}
			if err := p.Call(t.Context(), "gitforge.result", request, &r, nil); err != nil {
				return err
			}
		}
		var action backend.ActionEnvelope
		if err := json.Unmarshal([]byte(out.String()), &action); err != nil || !action.OK {
			t.Fatal(err, action.Message)
		}
		return nil
	}
	outside := checkout(t, "sample")
	if err := stage(outside); err == nil {
		t.Fatal("staged outside workspace")
	}
	if err := stage(b); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{a, b, outside} {
		staged := git(t, dir, "diff", "--name-only", "--cached")
		if (dir == b && staged != "sample.txt") || (dir != b && staged != "") {
			t.Fatalf("index %s: %q", dir, staged)
		}
	}
	if err := stage(a); err != nil {
		t.Fatal(err)
	}
	if got := git(t, a, "show", ":sample.txt"); got != a {
		t.Fatal(got)
	}
	if got := git(t, b, "show", ":sample.txt"); got != b {
		t.Fatal(got)
	}
}

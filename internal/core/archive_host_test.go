package core

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"aplaresearch/internal/link"
	"aplaresearch/internal/testplugin"
)

func TestArchiveSystemHostInfo(t *testing.T) {
	storageHome(t)
	ctx := t.Context()
	pkg := t.TempDir()
	testplugin.WriteSystem(t, pkg, "system")
	client, _ := startStorageCore(t)
	snap, err := client.UpdateArchive(ctx, link.Request{Op: "install"}, testplugin.Archive(t, pkg))
	if err != nil || len(snap.Plugins) != 1 || snap.Plugins[0].ID != "system" || snap.Plugins[0].Enabled || snap.Warning != "" {
		t.Fatalf("install: %+v, %v", snap, err)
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

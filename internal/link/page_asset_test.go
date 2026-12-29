package link

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestPageAssetStream(t *testing.T) {
	client, core := fakeCore(t)
	ctx := WithWorkspace(t.Context(), "workspace")
	const name = "dist/assets/chunk.js"
	if _, err := client.Update(ctx, Request{Op: PageAssetOp}); err == nil {
		t.Fatal("update accepted a resource stream")
	}
	for _, raw := range []string{"null", "-1", "16777217", "1.5", "{}", "10"} {
		stream, req, done := beginCall(t, core, func() error {
			data, err := client.PageAsset(ctx, "sample", "1", name)
			if data != nil {
				t.Error("returned an invalid resource")
			}
			return err
		})
		if req.Op != PageAssetOp || req.Path != name || req.ID != "sample" || req.PluginVersion != "1" || req.Workspace == nil || *req.Workspace != "workspace" || req.HostCalls {
			t.Fatalf("unexpected resource request %+v", req)
		}
		send(t, stream, Reply{Result: json.RawMessage(raw)})
		stream.Close()
		if err := <-done; err == nil {
			t.Fatal("accepted invalid size or truncated asset", raw)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, _, done := beginCall(t, core, func() error {
		_, err := client.PageAsset(ctx, "sample", "1", name)
		return err
	})
	send(t, stream, Reply{Result: json.RawMessage("1000")})
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not interrupt asset read")
	}
}

package link

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPeerClient(t *testing.T) {
	client, core := fakeCore(t)
	ctx := WithWorkspace(t.Context(), "bound")
	for _, op := range []string{"peer.open", "peer.attach"} {
		if _, err := client.Update(ctx, Request{Op: op}); err == nil {
			t.Fatal("Update accepted a long-lived request")
		}
	}
	for _, params := range []string{"{", "", strings.Repeat(" ", 2048) + `{"key":1}`, `{"value":"` + string([]byte{0xff}) + `"}`} {
		if _, err := client.OpenPeer(ctx, "demo", "1", json.RawMessage(params)); err == nil {
			t.Fatal("sent invalid request")
		}
	}
	stream, req, done := beginCall(t, core, func() error {
		conn, ticket, err := client.AttachPeer(ctx, "demo", "1")
		if conn != nil || ticket.Valid() {
			t.Error("invalid credentials returned to caller")
		}
		return err
	})
	if req.Op != "peer.attach" || req.ID != "demo" || req.PluginVersion != "1" || req.Workspace == nil || *req.Workspace != "bound" || req.HostCalls {
		t.Fatalf("unexpected attachment %+v", req)
	}
	send(t, stream, Reply{Result: json.RawMessage(`{"port":1234,"secret":"invalid"}`)})
	if err := <-done; err == nil {
		t.Fatal("accepted invalid ticket")
	}
}

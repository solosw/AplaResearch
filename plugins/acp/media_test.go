package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
)

func sampleMediaPNG(t *testing.T) imageAttachment {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 5, 5))); err != nil {
		t.Fatal(err)
	}
	return imageAttachment{"image/png", base64.StdEncoding.EncodeToString(b.Bytes())}
}

func TestMediaRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	pic := sampleMediaPNG(t)
	s := &session{profile: profile{Name: "Demo"}, actions: make(chan agentAction, 1), changed: make(chan struct{}), cancel: func() {}}
	c := &chat{workspace: work, running: s}
	got, err := c.call(t.Context(), "chat.send", params{Agent: s.profile, Text: "test", References: []string{"doc.md", "src/"}, Images: []imageAttachment{pic}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s.log != nil {
			s.add(event{Kind: "done", Text: "end_turn"})
		}
	}()
	reply := got.(map[string]any)
	images := reply["images"].([]mediaItem)
	if len(images) != 1 || images[0].ID == "" || images[0].Size == 0 {
		t.Fatal(reply)
	}
	send := updateStream(t)
	for _, e := range send("main", fmt.Sprintf(`{"sessionUpdate":"agent_message_chunk","content":[{"type":"text","text":"before"},{"type":"image","data":%q,"mimeType":"image/png"},{"type":"text","text":"after"},{"type":"resource_link","uri":"file:///work/demo%%20file.txt","size":12},{"type":"resource","resource":{"uri":"docs/demo.md","text":"line\npassword=mysecret"}}]}`, pic.Data)) {
		s.add(e)
	}
	s.add(event{Kind: "done", Text: "end_turn"})
	if s.dead || len(s.events) != 6 || s.events[1].image != nil || s.events[1].Kind != "media" || s.events[3].Media.Name != "demo file.txt" || s.events[3].Media.Size != 12 || !strings.Contains(s.events[4].Media.Text, "已隐藏") {
		t.Fatal(s.events)
	}
	thread := s.thread
	agentImage := s.events[1].Media.ID
	history, err := readChat(work, thread, 0)
	if err != nil {
		t.Fatal(err)
	}
	msgs := history.(map[string]any)["messages"].([]event)
	if len(msgs) != 6 || len(msgs[0].Images) != 1 || msgs[0].Images[0] != images[0] || len(msgs[0].References) != 2 || msgs[0].References[0] != "doc.md" || msgs[0].References[1] != "src/" || msgs[1].Text != "before" || msgs[2].Media.ID != agentImage || msgs[3].Text != "after" || msgs[4].Media.URI != "file:///work/demo%20file.txt" {
		t.Fatal(msgs)
	}
	for _, value := range []any{reply, s.events, history} {
		data, err := json.Marshal(value)
		if err != nil || bytes.Contains(data, []byte(pic.Data)) || bytes.Contains(data, []byte("mysecret")) {
			t.Fatal(err, "leaked media payload or secret")
		}
	}
	for _, id := range []string{images[0].ID, agentImage} {
		value, err := c.call(t.Context(), "chat.media", params{Thread: thread, ID: id})
		if err != nil || value != pic {
			t.Fatal(err, "image not found")
		}
		if _, err = readMedia(work, newThreadID(), id); err == nil {
			t.Fatal("cross-thread read")
		}
		if _, err = readMedia(t.TempDir(), thread, id); err == nil {
			t.Fatal("cross-workspace read")
		}
	}
	result, err := changeChat(work, params{ID: thread, Action: "fork"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = changeChat(work, params{ID: thread, Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	if _, err = readMedia(work, thread, agentImage); err == nil {
		t.Fatal("deleted owner")
	}
	if recovered, err := readMedia(work, result["id"], agentImage); err != nil || recovered != pic {
		t.Fatal("lost fork", err)
	}
	if _, err = changeChat(work, params{ID: result["id"], Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	db, err := historyDB(work)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM media_blobs").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestMediaLimits(t *testing.T) {
	t.Chdir(t.TempDir())
	work := t.TempDir()
	pic := sampleMediaPNG(t)
	if _, _, err := beginTurn(work, params{Images: []imageAttachment{pic, {MimeType: "image/jpeg", Data: pic.Data}}}); err == nil {
		t.Fatal("accepted forged mime type")
	}
	db, err := historyDB(work)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM media_blobs").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed turn leaked blobs")
	}
	for _, bad := range []string{"../key", "file://server/share/key", "file:///tmp/../key", "file:///tmp/%00k", "file:///tmp/k?password=data", "https://site/pic.png", "data:image/svg+xml;base64,AAA", "//host/share", "javascript:alert(1)"} {
		if uri, _ := localMediaURI(bad); uri != "" {
			t.Fatal(bad)
		}
	}
	send := updateStream(t)
	tool := fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"t","content":[{"type":"content","content":{"type":"resource","resource":{"uri":"file:///tmp/demo.png","mimeType":"image/png","blob":%q}}}]}`, pic.Data)
	if events := send("main", tool); len(events) != 2 || events[1].Media.ID == "" || events[1].Media.Name != "demo.png" {
		t.Fatal(events)
	}
	const imageUpdate = `{"sessionUpdate":"agent_message_chunk","content":{"type":"image","mimeType":"image/png","data":%q}}`
	if len(send("other", fmt.Sprintf(imageUpdate, pic.Data))) != 0 {
		t.Fatal("foreign image")
	}
	for _, data := range []string{"not-a-png", strings.Repeat("A", maxImageData+4)} {
		events := send("main", fmt.Sprintf(imageUpdate, data))
		if len(events) != 1 || events[0].Media.ID != "" || events[0].image != nil {
			t.Fatal("unverified inline data")
		}
	}
	send = updateStream(t)
	for i := range 34 {
		events := send("main", fmt.Sprintf(imageUpdate, pic.Data))
		if i >= 32 {
			if len(events) != 0 {
				t.Fatal("turn quota exceeded")
			}
			continue
		}
		if len(events) != 1 || (events[0].Media.ID != "") != (i < 8) {
			t.Fatal("image quota", i)
		}
	}
}

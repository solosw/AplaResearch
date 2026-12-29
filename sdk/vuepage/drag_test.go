package vuepage

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDragStream(t *testing.T) {
	p, err := Open(component, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetDragRegion("left")
	for _, url := range []string{p.URL(), p.DragURL()} {
		html := check(t, request(t, "GET", url, ""), 200)
		if strings.Contains(html, p.drag.key) || !strings.Contains(html, `name="apla-drag-region" content="left"`) {
			t.Fatal("invalid drag metadata")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	read := func(in *bufio.Reader, prefix string) {
		t.Helper()
		line, err := in.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, prefix) {
			t.Fatalf("want %q, got %q (%v)", prefix, line, err)
		}
	}
	connect := func(path string) *bufio.Reader {
		t.Helper()
		resp, err := http.DefaultClient.Do(request(t, "GET", p.URL()+path, "").WithContext(ctx))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		in := bufio.NewReader(resp.Body)
		read(in, "data: ")
		read(in, "\n")
		return in
	}
	browser := connect("theme")
	url := "theme-" + p.drag.key
	bad := request(t, "GET", p.URL()+url, "")
	bad.Header.Set("Origin", "null")
	check(t, bad, 403)
	check(t, request(t, "GET", p.URL()+url+"x", ""), 404)
	drop := json.RawMessage(`{"phase":"drop","source":"workspace"}`)
	if p.HasDragHandler() || p.SendDrag(drop) {
		t.Fatal("ordinary browser registered a drag listener")
	}
	first := connect(url)
	if !p.HasDragHandler() || !p.SendDrag(drop) {
		t.Fatal("missing live registration")
	}
	read(first, "event: drag\n")
	read(first, "data: "+string(drop))
	read(first, "\n")
	second := connect(url)
	if !p.SendDrag(json.RawMessage(`{"phase":"cancel"}`)) {
		t.Fatal("failed after reconnect")
	}
	read(second, "event: drag\n")
	read(second, "data: {\"phase\":\"cancel\"}")
	p.SetTheme(NewTheme("vs-dark", nil))
	read(first, "data: ")
	read(browser, "data: ")
	p.Close()
	if p.HasDragHandler() || p.SendDrag(drop) {
		t.Fatal("drag listener survived page close")
	}
}

func TestDragBackpressure(t *testing.T) {
	p := &Page{drag: &dragFeed{}}
	first := p.drag.connect(t.Context())
	second := p.drag.connect(t.Context())
	p.drag.disconnect(first)
	for range 1024 {
		p.SendDrag(json.RawMessage(`{"phase":"over"}`))
	}
	if !p.SendDrag(json.RawMessage(`{"phase":"leave"}`)) || !p.SendDrag(json.RawMessage(`{"phase":"drop"}`)) {
		t.Fatal("lost terminal events behind pointer moves")
	}
	if len(first) != 0 || len(second) != 10 {
		t.Fatal("invalid drag queue")
	}
	p.drag.disconnect(second)
	if p.HasDragHandler() {
		t.Fatal("drag listener survived unsubscribe")
	}
}

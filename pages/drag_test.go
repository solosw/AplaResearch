package pages

import (
	"bufio"
	"encoding/json"
	"image"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"aplaresearch/internal/link"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// Native callbacks run on the window thread. Gio may need that thread back
// before it can finish a wakeup, even when no frames are being drawn.
func TestNativeDragCallbackReturnsBeforeWakeup(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	wake := make(chan struct{}, 4)
	d := &Desktop{invalidate: func() { wake <- struct{}{}; <-release }}
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		for _, phase := range []string{"enter", "over", "over", "drop"} {
			d.queueNativeDrag(phase, 1, 2, nil)
		}
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("native drag callback blocked on window invalidation")
	}
	select {
	case <-wake:
	case <-time.After(time.Second):
		t.Fatal("missing drag wakeup")
	}
	if q := d.drag.queue; len(q) != 3 || q[0].phase != "enter" || q[1].phase != "over" || q[2].phase != "drop" {
		t.Fatal(q)
	}
}

func TestDragRegions(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	var seen []string
	for _, r := range []UIRegion{UILeft, UITab, UIRight} {
		item := UIItem{ID: string(r), Title: "test", Text: "receiver", OnDrag: func(e DragEvent) bool {
			if e.Region != dragRegion(r) || e.Source != "system" || e.X < 0 || e.Y < 0 || !slices.Contains(e.Types, "Files") || len(e.Items) != 0 {
				t.Fatal(e)
			}
			seen = append(seen, e.Region+"/"+e.Phase)
			return r != UIRight
		}}
		if err := d.RegisterUI("test", r, item); err != nil {
			t.Fatal(err)
		}
		if err := d.OpenUI("test", item.ID); err != nil {
			t.Fatal(err)
		}
	}
	var ops op.Ops
	var router input.Router
	draw := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Source: router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(image.Pt(2800, 1400))})
		router.Frame(&ops)
	}
	draw()
	for _, x := range []int{120, 140, 1200, 2600} {
		d.queueNativeDrag("over", x, 500, nil)
		draw()
	}
	d.queueNativeDrag("drop", 2600, 500, []string{"/unwanted"})
	draw()
	want := []string{"left/enter", "left/over", "left/leave", "center/enter", "center/leave", "right/enter", "right/over", "right/cancel"}
	if !slices.Equal(seen, want) || d.drag.pending != nil || len(d.notices.history) != 0 {
		t.Fatalf("events %v", seen)
	}
	d.queueNativeDrag("enter", 120, 500, nil)
	draw()
	d.CloseUI("test", "left")
	draw()
	if d.leftPanel != "" || seen[len(seen)-1] != "left/cancel" {
		t.Fatal(seen)
	}
	d.show("apla.settings")
	d.queueNativeDrag("enter", 1200, 500, nil)
	draw()
	if d.drag.target.entry != nil {
		t.Fatal("settings accepted drag")
	}
}

func TestDragVueRegions(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	snap := &link.Snapshot{Root: "/root", Workspace: "/a", OpenWorkspaces: []string{"/a", "/b"}, Plugins: []link.Plugin{{ID: "test", Enabled: true, Protocol: "jsonrpc"}}}
	c := desktopCore(t)
	d.attach("本机", c, snap)
	w := d.active
	var ops op.Ops
	draw := func() {
		ops.Reset()
		d.Layout(C{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1400, 700))})
	}
	for _, r := range []UIRegion{UILeft, UITab, UIRight} {
		reg := &pageRegistration{ID: string(r), Title: "test", Region: r, Open: true, Entry: "test.js", Source: "export default {template:'<div/>'}"}
		_, err := d.handleUI(w, "test", registerPage, &uiRequest{UIItem: UIItem{ID: string(r), Title: "test"}, page: reg})
		if err != nil {
			t.Fatal(err)
		}
	}
	draw()
	bounds := vueBounds(C{Ops: &ops})
	for _, r := range []UIRegion{UILeft, UITab, UIRight} {
		e := d.uiEntry(uiKey(w, "test", string(r)))
		if e == nil || !d.pageVisible(e) || bounds[r].Empty() || e.page.server == nil {
			t.Fatalf("missing region %s %v", r, bounds)
		}
		p := e.page.server
		url := strings.Replace(p.DragURL(), "/embed-", "/theme-", 1)
		client := http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || !p.HasDragHandler() {
			t.Fatal(resp.Status)
		}
		pos := bounds[r].Min.Add(image.Pt(8, 10))
		d.queueNativeDrag("enter", pos.X, pos.Y, nil)
		draw()
		if d.drag.target.server != p {
			t.Fatalf("misdirected %s", r)
		}
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() && scanner.Text() != "event: drag" {
		}
		var event DragEvent
		if !scanner.Scan() || json.Unmarshal([]byte(strings.TrimPrefix(scanner.Text(), "data: ")), &event) != nil || event.Phase != "enter" || event.Region != dragRegion(r) || event.X != 8 || event.Y != 10 {
			t.Fatalf("wrong event %v %v", event, scanner.Err())
		}
	}
	d.display(d.connectionFor(c), d.sessionFor(c, "/b"))
	draw()
	if d.drag.target.entry != nil || d.leftPanel != "" {
		t.Fatal("drag crossed workspace")
	}
	d.display(d.connectionFor(c), w)
	draw()
	if d.leftPanel != uiKey(w, "test", "left") {
		t.Fatal("lost left selection")
	}
}

func dragFileRow(t *testing.T, d *Desktop, router *input.Router, draw func(), await func(string, func() bool), rect image.Rectangle, name string) {
	t.Helper()
	var received DragEvent
	item := UIItem{ID: "drop", Title: "drop", Text: "test", OnDrag: func(event DragEvent) bool { received = event; return true }}
	if err := d.RegisterUI("another", UILeft, item); err != nil {
		t.Fatal(err)
	}
	if err := d.OpenUI("another", item.ID); err != nil {
		t.Fatal(err)
	}
	defer d.UnregisterUI("another", item.ID)
	draw()
	draw()
	send := func(kind pointer.Kind, x, y int, buttons pointer.Buttons) {
		router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: buttons, Position: f32.Pt(float32(x), float32(y))})
		draw()
	}
	send(pointer.Press, rect.Min.X+32, rect.Min.Y+10, pointer.ButtonPrimary)
	if d.drag.path != name {
		t.Fatalf("row did not capture %q: %q", name, d.drag.path)
	}
	send(pointer.Move, 140, 140, pointer.ButtonPrimary)
	if received.Phase != "enter" {
		t.Fatalf("missing hover: %+v dragging=%v", received, d.drag.dragging)
	}
	send(pointer.Release, 140, 140, 0)
	await("files.identify", func() bool { return d.drag.pending == nil })
	if received.Phase != "drop" || received.Source != "workspace" || len(received.Items) != 1 || received.Items[0].Path != name || received.Items[0].Kind != "file" || received.Items[0].Size == 0 {
		t.Fatal(received)
	}
	abs := filepath.Join(d.active.path, name)
	d.queueNativeDrag("drop", 140, 140, []string{abs})
	draw()
	await("system drop", func() bool { return d.drag.pending == nil })
	if received.Phase != "drop" || received.Source != "system" || len(received.Items) != 1 || received.Items[0].Path != name {
		t.Fatal(received)
	}
	d.queueNativeDrag("drop", 140, 140, []string{abs})
	draw()
	d.CloseUI("another", item.ID)
	await("hidden drop", func() bool { return d.drag.pending == nil })
	if received.Phase != "cancel" || len(received.Items) != 0 {
		t.Fatal(received)
	}
}

package pages

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strconv"
	"strings"
	"testing"

	"aplaresearch/internal/link"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestPluginIcon(t *testing.T) {
	setTestHome(t, t.TempDir())
	d := newDesktop(t.Context(), func() {})
	defer d.Close()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 32, 16))); err != nil {
		t.Fatal(err)
	}
	icon := base64.StdEncoding.EncodeToString(buf.Bytes())
	p := link.Plugin{ID: "demo", Icon: icon}
	var ops op.Ops
	g := C{Ops: &ops, Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Constraints{Max: image.Pt(640, 240)}}
	badge := d.pluginBadge(p)
	if len(d.pluginIcons.images) != 0 {
		t.Fatal("decoded a hidden card")
	}
	if size := badge(g).Size; size != image.Pt(84, 84) {
		t.Fatal(size)
	}
	cached := d.pluginIcons.images[icon]
	if cached.Size() != image.Pt(32, 16) {
		t.Fatal("missing PNG")
	}
	for _, bad := range []string{"", "!", "YWJjZA==", strings.Repeat("A", 1<<16)} {
		if d.pluginIcons.widget(bad, 16, nil) != nil {
			t.Fatal("invalid icon rendered")
		}
	}
	d.plugins = []link.Plugin{p}
	w := new(workspaceSession)
	w.uiSources.Store(&uiSources{"demo": {ID: "demo", Icon: "remote"}})
	if d.pluginIcon(w, p.ID) != "remote" || d.pluginIcon(nil, p.ID) != icon || d.pluginIcon(new(workspaceSession), p.ID) != "" {
		t.Fatal("icon followed the wrong host")
	}
	for _, region := range []UIRegion{UISidebar, UILeft, UITab, UIRight} {
		ops.Reset()
		e := &uiEntry{UIItem: UIItem{Title: "View"}, owner: p.ID, scope: "host", region: region, key: string(region)}
		var router input.Router
		g.Source = router.Source()
		d.uiButton(e, false)(g)
		router.Frame(g.Ops)
		var found bool
		for _, node := range router.AppendSemantics(nil) {
			if node.Desc.Description == "demo · View" && !node.Desc.Bounds.Empty() {
				found = true
			}
		}
		if !found || d.pluginIcons.images[icon] != cached {
			t.Fatalf("lost button semantics or decoded twice in %s", region)
		}
	}
	for i := range len(d.pluginIcons.keys) {
		d.pluginIcons.widget(strconv.Itoa(i), 15, nil)
	}
	if _, old := d.pluginIcons.images[icon]; old || len(d.pluginIcons.images) > len(d.pluginIcons.keys) {
		t.Fatal("cache exceeded its bounds")
	}
}

package nativevue

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"
)

func pictureURI(t *testing.T, kind string, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, w, h))
	var err error
	if kind == "png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}
func TestNativeImage(t *testing.T) {
	for _, kind := range []string{"jpeg", "png"} {
		t.Run(kind, func(t *testing.T) {
			var f viewFixture
			n := &Node{Tag: "img", ID: 1, Attr: map[string]string{"src": pictureURI(t, kind, 800, 400)}, Events: map[string]bool{"click": true, "load": true, "error": true}}
			root := &Node{ID: 2, Tag: "div", Style: map[string]string{"height": "100vh", "display": "grid", "place-items": "center"}, Children: []*Node{n}}
			f.draw(root)
			im := f.view.controls[1].image
			if im.drawn != image.Pt(400, 200) {
				t.Fatal(im.drawn)
			}
			src := im.op
			f.click(root, 100, 20)
			f.click(root, 100, 210)
			if !slices.Equal(f.events, []Event{{ID: 1, Type: "load"}, {ID: 1, Type: "click", X: .25, Y: .75}}) {
				t.Fatal(f.events)
			}
			if im.op != src {
				t.Fatal("image decoded twice")
			}
			n.Attr["src"] = "data:image/png;base64,broken"
			f.draw(root)
			f.draw(root)
			if len(f.events) != 3 || f.events[2].Type != "error" || im.op.Size().X != 0 {
				t.Fatal(f.events)
			}
		})
	}
}
func TestNativeImageLimits(t *testing.T) {
	for _, source := range []string{"file:///tmp/sample.png", "data:image/svg+xml;base64,AAAAAAAA", pictureURI(t, "png", 8193, 1), pictureURI(t, "jpeg", 41, 101), strings.Repeat("x", maxImageSource+1)} {
		if decodePicture(source, 4000).Size() != (image.Point{}) {
			t.Fatal("unexpected image accepted")
		}
	}
}

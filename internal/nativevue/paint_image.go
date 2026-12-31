package nativevue

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// Limit decoded pixels in addition to encoded bytes. Small PNGs can expand
// into images many orders of magnitude larger than their encoded size.
const (
	maxImageSource = 8 << 20
	maxImagePixels = 8 << 20
	maxViewPixels  = 16 << 20
	maxViewSources = 16 << 20
)

type imageState struct {
	source string
	op     paint.ImageOp
	target gesture.Click
	drawn  image.Point
}

func decodePicture(source string, budget int) paint.ImageOp {
	if len(source) > maxImageSource || budget <= 0 {
		return paint.ImageOp{}
	}
	mime, encoded, _ := strings.Cut(source, ",")
	inspect, decode := png.DecodeConfig, png.Decode
	switch mime {
	case "data:image/png;base64":
	case "data:image/jpeg;base64":
		inspect, decode = jpeg.DecodeConfig, jpeg.Decode
	default:
		return paint.ImageOp{}
	}
	b, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return paint.ImageOp{}
	}
	cfg, err := inspect(bytes.NewReader(b))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > min(maxImagePixels, budget) {
		return paint.ImageOp{}
	}
	img, err := decode(bytes.NewReader(b))
	if err != nil {
		return paint.ImageOp{}
	}
	return paint.NewImageOp(img)
}

func (s *scene) picture(g layout.Context, n *Node, fg color.NRGBA) layout.Dimensions {
	c := s.state(n)
	source := n.Attr["src"]
	if len(source) > maxImageSource || len(source) > maxViewSources-s.imageBytes {
		source = ""
	}
	s.imageBytes += len(source)
	if c.image == nil {
		c.image = new(imageState)
	}
	im := c.image
	if im.source != source {
		im.source = source
		im.op = decodePicture(source, maxViewPixels-s.imagePixels)
		event := "load"
		if im.op.Size().X == 0 {
			event = "error"
		}
		if n.Events[event] {
			s.send(Event{ID: n.ID, Type: event})
		}
	}
	size := im.op.Size()
	if size.X == 0 || size.X*size.Y > maxViewPixels-s.imagePixels {
		im.op = paint.ImageOp{}
		im.drawn = image.Point{}
		return s.label(g, n, fg, n.Attr["alt"], false)
	}
	s.imagePixels += size.X * size.Y
	return layout.Center.Layout(g, func(g layout.Context) layout.Dimensions {
		w := cssDP(n.Style["width"], cssDP(n.Style["max-width"], 0))
		h := cssDP(n.Style["height"], cssDP(n.Style["max-height"], 0))
		if w > 0 {
			g.Constraints.Max.X = min(g.Constraints.Max.X, g.Dp(w))
		}
		if h > 0 {
			g.Constraints.Max.Y = min(g.Constraints.Max.Y, g.Dp(h))
		}
		dim := widget.Image{Src: im.op, Fit: widget.ScaleDown}.Layout(g)
		if n.Events["click"] && g.Enabled() {
			for {
				ev, ok := im.target.Update(g.Source)
				if !ok {
					break
				}
				// Input coordinates belong to the previous frame, even after a resize.
				if ev.Kind == gesture.KindClick && ev.Position.In(image.Rectangle{Max: im.drawn}) {
					s.send(Event{ID: n.ID, Type: "click", X: float64(ev.Position.X) / float64(im.drawn.X), Y: float64(ev.Position.Y) / float64(im.drawn.Y)})
				}
			}
			defer clip.Rect(image.Rectangle{Max: dim.Size}).Push(g.Ops).Pop()
			im.target.Add(g.Ops)
			pointer.CursorPointer.Add(g.Ops)
		}
		im.drawn = dim.Size
		return dim
	})
}

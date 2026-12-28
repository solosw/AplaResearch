package pages

import (
	"encoding/base64"
	"image"

	"aplaresearch/internal/link"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// A folder menu can belong to a different core than the active tab.
func (d *Desktop) pluginIcon(w *workspaceSession, id string) string {
	if w == nil {
		return installedPlugin(d.plugins, id).Icon
	}
	if src := w.uiSources.Load(); src != nil && (*src)[id] != nil {
		return (*src)[id].Icon
	}
	return ""
}

// One cache per window. Key on the PNG rather than plugin ID so replacing an
// installation or switching between hosts cannot reuse another plugin's icon.
type pluginIconCache struct {
	images map[string]paint.ImageOp
	keys   [64]string
	next   int
}

func (c *pluginIconCache) widget(encoded string, size unit.Dp, fallback W) W {
	if encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(link.MaxPluginIconSize) {
		return fallback
	}
	src, ok := c.images[encoded]
	if !ok {
		if data, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			if img, err := link.DecodePluginIcon(data); err == nil {
				src = paint.NewImageOp(img)
			}
		}
		// Cache malformed images too, to avoid decoding them on every frame.
		if c.images == nil {
			c.images = make(map[string]paint.ImageOp)
		}
		delete(c.images, c.keys[c.next])
		c.keys[c.next], c.images[encoded] = encoded, src
		c.next = (c.next + 1) % len(c.keys)
	}
	if src.Size().X == 0 {
		return fallback
	}
	return func(g C) D {
		edge := min(g.Dp(size), g.Constraints.Max.X, g.Constraints.Max.Y)
		g.Constraints = layout.Exact(image.Pt(edge, edge))
		return widget.Image{Src: src, Fit: widget.Contain, Position: layout.Center}.Layout(g)
	}
}

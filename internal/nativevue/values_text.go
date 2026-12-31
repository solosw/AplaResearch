package nativevue

import (
	"math"
	"strings"

	"gioui.org/font"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func (s *scene) textRem() unit.Dp {
	if s.rem > 0 {
		return s.rem
	}
	if s.theme.TextSize > 0 {
		return unit.Dp(s.theme.TextSize)
	}
	return 14
}

func (s *scene) styleLabel(n *Node, l *material.LabelStyle) {
	st := n.Style
	rem := s.textRem()
	size := unit.Dp(l.TextSize)
	if h, ok := parseValue(st["line-height"], size, -1, -1, rem, size); ok && h.v > 0 {
		if !h.length {
			h.v *= float64(size)
		}
		l.LineHeight = unit.Sp(max(1, min(512, h.v)))
		l.LineHeightScale = 1
	}
	switch st["font-weight"] {
	case "bold", "bolder":
		l.Font.Weight = font.Bold
	case "lighter":
		l.Font.Weight = font.Light
	case "normal":
		l.Font.Weight = font.Normal
	default:
		if w, ok := parseValue(st["font-weight"], -1, -1, -1, rem, size); ok && !w.length && w.v >= 1 && w.v <= 1000 {
			// Gio names only weights at the hundred boundaries.
			l.Font.Weight = font.Weight(max(1, min(9, math.Round(w.v/100)))*100 - 400)
		} else if n.Tag == "b" || n.Tag == "strong" || n.Tag == "h1" || n.Tag == "h2" || n.Tag == "h3" {
			l.Font.Weight = font.Bold
		}
	}
	if f := st["font-style"]; f == "italic" || f == "oblique" || f == "" && (n.Tag == "i" || n.Tag == "em") {
		l.Font.Style = font.Italic
	}
	family := st["font-family"]
	if family == "" && (n.Tag == "code" || n.Tag == "pre") {
		family = "monospace"
	}
	if family != "" && len(family) <= 512 {
		first, _, _ := strings.Cut(family, ",")
		switch strings.TrimSpace(first) {
		case "system-ui", "sans-serif", "-apple-system":
			// Keep the application's configured UI face.
		default:
			l.Font.Typeface = font.Typeface(family)
			if s.View != nil && s.Fallback != "" {
				l.Font.Typeface += ", " + s.Fallback
			}
		}
	}
	if st["word-break"] == "break-all" {
		l.WrapPolicy = text.WrapGraphemes
	}
	if st["text-overflow"] == "ellipsis" {
		l.Truncator = "…"
	}
	if st["text-transform"] == "uppercase" {
		l.Text = strings.ToUpper(l.Text)
	} else if st["text-transform"] == "lowercase" {
		l.Text = strings.ToLower(l.Text)
	}
}

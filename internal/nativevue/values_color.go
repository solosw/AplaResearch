package nativevue

import (
	"image/color"
	"math"
	"strconv"
	"strings"
)

func cssColor(value string, current, fallback color.NRGBA) color.NRGBA {
	if value == "" || len(value) > 2048 {
		return fallback
	}
	c, ok := parseColor(strings.TrimSpace(value), current, 0)
	if !ok {
		return fallback
	}
	return c
}

func parseColor(v string, current color.NRGBA, depth int) (color.NRGBA, bool) {
	if depth > 8 {
		return color.NRGBA{}, false
	}
	switch v {
	case "currentColor", "currentcolor":
		return current, true
	case "transparent", "none":
		return color.NRGBA{}, true
	case "black":
		return color.NRGBA{A: 255}, true
	case "white":
		return color.NRGBA{255, 255, 255, 255}, true
	case "red":
		return color.NRGBA{R: 255, A: 255}, true
	}
	if raw, ok := strings.CutPrefix(v, "#"); ok {
		x, err := strconv.ParseUint(raw, 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		switch len(raw) {
		case 3, 4:
			if len(raw) == 3 {
				x = x<<4 | 15
			}
			return color.NRGBA{uint8(x>>12) * 17, uint8(x>>8&15) * 17, uint8(x>>4&15) * 17, uint8(x&15) * 17}, true
		case 6, 8:
			if len(raw) == 6 {
				x = x<<8 | 255
			}
			return color.NRGBA{uint8(x >> 24), uint8(x >> 16), uint8(x >> 8), uint8(x)}, true
		}
	}
	if !strings.HasSuffix(v, ")") {
		return color.NRGBA{}, false
	}
	fn, args, _ := strings.Cut(v[:len(v)-1], "(")
	switch fn {
	case "rgb", "rgba":
		parts := strings.FieldsFunc(args, func(r rune) bool { return r == ',' || r == ' ' || r == '/' || r == '\t' })
		if len(parts) != 3 && len(parts) != 4 {
			return color.NRGBA{}, false
		}
		rgba := [4]uint8{0, 0, 0, 255}
		for i, p := range parts {
			raw, percent := strings.CutSuffix(p, "%")
			x, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(x) || math.IsInf(x, 0) {
				return color.NRGBA{}, false
			}
			if percent {
				x = x * 255 / 100
			} else if i == 3 {
				x *= 255
			}
			rgba[i] = uint8(math.Round(max(0, min(x, 255))))
		}
		return color.NRGBA{rgba[0], rgba[1], rgba[2], rgba[3]}, true
	case "color-mix":
		space, rest, ok := strings.Cut(args, ",")
		if !ok || strings.TrimSpace(space) != "in srgb" {
			return color.NRGBA{}, false
		}
		split := cssBreak(rest, ",")
		if split == len(rest) {
			return color.NRGBA{}, false
		}
		stop := func(s string) (color.NRGBA, float64, bool) {
			s = strings.TrimSpace(s)
			weight := -1.0
			if strings.HasSuffix(s, "%") {
				i := strings.LastIndexAny(s, " \n\r\t")
				if i < 0 {
					return color.NRGBA{}, 0, false
				}
				w, err := strconv.ParseFloat(s[i+1:len(s)-1], 64)
				if err != nil || !(w >= 0 && w <= 100) {
					return color.NRGBA{}, 0, false
				}
				weight = w / 100
				s = strings.TrimSpace(s[:i])
			}
			c, ok := parseColor(s, current, depth+1)
			return c, weight, ok
		}
		a, x, oka := stop(rest[:split])
		b, y, okb := stop(rest[split+1:])
		if !oka || !okb {
			return color.NRGBA{}, false
		}
		if x < 0 && y < 0 {
			x, y = .5, .5
		} else if x < 0 {
			x = 1 - y
		} else if y < 0 {
			y = 1 - x
		}
		sum := x + y
		if sum == 0 {
			return color.NRGBA{}, false
		}
		// Interpolate premultiplied channels. A combined weight below 100%
		// scales alpha without darkening the resulting color.
		x *= float64(a.A)
		y *= float64(b.A)
		if x+y == 0 {
			return color.NRGBA{}, true
		}
		mix := func(l, r uint8) uint8 { return uint8(math.Round((float64(l)*x + float64(r)*y) / (x + y))) }
		return color.NRGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), uint8(math.Round((x + y) / max(1, sum)))}, true
	}
	return color.NRGBA{}, false
}

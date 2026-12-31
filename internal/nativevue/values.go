package nativevue

import (
	"math"
	"strconv"
	"strings"

	"gioui.org/unit"
)

// Negative bases mean the caller has no containing block or viewport yet.
func cssLength(value string, basis, viewportW, viewportH, rem, fallback unit.Dp) unit.Dp {
	x, ok := parseValue(value, basis, viewportW, viewportH, rem, rem)
	if !ok || x.v < 0 {
		return fallback
	}
	return unit.Dp(min(x.v, 65536))
}

// Retain the distinction between numbers and lengths for multiplication and
// for unitless line-height. All lengths use logical pixels before Gio scaling.
type cssNumber struct {
	v      float64
	length bool
}

type valueParser struct {
	s                             string
	basis, width, height, rem, em unit.Dp
	remaining                     int
}

func parseValue(s string, basis, w, h, rem, em unit.Dp) (cssNumber, bool) {
	if len(s) == 0 || len(s) > 2048 {
		return cssNumber{}, false
	}
	p := valueParser{strings.TrimSpace(s), basis, w, h, rem, em, 128}
	x, ok := p.atom(0)
	return x, ok && p.s == "" && !math.IsNaN(x.v) && !math.IsInf(x.v, 0)
}

func (p *valueParser) take(token string) bool {
	if !strings.HasPrefix(p.s, token) {
		return false
	}
	p.s = strings.TrimLeft(p.s[len(token):], " \n\r\t")
	return true
}

func (p *valueParser) atom(depth int) (cssNumber, bool) {
	p.remaining--
	if p.remaining < 0 || depth > 16 || len(p.s) == 0 {
		return cssNumber{}, false
	}
	for _, fn := range []string{"calc(", "min(", "max(", "clamp(", "("} {
		if !p.take(fn) {
			continue
		}
		x, ok := p.expr(depth+1, 0)
		if !ok {
			return cssNumber{}, false
		}
		switch fn {
		case "min(", "max(":
			for p.take(",") {
				y, ok := p.expr(depth+1, 0)
				if !ok || x.length != y.length {
					return cssNumber{}, false
				}
				if fn == "min(" {
					x.v = min(x.v, y.v)
				} else {
					x.v = max(x.v, y.v)
				}
			}
		case "clamp(":
			if !p.take(",") {
				return cssNumber{}, false
			}
			y, ok := p.expr(depth+1, 0)
			if !ok || x.length != y.length || !p.take(",") {
				return cssNumber{}, false
			}
			z, ok := p.expr(depth+1, 0)
			if !ok || x.length != z.length {
				return cssNumber{}, false
			}
			x.v = max(x.v, min(y.v, z.v))
		}
		return x, p.take(")")
	}
	i := 0
	if p.s[0] == '-' || p.s[0] == '+' {
		i++
	}
	for i < len(p.s) && (p.s[i] >= '0' && p.s[i] <= '9' || p.s[i] == '.') {
		i++
	}
	v, err := strconv.ParseFloat(p.s[:i], 64)
	if err != nil || math.Abs(v) > 1e9 {
		return cssNumber{}, false
	}
	p.s = p.s[i:]
	var scale unit.Dp
	switch {
	case p.take("px"):
		scale = 1
	case p.take("rem"):
		scale = p.rem
	case p.take("em"):
		scale = p.em
	case p.take("ch"):
		scale = .6 * p.em
	case p.take("%"):
		scale = p.basis
		v /= 100
	case p.take("vw"):
		scale = p.width
		v /= 100
	case p.take("vh"):
		scale = p.height
		v /= 100
	default:
		p.s = strings.TrimLeft(p.s, " \n\r\t")
		return cssNumber{v, false}, true
	}
	return cssNumber{v * float64(scale), true}, scale >= 0
}

func (p *valueParser) expr(depth, precedence int) (cssNumber, bool) {
	x, ok := p.atom(depth)
	for ok && len(p.s) > 0 {
		op := p.s[0]
		level := 1
		switch op {
		case '*', '/':
			level = 2
		case '+', '-':
		default:
			return x, true
		}
		if level <= precedence {
			break
		}
		p.s = strings.TrimLeft(p.s[1:], " \n\r\t")
		y, valid := p.expr(depth, level)
		if !valid {
			return cssNumber{}, false
		}
		switch op {
		case '+', '-':
			if x.length != y.length {
				return cssNumber{}, false
			}
			if op == '+' {
				x.v += y.v
			} else {
				x.v -= y.v
			}
		case '*':
			if x.length && y.length {
				return cssNumber{}, false
			}
			x.v *= y.v
			x.length = x.length || y.length
		case '/':
			if y.v == 0 || y.length {
				return cssNumber{}, false
			}
			x.v /= y.v
		}
		if math.Abs(x.v) > 1e12 {
			return cssNumber{}, false
		}
	}
	return x, ok
}

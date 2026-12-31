package nativevue

import (
	"math"
	"strconv"
	"strings"

	"gioui.org/f32"
	"gioui.org/op/clip"
)

// SVG numbers may be separated by just a sign or a second decimal point.
type svgReader string

func (r *svgReader) skip() {
	*r = svgReader(strings.TrimLeft(string(*r), " ,\n\t\r"))
}

func (r *svgReader) number() (float32, bool) {
	r.skip()
	s := string(*r)
	i := 0
	if len(s) > 0 && (s[0] == '-' || s[0] == '+') {
		i++
	}
	dot := false
	for i < len(s) {
		if s[i] == '.' && !dot {
			dot = true
		} else if s[i] < '0' || s[i] > '9' {
			break
		}
		i++
	}
	if i == 0 || i > 24 {
		return 0, false
	}
	n, err := strconv.ParseFloat(s[:i], 32)
	*r = svgReader(s[i:])
	return float32(n), err == nil && math.Abs(n) <= 4096
}

// The icons use circular arcs. Convert SVG endpoint flags into Gio's center
// and signed angle, expanding a small radius to span the chord as SVG requires.
func svgArc(p *clip.Path, to f32.Point, radius float32, large, sweep bool) {
	from := p.Pos()
	d := to.Sub(from)
	length := math.Hypot(float64(d.X), float64(d.Y))
	if length == 0 || radius == 0 {
		p.LineTo(to)
		return
	}
	r := max(float64(radius), length/2)
	h := math.Sqrt(max(0, r*r-length*length/4)) / length
	if large == sweep {
		h = -h
	}
	center := from.Add(to).Mul(.5).Add(f32.Pt(-d.Y, d.X).Mul(float32(h)))
	angle := 2 * math.Asin(length/(2*r))
	if large {
		angle = 2*math.Pi - angle
	}
	if !sweep {
		angle = -angle
	}
	p.ArcTo(center, center, float32(angle))
}

// Decode only local geometry. The budget is shared by all paths in an icon.
func svgPath(p *clip.Path, data string, budget *int) bool {
	if len(data) > 4096 {
		return false
	}
	r := svgReader(data)
	var cmd, previous byte
	var lastControl f32.Point
	var moved, drawn bool
	for {
		r.skip()
		if len(r) == 0 {
			return drawn
		}
		if *budget <= 0 {
			return false
		}
		*budget--
		if c := r[0]; c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			cmd, r = c, r[1:]
		}
		op := cmd &^ 32
		if !moved && op != 'M' {
			return false
		}
		var count int
		switch op {
		case 'Z':
			previous = op
			p.Close()
			cmd = 0
			continue
		case 'H', 'V':
			count = 1
		case 'M', 'L':
			count = 2
		case 'Q', 'S':
			count = 4
		case 'C':
			count = 6
		case 'A':
			count = 7
		default:
			return false
		}
		var v [7]float32
		for i := range count {
			x, ok := r.number()
			if !ok {
				return false
			}
			v[i] = x
		}
		from := p.Pos()
		var base f32.Point
		if cmd >= 'a' {
			base = from
		}
		point := func(i int) f32.Point { return base.Add(f32.Pt(v[i], v[i+1])) }
		switch op {
		case 'M':
			p.MoveTo(point(0))
			previous = op
			moved = true
			cmd = 'L' | (cmd & 32)
			continue
		case 'L':
			p.LineTo(point(0))
		case 'H':
			p.LineTo(f32.Pt(base.X+v[0], from.Y))
		case 'V':
			p.LineTo(f32.Pt(from.X, base.Y+v[0]))
		case 'Q':
			p.QuadTo(point(0), point(2))
		case 'C':
			lastControl = point(2)
			p.CubeTo(point(0), lastControl, point(4))
		case 'S':
			first := from
			if previous == 'C' || previous == 'S' {
				first = from.Mul(2).Sub(lastControl)
			}
			lastControl = point(0)
			p.CubeTo(first, lastControl, point(2))
		case 'A':
			if v[0] < 0 || v[0] != v[1] || v[3] != 0 && v[3] != 1 || v[4] != 0 && v[4] != 1 {
				return false
			}
			svgArc(p, point(5), v[0], v[3] == 1, v[4] == 1)
		}
		previous = op
		drawn = drawn || p.Pos() != from || op == 'Q' || op == 'C' || op == 'S'
	}
}

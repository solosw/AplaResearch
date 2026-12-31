package nativevue

import (
	"regexp"
	"strconv"
	"strings"
)

// The native renderer accepts a subset of CSS. Reject an unsupported selector
// as a unit: treating e.g. button:hover as button changes the idle state.
type cssPart struct {
	tag, id             string
	classes             []string
	attrs               []cssAttribute
	direct, root, empty bool
	position, states    uint8
	groups              []cssGroup
}
type cssAttribute struct {
	name, op, value string
	fold            bool
}
type cssGroup struct {
	negate  bool
	choices []cssPart
}

const (
	cssIdle uint8 = 1 << iota
	cssHover
	cssFocus
	cssParentHover
	cssAll = cssIdle | cssHover | cssFocus | cssParentHover
)
const (
	cssFirst uint8 = 1 << iota
	cssLast
	cssFirstType
	cssLastType
)

type cssElement struct {
	*Node
	position uint8
}

type cssRule struct {
	parts    []cssPart
	props    []cssProperty
	priority uint64
	before   bool
}
type cssProperty struct {
	name, value string
	important   bool
}

type cssSheet struct {
	rules         map[string][]cssRule
	count         int
	positions     uint8
	width, height int
	// Bound combined selector checks, matched declarations and expanded
	// variable data across a document, not just each individual rule.
	checks, expansion int
}

var (
	cssComments = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssSize     = regexp.MustCompile(`^\(\s*(max|min)-(width|height)\s*:\s*([0-9]+)px\s*\)$`)
	cssIdent    = regexp.MustCompile(`^[a-zA-Z0-9_-]+`)
	cssAttr     = regexp.MustCompile(`^\[\s*([\w-]+)\s*(?:([~|^$*]?=)\s*("[^"]*"|'[^']*'|[\w-]+)\s*([iIsS]?)\s*)?\]`)
)

// cssBreak skips quoted strings and balanced delimiters in selectors, data
// URLs, nested functions and the bodies of unsupported at-rules.
func cssBreak(s string, stop string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if depth == 0 && strings.IndexByte(stop, c) >= 0 {
			return i
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		}
	}
	return len(s)
}

func cssProperties(s string, limit int) []cssProperty {
	var props []cssProperty
	for s != "" && len(props) < limit {
		end := cssBreak(s, ";")
		name, value, ok := strings.Cut(s[:end], ":")
		s = s[min(len(s), end+1):]
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || value == "" || len(name) > 128 || len(value) > 16384 {
			continue
		}
		if !strings.HasPrefix(name, "--") {
			name = strings.ToLower(name)
		}
		important := strings.HasSuffix(value, "!important")
		if important {
			value = strings.TrimSpace(strings.TrimSuffix(value, "!important"))
		}
		props = append(props, cssProperty{name, value, important})
	}
	return props
}

const (
	cssClassWeight uint64 = 1 << 24
	cssIDWeight    uint64 = 1 << 32
	cssInline      uint64 = 1 << 48
	cssImportant   uint64 = 1 << 49
)

func cssSelector(s string, nested bool) (parts []cssPart, weight uint64) {
	if len(s) > 512 {
		return nil, 0
	}
	for count := 0; s != ""; {
		part := cssPart{states: cssAll}
		if len(parts) > 0 && nested {
			return nil, 0
		}
		if s[0] == '>' && len(parts) > 0 {
			part.direct = true
			s = strings.TrimSpace(s[1:])
		}
		start := len(s)
		if strings.HasPrefix(s, "*") {
			s = s[1:]
		} else if tag := cssIdent.FindString(s); tag != "" {
			part.tag = strings.ToLower(tag)
			weight += 1 << 16
			s = s[len(tag):]
		}
		for s != "" && !strings.ContainsRune(" >\r\t\n", rune(s[0])) {
			count++
			if count > 32 {
				return nil, 0
			}
			prefix := s[0]
			if prefix == '[' {
				m := cssAttr.FindStringSubmatch(s)
				if m == nil {
					return nil, 0
				}
				part.attrs = append(part.attrs, cssAttribute{strings.ToLower(m[1]), m[2], strings.Trim(m[3], "\"'"), strings.EqualFold(m[4], "i")})
				weight += cssClassWeight
				s = s[len(m[0]):]
				continue
			}
			name := cssIdent.FindString(s[1:])
			if name == "" {
				return nil, 0
			}
			switch prefix {
			case '#':
				if part.id != "" && part.id != name {
					return nil, 0
				}
				part.id = name
				weight += cssIDWeight
			case '.':
				part.classes = append(part.classes, name)
				weight += cssClassWeight
			case ':':
				switch name {
				case "root":
					part.root = true
				case "empty":
					part.empty = true
				case "first-child":
					part.position |= cssFirst
				case "last-child":
					part.position |= cssLast
				case "only-child":
					part.position |= cssFirst | cssLast
				case "first-of-type":
					part.position |= cssFirstType
				case "last-of-type":
					part.position |= cssLastType
				case "hover":
					part.states &= cssHover
				case "focus", "focus-visible":
					part.states &= cssFocus
				case "is", "not", "where":
					// Only simple compounds inside a selector list. No recursion into
					// nested functions or dynamic ancestors.
					if nested || !strings.HasPrefix(s[len(name)+1:], "(") {
						return nil, 0
					}
					s = s[len(name)+2:]
					end := cssBreak(s, ")")
					if end == len(s) {
						return nil, 0
					}
					args := strings.TrimSpace(s[:end])
					s = s[end+1:]
					group := cssGroup{negate: name == "not"}
					var highest uint64
					for {
						i := cssBreak(args, ",")
						choice, w := cssSelector(strings.TrimSpace(args[:i]), true)
						if len(choice) != 1 || len(group.choices) >= 16 {
							return nil, 0
						}
						highest = max(highest, w)
						if choice[0].states != cssAll {
							if !group.negate || len(group.choices) > 0 || i != len(args) || (args != ":hover" && args != ":focus" && args != ":focus-visible") {
								return nil, 0
							}
							part.states &^= choice[0].states
						} else {
							group.choices = append(group.choices, choice[0])
						}
						if i == len(args) {
							break
						}
						args = args[i+1:]
					}
					if len(group.choices) > 0 {
						part.groups = append(part.groups, group)
					}
					if name != "where" {
						weight += highest
					}
					continue
				case "disabled", "checked", "required", "selected":
					part.attrs = append(part.attrs, cssAttribute{name: name})
				default:
					return nil, 0
				}
				weight += cssClassWeight
			default:
				return nil, 0
			}
			s = s[len(name)+1:]
		}
		if start == len(s) || len(parts) >= 12 {
			return nil, 0
		}
		parts = append(parts, part)
		s = strings.TrimSpace(s)
	}
	// A hovered parent can reveal a child control such as a copy button.
	for i := 0; i+1 < len(parts); i++ {
		if parts[i].states == cssAll {
			continue
		}
		if i != len(parts)-2 || parts[i].states != cssHover || parts[i+1].states != cssAll {
			return nil, 0
		}
		parts[i+1].states = cssParentHover
	}
	return parts, weight
}

func (sheet *cssSheet) media(selector string) bool {
	query, ok := strings.CutPrefix(selector, "@media")
	if !ok {
		return false
	}
	query = strings.TrimPrefix(strings.TrimSpace(query), "screen and ")
	for part := range strings.SplitSeq(query, " and ") {
		m := cssSize.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			return false
		}
		actual := sheet.width
		if m[2] == "height" {
			actual = sheet.height
		}
		size, err := strconv.Atoi(m[3])
		if err != nil || actual < 0 || m[1] == "max" && actual > size || m[1] == "min" && actual < size {
			return false
		}
	}
	return true
}

func (sheet *cssSheet) parse(s string, depth int) {
	for s != "" && sheet.count < 4096 {
		i := cssBreak(s, "{;")
		if i == len(s) {
			return
		}
		if s[i] == ';' {
			s = s[i+1:]
			continue
		}
		selector := strings.TrimSpace(s[:i])
		s = s[i+1:]
		end := cssBreak(s, "}")
		if end == len(s) {
			return
		}
		body := s[:end]
		s = s[end+1:]
		if strings.HasPrefix(selector, "@") {
			if depth < 4 && sheet.media(selector) {
				sheet.parse(body, depth+1)
			}
			continue
		}
		limit := 256
		// A single SDK theme rule contains every workbench color and font.
		if selector == ":root" {
			limit = 2048
		}
		props := cssProperties(body, limit)
		for selector != "" && sheet.count < 4096 {
			end := cssBreak(selector, ",")
			target, placeholder := strings.CutSuffix(strings.TrimSpace(selector[:end]), "::placeholder")
			target, before := strings.CutSuffix(target, "::before")
			declarations := props
			if placeholder {
				if target == "" || strings.HasSuffix(target, " ") {
					target += "*"
				}
				declarations = nil
				for _, p := range props {
					if p.name == "color" || p.name == "opacity" {
						p.name = "placeholder-" + p.name
						declarations = append(declarations, p)
					}
				}
			}
			parts, weight := cssSelector(target, false)
			selector = selector[min(end+1, len(selector)):]
			if len(parts) == 0 || len(declarations) == 0 {
				continue
			}
			for _, p := range parts {
				sheet.positions |= p.position
				for _, group := range p.groups {
					for _, choice := range group.choices {
						sheet.positions |= choice.position
					}
				}
			}
			// Index each rule once by its rightmost compound selector.
			last := parts[len(parts)-1]
			key := last.tag
			if last.id != "" {
				key = "#" + last.id
			} else if len(last.classes) > 0 {
				key = "." + last.classes[0]
			}
			sheet.count++
			sheet.rules[key] = append(sheet.rules[key], cssRule{parts, declarations, weight + uint64(sheet.count), before})
		}
	}
}

func (part cssPart) matches(n cssElement, root bool, budget *int) bool {
	if n.position&part.position != part.position {
		return false
	}
	if part.root && !root || part.tag != "" && part.tag != n.Tag || part.id != "" && part.id != n.Attr["id"] || part.empty && (len(n.Children) > 0 || n.Text != "") {
		return false
	}
	if len(part.classes) > 0 && len(n.Attr["class"]) > 1024 {
		return false
	}
	for _, name := range part.classes {
		found := false
		for class := range strings.FieldsSeq(n.Attr["class"]) {
			if class == name {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for _, a := range part.attrs {
		v, ok := n.Attr[a.name]
		if !ok {
			return false
		}
		if a.op == "" {
			continue
		}
		want := a.value
		if len(v) > 4096 && (a.fold || a.op != "=") || want == "" && a.op != "=" {
			return false
		}
		if a.fold {
			v, want = strings.ToLower(v), strings.ToLower(want)
		}
		switch a.op {
		case "=":
			ok = v == want
		case "^=":
			ok = strings.HasPrefix(v, want)
		case "$=":
			ok = strings.HasSuffix(v, want)
		case "*=":
			ok = strings.Contains(v, want)
		case "|=":
			ok = v == want || strings.HasPrefix(v, want+"-")
		case "~=":
			ok = false
			for word := range strings.FieldsSeq(v) {
				if word == want {
					ok = true
					break
				}
			}
		}
		if !ok {
			return false
		}
	}
	for _, group := range part.groups {
		hit := false
		for _, choice := range group.choices {
			if *budget <= 0 {
				return false
			}
			*budget--
			if choice.matches(n, root, budget) {
				hit = true
				break
			}
		}
		if hit == group.negate {
			return false
		}
	}
	return true
}

// Mixed child and descendant selectors may need to retry an earlier matching
// ancestor. Bound the search even for adversarial chains of repeated classes.
func cssMatches(parts []cssPart, path []cssElement, budget *int) bool {
	if *budget <= 0 || len(path) < len(parts) {
		return false
	}
	*budget--
	last := parts[len(parts)-1]
	if !last.matches(path[len(path)-1], len(path) == 1, budget) {
		return false
	}
	if len(parts) == 1 {
		return true
	}
	for i := len(path) - 1; i >= len(parts)-1 && *budget > 0; i-- {
		if cssMatches(parts[:len(parts)-1], path[:i], budget) {
			return true
		}
		if last.direct || last.states == cssParentHover {
			break
		}
	}
	return false
}

func (sheet *cssSheet) resolve(s string, lookup func(string, int) string, depth int) string {
	if !strings.Contains(s, "var(") {
		return s
	}
	sheet.expansion -= len(s)
	if depth > 16 || sheet.expansion <= 0 {
		return ""
	}
	var out strings.Builder
	for {
		i := strings.Index(s, "var(")
		if i < 0 {
			break
		}
		out.WriteString(s[:i])
		s = s[i+4:]
		end := cssBreak(s, ")")
		if end == len(s) {
			return ""
		}
		name, fallback, _ := strings.Cut(s[:end], ",")
		value := lookup(strings.TrimSpace(name), depth+1)
		if value == "" {
			value = sheet.resolve(strings.TrimSpace(fallback), lookup, depth+1)
		}
		if value == "" || out.Len()+len(value) > 16384 {
			return ""
		}
		out.WriteString(value)
		s = s[end+1:]
	}
	sheet.expansion -= out.Len() + len(s)
	if out.Len()+len(s) > 16384 || sheet.expansion < 0 {
		return ""
	}
	out.WriteString(s)
	return out.String()
}

// ApplyStyles computes a new snapshot for this document and viewport. Only the
// declaring node stores a custom property, not every descendant or text run.
func ApplyStyles(root *Node, css string, vars map[string]string, width int) {
	sheet := parseStyles(css, width, -1)
	sheet.apply(root, nil, vars)
}

func parseStyles(css string, width, height int) *cssSheet {
	sheet := cssSheet{rules: make(map[string][]cssRule), width: width, height: height, checks: 2 << 20, expansion: 8 << 20}
	if len(css) <= 512<<10 {
		if strings.Contains(css, "/*") {
			css = cssComments.ReplaceAllString(css, " ")
		}
		sheet.parse(css, 0)
	}
	return &sheet
}

// Vue fragments contain text nodes that don't count for structural selectors.
// Count siblings once per parent, never by scanning siblings for each match.
func (sheet *cssSheet) apply(n *Node, path []cssElement, vars map[string]string) {
	sheet.walk(cssElement{n, cssFirst | cssLast | cssFirstType | cssLastType}, path, vars)
}

func (sheet *cssSheet) walk(el cssElement, path []cssElement, vars map[string]string) {
	n := el.Node
	if n == nil || len(path) >= 128 || sheet.checks <= 0 {
		return
	}
	n.Hover, n.Focus, n.parentHover, n.trackHover = nil, nil, nil, false
	path = append(path, el)
	n.before = nil
	var matched, before []cssRule
	var dynamic uint8
	if n.Tag != "#text" {
		match := func(key string) {
			for _, r := range sheet.rules[key] {
				if sheet.checks <= 0 {
					break
				}
				budget := 256
				hit := cssMatches(r.parts, path, &budget)
				sheet.checks -= max(1, 256-budget)
				if hit {
					sheet.checks -= len(r.props)
					if r.before {
						before = append(before, r)
						continue
					}
					matched = append(matched, r)
					states := r.parts[len(r.parts)-1].states
					if states&cssIdle != 0 {
						dynamic |= cssAll &^ states
					} else {
						dynamic |= states
					}
				}
			}
		}
		match("")
		match(n.Tag)
		if id := n.Attr["id"]; id != "" {
			match("#" + id)
		}
		if classes := n.Attr["class"]; len(classes) <= 1024 {
			for class := range strings.FieldsSeq(classes) {
				match("." + class)
			}
		}
	}
	var inline []cssProperty
	if value := n.Attr["style"]; value != "" && len(value) <= 32<<10 {
		inline = cssProperties(value, 256)
		sheet.checks -= len(inline)
	}
	n.Style = sheet.compute(path, vars, matched, inline, cssIdle)
	if len(before) > 0 && n.Tag == "button" {
		pseudo := append(path, cssElement{Node: &Node{Tag: "::before"}})
		st := sheet.compute(pseudo, vars, before, nil, cssIdle)
		if st["content"] == "''" || st["content"] == `""` {
			n.before = maskIcon(st)
		}
	}
	// States are complete independent styles. Re-evaluate the cascade so that
	// specificity, inline declarations and custom properties still apply.
	if dynamic&cssHover != 0 {
		n.Hover = sheet.compute(path, vars, matched, inline, cssHover)
	}
	if dynamic&cssParentHover != 0 && len(path) > 1 {
		n.parentHover = sheet.compute(path, vars, matched, inline, cssParentHover)
		path[len(path)-2].trackHover = true
	}
	if dynamic&cssFocus != 0 {
		n.Focus = sheet.compute(path, vars, matched, inline, cssFocus)
	}
	if len(n.Children) == 0 {
		return
	}
	if len(n.Children) == 1 {
		sheet.apply(n.Children[0], path, vars)
		return
	}
	first, last := -1, -1
	type span struct{ first, last int }
	var types map[string]span
	if sheet.positions != 0 {
		if sheet.positions&(cssFirstType|cssLastType) != 0 {
			types = make(map[string]span)
		}
		for i, ch := range n.Children {
			if ch == nil || strings.HasPrefix(ch.Tag, "#") {
				continue
			}
			if first < 0 {
				first = i
			}
			last = i
			if types != nil {
				p, ok := types[ch.Tag]
				if !ok {
					p.first = i
				}
				p.last = i
				types[ch.Tag] = p
			}
		}
	}
	for i, child := range n.Children {
		if child == nil {
			continue
		}
		var pos uint8
		if i == first {
			pos |= cssFirst
		}
		if i == last {
			pos |= cssLast
		}
		if types != nil {
			p := types[child.Tag]
			if i == p.first {
				pos |= cssFirstType
			}
			if i == p.last {
				pos |= cssLastType
			}
		}
		sheet.walk(cssElement{child, pos}, path, vars)
	}
}

var inheritedCSS = []string{
	"color", "font-size", "font-family", "font-weight", "font-style", "font-variant-numeric", "line-height", "letter-spacing", "word-spacing",
	"text-align", "text-transform", "white-space", "overflow-wrap", "word-break", "tab-size", "visibility", "cursor", "user-select", "list-style-type",
	"fill", "fill-opacity", "fill-rule", "stroke", "stroke-width", "stroke-opacity", "stroke-linecap", "stroke-linejoin", "stroke-dasharray",
}

func (sheet *cssSheet) compute(path []cssElement, vars map[string]string, matched []cssRule, inline []cssProperty, state uint8) map[string]string {
	var parent map[string]string
	style := make(map[string]string)
	if len(path) > 1 {
		parent = path[len(path)-2].Style
		for _, key := range inheritedCSS {
			if value := parent[key]; value != "" {
				style[key] = value
			}
		}
	}
	if len(matched) == 0 && len(inline) == 0 {
		return style
	}
	weights := map[string]uint64{}
	set := func(props []cssProperty, priority uint64) {
		for i, p := range props {
			rank := priority
			if p.important {
				rank += cssImportant
			}
			// The declaration order resolves shorthand vs longhand ties.
			rank = rank<<11 | uint64(i)
			if rank >= weights[p.name] {
				weights[p.name] = rank
				style[p.name] = p.value
			}
		}
	}
	for _, rule := range matched {
		if rule.parts[len(rule.parts)-1].states&state != 0 {
			set(rule.props, rule.priority)
		}
	}
	set(inline, cssInline)
	// A later shorthand also resets less specific longhands. Keeping both
	// would incorrectly reapply e.g. a label's margin-bottom after margin:0.
	for _, prop := range []string{"margin", "padding"} {
		if rank, ok := weights[prop]; ok {
			for _, side := range []string{"-block", "-inline", "-left", "-right", "-top", "-bottom"} {
				key := prop + side
				if w, ok := weights[key]; ok && w < rank {
					delete(weights, key)
					delete(style, key)
				}
			}
		}
	}
	// Resolve each local variable once. The empty sentinel breaks cycles, and
	// looking up ancestor values after their resolution preserves CSS scoping.
	var lookup func(string, int) string
	lookup = func(name string, depth int) string {
		if !strings.HasPrefix(name, "--") || depth > 16 {
			return ""
		}
		if value, ok := style[name]; ok {
			if strings.Contains(value, "var(") {
				style[name] = ""
				value = sheet.resolve(value, lookup, depth)
				style[name] = value
			}
			return value
		}
		for i := len(path) - 2; i >= 0; i-- {
			if value, ok := path[i].Style[name]; ok {
				return value
			}
		}
		return vars[name]
	}
	if rank, ok := weights["font"]; ok {
		font := sheet.resolve(style["font"], lookup, 0)
		delete(style, "font")
		delete(weights, "font")
		for key, value := range cssFont(font) {
			if weights[key] <= rank {
				style[key] = value
				weights[key] = rank
			}
		}
	}
	for key := range weights {
		if strings.HasPrefix(key, "--") {
			lookup(key, 0)
			continue
		}
		v := sheet.resolve(style[key], lookup, 0)
		if v == "inherit" {
			v = parent[key]
		}
		if v == "" {
			delete(style, key)
		} else {
			style[key] = v
		}
	}
	return style
}

// Parse after variable substitution: a variable can supply a size, a family
// list or an entire shorthand. Preserve the original quoted family list.
func cssFont(v string) map[string]string {
	if v == "inherit" {
		return map[string]string{"font-style": v, "font-weight": v, "font-size": v, "line-height": v, "font-family": v}
	}
	style, weight, line := "normal", "normal", "normal"
	next := func() string {
		i := cssBreak(v, " /\t\r\n")
		tok := v[:i]
		v = strings.TrimSpace(v[i:])
		return tok
	}
	for i := 0; i < 5 && v != ""; i++ {
		tok := next()
		switch tok {
		case "normal":
			continue
		case "italic", "oblique":
			style = tok
		case "bold", "bolder", "lighter":
			weight = tok
		default:
			if w, err := strconv.Atoi(tok); err == nil && w > 0 && w <= 1000 {
				weight = tok
				continue
			}
			if strings.HasPrefix(v, "/") {
				v = strings.TrimSpace(v[1:])
				line = next()
			}
			if tok == "" || line == "" || v == "" {
				return nil
			}
			return map[string]string{"font-style": style, "font-weight": weight, "font-size": tok, "line-height": line, "font-family": v}
		}
	}
	return nil
}

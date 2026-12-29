package vuepage

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/solosw/AplaResearch/sdk/theme"
)

// Theme is an immutable snapshot shared by all pages in a desktop window.
// Keep plugin metadata and user settings out of the browser.
type Theme struct {
	kind, css string
}

var (
	colorID  = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
	hexColor = regexp.MustCompile(`^#[a-fA-F0-9]{6}([a-fA-F0-9]{2})?$`)
)

func NewTheme(kind string, colors map[string]string) Theme {
	class, scheme := "vscode-light", "light"
	switch kind {
	case "vs-dark":
		class, scheme = "vscode-dark", "dark"
	case "hc-black":
		class, scheme = "vscode-high-contrast", "dark"
	case "hc-light":
		class = "vscode-high-contrast-light"
	}
	var css strings.Builder
	css.WriteString(":root{color-scheme:" + scheme + ";")
	// Values go directly into an inline stylesheet, so accept only color
	// literals and identifier characters even when a remote core supplied them.
	for _, key := range slices.Sorted(maps.Keys(colors)) {
		name := strings.ReplaceAll(key, ".", "-")
		switch name {
		case "font-family", "font-size", "font-weight", "editor-font-family", "editor-font-size", "editor-font-weight":
			continue
		}
		if colorID.MatchString(key) && hexColor.MatchString(colors[key]) {
			css.WriteString("--vscode-" + name + ":" + colors[key] + ";")
		}
	}
	css.WriteByte('}')
	return Theme{class, css.String()}
}

// Font contains only the text preferences needed by a plugin window.
type Font struct {
	Family string `json:"family"`
	Size   int    `json:"size"`
	Style  string `json:"style"`
}

var fontName = regexp.MustCompile(`^[\p{L}\p{M}\p{N} ._()-]{1,128}$`)

// WithFont accepts snapshots from detached windows as well as desktop settings.
// Only validated names and fixed CSS values may enter the inline stylesheet.
func (t Theme) WithFont(f Font) Theme {
	if f.Size < 12 || f.Size > 22 {
		f.Size = 14
	}
	var css strings.Builder
	fmt.Fprintf(&css, "--vscode-font-size:%dpx;", f.Size)
	if fontName.MatchString(f.Family) {
		fmt.Fprintf(&css, `--apla-family:"%s";`, f.Family)
		switch f.Family {
		case "Go Mono", "Menlo", "Consolas":
			css.WriteString("--vscode-editor-font-family:var(--apla-family), Menlo, Consolas, monospace;")
		}
	}
	if f.Style == "bold" || f.Style == "bold-italic" {
		css.WriteString("--vscode-font-weight:700;")
	}
	if f.Style == "italic" || f.Style == "bold-italic" {
		css.WriteString("--apla-font-style:italic;")
	}
	t.css = strings.TrimSuffix(t.css, "}") + css.String() + "}"
	return t
}

// Windows opened outside the desktop have no live theme provider.
var defaultTheme = NewTheme("vs", theme.Default().CSS(nil))

type themeFeed struct {
	mu      sync.Mutex
	current Theme
	changed chan struct{}
}

// SetTheme wakes every browser for this page. Slow readers pick up only the
// newest palette, without blocking the desktop or keeping a subscription list.
func (p *Page) SetTheme(theme Theme) {
	f := p.theme
	f.mu.Lock()
	defer f.mu.Unlock()
	if theme.kind != "" && f.current != theme {
		f.current = theme
		close(f.changed)
		f.changed = make(chan struct{})
	}
}

func (f *themeFeed) snapshot() (Theme, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current, f.changed
}

func (f *themeFeed) stream(w http.ResponseWriter, r *http.Request, events <-chan []byte) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	ctrl := http.NewResponseController(w)
	write := func(prefix string, data []byte) bool {
		if ctrl.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
			return false
		}
		_, err := fmt.Fprintf(w, "%sdata: %s\n\n", prefix, data)
		return err == nil && ctrl.Flush() == nil
	}
	for {
		theme, changed := f.snapshot()
		data, _ := json.Marshal(map[string]string{"kind": theme.kind, "css": theme.css})
		if !write("", data) {
			return
		}
	stream:
		for {
			select {
			case <-r.Context().Done():
				return
			case <-changed:
				break stream
			case event := <-events:
				if !write("event: drag\n", event) {
					return
				}
			}
		}
	}
}

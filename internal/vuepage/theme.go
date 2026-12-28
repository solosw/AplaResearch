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

	"aplaresearch/internal/theme"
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
		if colorID.MatchString(key) && hexColor.MatchString(colors[key]) {
			css.WriteString("--vscode-" + strings.ReplaceAll(key, ".", "-") + ":" + colors[key] + ";")
		}
	}
	css.WriteByte('}')
	return Theme{class, css.String()}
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

func (f *themeFeed) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	ctrl := http.NewResponseController(w)
	for {
		theme, changed := f.snapshot()
		// Refresh the server's ordinary write deadline for each event. No
		// heartbeat is needed on a direct loopback connection.
		if ctrl.SetWriteDeadline(time.Now().Add(5*time.Second)) != nil {
			return
		}
		data, _ := json.Marshal(map[string]string{"kind": theme.kind, "css": theme.css})
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil || ctrl.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		}
	}
}

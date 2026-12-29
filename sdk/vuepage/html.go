package vuepage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solosw/AplaResearch/sdk/webasset"
)

// The application includes its own compiled runtime. A single-file build can
// inline scripts, but cannot use eval, remote dependencies, frames or workers.
const htmlPolicy = "default-src 'none'; script-src 'self' 'unsafe-inline'; script-src-attr 'none'; connect-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; worker-src 'none'; base-uri 'none'; " +
	"form-action 'none'; frame-ancestors 'none'; sandbox allow-scripts allow-same-origin"

type htmlPage struct {
	load  func(context.Context, string) ([]byte, error)
	slots chan struct{}
}

// OpenHTML serves a standalone HTML document and its relative assets. When
// source is empty, load(ctx, "") fetches the entry. Otherwise load is optional.
// The loader must confine names to the entry directory and honor cancellation.
// The bridge is available before application scripts run. Call follows Open.
func OpenHTML(source string, methods []string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error), load func(context.Context, string) ([]byte, error)) (*Page, error) {
	if source == "" {
		if load == nil {
			return nil, errors.New("HTML 页面缺少入口")
		}
		if err := ValidateMethods(methods); err != nil {
			return nil, err
		}
	} else if err := Validate(source, methods); err != nil {
		return nil, err
	}
	return openPage(source, methods, call, &htmlPage{load: load, slots: make(chan struct{}, 8)})
}

func (h *handler) serveHTML(w http.ResponseWriter, r *http.Request, file string) {
	if file == "bridge" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		io.WriteString(w, "(() => {\n"+app+"\n})();")
		return
	}
	entry := file == "" || file == "embed-"+h.drag.key
	var name, mime string
	if !entry {
		// Accept UTF-8 names emitted by bundlers, never escaped separators or
		// aliases of the private routes. Query strings are asset cache keys.
		raw, _, _ := strings.Cut(file, "?")
		name, _ = url.PathUnescape(raw)
		mime = webasset.MIME(name)
		if mime == "" || strings.HasPrefix(mime, "text/html") || (&url.URL{Path: name}).EscapedPath() != raw {
			fail(w, http.StatusNotFound, "资源不存在")
			return
		}
	}
	var data []byte
	if entry && h.source != "" {
		data = []byte(h.source)
	} else {
		if h.html.load == nil {
			fail(w, http.StatusNotFound, "资源不存在")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		select {
		case h.html.slots <- struct{}{}:
			defer func() { <-h.html.slots }()
		case <-ctx.Done():
			fail(w, http.StatusGatewayTimeout, "读取页面资源超时")
			return
		}
		var err error
		data, err = h.html.load(ctx, name)
		if ctx.Err() != nil {
			fail(w, http.StatusGatewayTimeout, "读取页面资源超时")
			return
		}
		if err != nil || len(data) > webasset.MaxSize {
			fail(w, http.StatusNotFound, "无法读取页面资源")
			return
		}
	}
	if !entry {
		w.Header().Set("Content-Type", mime)
		w.Write(data)
		return
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 {
		fail(w, http.StatusUnprocessableEntity, "HTML 入口必须是非空 UTF-8 文本")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", htmlPolicy)
	theme, _ := h.theme.snapshot()
	pos := len(htmlPreamble.Find(data))
	w.Write(data[:pos])
	io.WriteString(w, `<meta name="apla-drag-region" content="`+h.drag.regionName()+`">`+
		`<style id="workbench-theme" data-kind="`+theme.kind+`">`+theme.css+`</style>`+
		`<script src="./bridge"></script>`)
	w.Write(data[pos:])
}

// Keep the doctype and any explicit html/head attributes. Only scan the
// document prefix so a later string such as "<head>" cannot capture the bridge.
var htmlPreamble = regexp.MustCompile(`(?is)^(?:\s+|<!--.*?-->|<(?:!doctype|html|head)\b(?:[^<>"']|"[^"]*"|'[^']*')*>)*`)

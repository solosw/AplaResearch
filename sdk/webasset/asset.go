// Package webasset defines the public static files of an HTML plugin page.
package webasset

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"unicode"
)

const MaxSize = 16 << 20

// Valid accepts a package-relative name under a public build directory.
func Valid(name string) bool {
	root, relative, ok := strings.Cut(name, "/")
	return ok && (root == "dist" || root == "static") && MIME(relative) != ""
}

var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|conin[$]|conout[$]|(?:com|lpt)[1-9¹²³]) *(?:[.]|$)`)

// MIME returns an empty string for unsafe names and unsupported asset types.
// Keep executable types independent of the local OS file associations.
func MIME(name string) string {
	if len(name) > 1024 || !fs.ValidPath(name) || strings.Count(name, "/") >= 31 ||
		strings.ContainsAny(name, "\\:%?#<>\"|*") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return ""
	}
	for part := range strings.SplitSeq(name, "/") {
		if len(part) > 255 || part[0] == '.' || strings.HasSuffix(part, ".") || strings.TrimSpace(part) != part || reserved.MatchString(part) {
			return ""
		}
		switch strings.ToLower(part) {
		case "config", "data", "logs", "history", "src", "bin", "agents", "node_modules":
			return ""
		}
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".config.js") || strings.HasSuffix(lower, ".config.mjs") {
		return ""
	}
	return types[path.Ext(name)]
}

var types = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".ico":   "image/x-icon",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
}

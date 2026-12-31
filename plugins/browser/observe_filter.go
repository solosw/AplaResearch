package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const obsHidden = "[redacted]"

var (
	obsSensitive = regexp.MustCompile("(?i)authorization|password|passwd|passphrase|session|cookie|secret|token|api[-_ ]?key|credential|bearer|private[-_ ]?key|signature|csrf|xsrf|access[-_ ]?key|[?&](code|key)=|\\b(auth|pwd|otp|sid|jwt|key)\\b|密码|密钥")
	obsOpaque    = regexp.MustCompile("[a-zA-Z0-9_-]{28,}|eyJ[a-zA-Z0-9_-]+\\.[a-zA-Z0-9_-]+\\.[a-zA-Z0-9_-]+")
	obsLink      = regexp.MustCompile("(?i)https?://[^\\s<>\\\"']+")
)

func obsClip(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	for !utf8.RuneStart(s[maxLen]) {
		maxLen--
	}
	// A cached prefix must not keep a whole CDP message alive.
	return s[:maxLen] + "…"
}

func obsURL(raw string) string {
	if raw == "" || raw == "about:blank" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ws" && u.Scheme != "wss") {
		return obsHidden
	}
	path := u.EscapedPath()
	if obsSensitive.MatchString(u.Path) {
		path = "/" + obsHidden
	}
	return obsClip(u.Scheme+"://"+u.Host+obsOpaque.ReplaceAllString(path, obsHidden), 1024)
}

func obsText(s string, maxLen int) string {
	s = obsClip(s, 8192)
	if obsSensitive.MatchString(s) {
		return obsHidden
	}
	s = obsLink.ReplaceAllStringFunc(s, obsURL)
	return obsClip(obsOpaque.ReplaceAllString(s, obsHidden), maxLen)
}

func obsHeaders(h fields) fields {
	out := fields{}
	for k, v := range h {
		switch key := strings.ToLower(k); key {
		case "accept", "content-type", "content-length", "cache-control", "content-encoding", "date", "server":
			if s, ok := v.(string); ok {
				out[key] = obsText(s, 200)
			}
		}
	}
	return out
}

func obsBody(s, mime string) string {
	if len(s) > 8192 {
		return "[body too large]"
	}
	if mime == "text/plain" {
		return obsText(s, 8192)
	}
	var body any
	if json.Unmarshal([]byte(s), &body) != nil {
		return obsHidden
	}
	cleaned, _ := json.Marshal(obsJSON(body, 0))
	return obsClip(string(cleaned), 8192)
}

func obsJSON(v any, depth int) any {
	if depth > 16 {
		return obsHidden
	}
	switch x := v.(type) {
	case map[string]any:
		out := fields{}
		for k, value := range x {
			switch strings.ToLower(k) {
			case "key", "auth", "code", "pin", "sid", "pwd", "otp", "jwt":
				out[k] = obsHidden
			default:
				if obsSensitive.MatchString(k) {
					out[obsClip(k, 80)] = obsHidden
				} else {
					out[obsText(k, 80)] = obsJSON(value, depth+1)
				}
			}
		}
		return out
	case []any:
		for i := range x {
			x[i] = obsJSON(x[i], depth+1)
		}
	case string:
		return obsText(x, 2048)
	}
	return v
}

func obsTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return time.Now().Add(-d), nil
	}
	if stamp, err := time.Parse(time.RFC3339, s); err == nil {
		return stamp, nil
	}
	if stamp, err := time.ParseInLocation("2006-01-02T15:04", s, time.Local); err == nil {
		return stamp, nil
	}
	return time.Time{}, errors.New("时间请使用 30m、2h 或 ISO 8601")
}

func (o *observation) obsList(op string, a fields) (result, error) {
	since, err := obsTime(argString(a, "since"))
	if err != nil {
		return result{}, err
	}
	until, err := obsTime(argString(a, "until"))
	if err != nil {
		return result{}, err
	}
	kinds := map[string]bool{}
	if list, ok := a["kinds"].([]any); ok {
		for _, item := range list {
			k, _ := item.(string)
			kinds[k] = true
		}
	}
	switch op {
	case "console":
		kinds = map[string]bool{"console": true}
	case "network":
		kinds = map[string]bool{"request": true}
	case "watch":
		kinds = map[string]bool{"step": true, "page": true}
		since, until = o.watchStart, o.watchStop
		if since.IsZero() {
			since = time.Now()
		}
	}
	limit := argInt(a, "limit")
	if limit <= 0 {
		limit = 100
		if op == "network" {
			limit = 50
		}
	}
	query := strings.ToLower(argString(a, "query"))
	filter := argString(a, "url")
	level := argString(a, "level")
	typ := argString(a, "type")
	rows := []json.RawMessage{}
	budget := 220 << 10
	for i := len(o.events) - 1; i >= 0; i-- {
		e := o.events[i]
		if len(kinds) > 0 && !kinds[e.Kind] || e.Time.Before(since) || !until.IsZero() && e.Time.After(until) {
			continue
		}
		failed := e.Level == "error" || e.Level == "warning"
		u := e.URL
		if r := e.Request; r != nil {
			u = r.URL
			failed = r.Error != "" || r.Status >= 400
			if typ != "" && !strings.EqualFold(r.Type, typ) {
				continue
			}
		}
		if level == "error" && e.Level != "error" || level == "warning" && !failed || argBool(a, "failed") && !failed || !strings.Contains(u, filter) {
			continue
		}
		encoded, _ := json.Marshal(e)
		if query != "" && !strings.Contains(strings.ToLower(string(encoded)), query) {
			continue
		}
		if len(encoded) > budget || len(rows) >= limit {
			break
		}
		budget -= len(encoded)
		rows = append(rows, encoded)
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	if (op == "console" || op == "network") && argBool(a, "clear") {
		kept := o.events[:0]
		for _, e := range o.events {
			if !kinds[e.Kind] {
				kept = append(kept, e)
			}
		}
		clear(o.events[len(kept):])
		o.events = kept
	}
	if op == "watch" {
		return textResult(fields{"watching": o.watching, "task": o.task, "events": rows})
	}
	return textResult(rows)
}

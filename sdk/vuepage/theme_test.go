package vuepage

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestThemeInitialStyle(t *testing.T) {
	p, err := Open(component, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	colors := map[string]string{
		"sideBar.background": "#FF0066a0",
		"editor.foreground":  "#00ff00",
		"font.family":        "#badbad",
		"bad;</style>":       "#111111",
		"bad":                "#123456;}</style><script>",
		"url":                "url(https://invalid)",
	}
	for kind, class := range map[string]string{
		"vs": "vscode-light", "vs-dark": "vscode-dark", "hc-black": "vscode-high-contrast",
		"hc-light": "vscode-high-contrast-light", "bad</style>": "vscode-light",
	} {
		p.SetTheme(NewTheme(kind, colors))
		html := check(t, request(t, "GET", p.URL(), ""), 200)
		for _, want := range []string{
			`<body class="` + class + `" data-vscode-theme-kind="` + class + `">`,
			"--vscode-editor-foreground:#00ff00;", "--vscode-sideBar-background:#FF0066a0;",
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("initial page missing %q", want)
			}
		}
		if strings.Contains(html, "bad") || strings.Contains(html, "invalid") || strings.Contains(html, "$theme") {
			t.Fatal("invalid CSS or placeholder survived")
		}
	}
}

func TestFontSnapshot(t *testing.T) {
	for _, tc := range []struct {
		font Font
		want string
	}{
		{Font{"Go Mono", 22, "bold-italic"}, `--vscode-font-size:22px;--apla-family:"Go Mono";--vscode-editor-font-family:var(--apla-family), Menlo, Consolas, monospace;--vscode-font-weight:700;--apla-font-style:italic;}`},
		{Font{"微软雅黑", 12, "italic"}, `--vscode-font-size:12px;--apla-family:"微软雅黑";--apla-font-style:italic;}`},
		{Font{`x";}</style><script>`, 128, "bold;"}, "--vscode-font-size:14px;}"},
	} {
		if css := defaultTheme.WithFont(tc.font).css; !strings.HasSuffix(css, tc.want) {
			t.Fatalf("invalid font CSS: %s", css)
		}
	}
}

func TestThemeStream(t *testing.T) {
	p, err := Open(component, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	url := p.URL() + "theme"
	r := request(t, "GET", url, "")
	r.Header.Set("Origin", "null")
	check(t, r, 403)
	check(t, request(t, "POST", url, ""), 405)
	check(t, request(t, "GET", url+"?extra", ""), 404)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var feeds []*bufio.Reader
	for range 2 {
		r := request(t, "GET", url, "").WithContext(ctx)
		r.Header.Set("Origin", "http://"+r.Host)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("invalid stream headers")
		}
		feeds = append(feeds, bufio.NewReader(resp.Body))
	}
	read := func(want Theme) {
		t.Helper()
		for _, in := range feeds {
			line, err := in.ReadString('\n')
			var msg struct{ Kind, CSS string }
			if err != nil || json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &msg) != nil || msg.Kind != want.kind || msg.CSS != want.css {
				t.Fatalf("unexpected theme: %q %v", line, err)
			}
			if separator, err := in.ReadString('\n'); err != nil || separator != "\n" {
				t.Fatal("incomplete SSE message")
			}
		}
	}
	light := defaultTheme
	dark := NewTheme("vs-dark", map[string]string{"editor.background": "#192333"})
	read(light)
	p.SetTheme(dark)
	read(dark)
	p.SetTheme(dark)
	p.SetTheme(light)
	read(light)
	p.Close()
	for _, in := range feeds {
		if _, err := in.ReadByte(); err != io.EOF && err != io.ErrUnexpectedEOF {
			t.Fatalf("theme stream not closed: %v", err)
		}
	}
}

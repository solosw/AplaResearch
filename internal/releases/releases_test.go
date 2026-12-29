package releases

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func serve(t *testing.T, handler testTransport) {
	prev := http.DefaultTransport
	http.DefaultTransport = handler
	t.Cleanup(func() { http.DefaultTransport = prev })
}

func response(text string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: -1, Body: io.NopCloser(strings.NewReader(text))}
}

func TestReleaseDownload(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	body := "fixture"
	record := fmt.Sprintf(`{"id":"files","name":"Files","asset":"files.zip","version":"1.10.0","sha256":"%x"}`, sha256.Sum256([]byte(body)))
	index := `{"plugins":[` + record + `]}`
	const origin = "https://github.com/solosw/AplaResearch/releases/latest/download/"
	serve(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case origin + "plugins.json":
			return response(index), nil
		case origin + "files.zip":
			resp := response("")
			resp.StatusCode = http.StatusFound
			resp.Header.Set("Location", "https://assets.invalid/files.zip?signature=secret")
			return resp, nil
		case "https://assets.invalid/files.zip?signature=secret":
			if r.Referer() != "" {
				t.Errorf("redirect forwarded Referer")
			}
			return response(body), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
	})
	plugins, err := List(t.Context())
	if err != nil || len(plugins) != 1 {
		t.Fatalf("list: %+v, %v", plugins, err)
	}
	p := plugins[0]
	const icon = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	withIcon, err := parseIndex(strings.Replace(index, `"asset":`, `"icon":"`+icon+`","asset":`, 1))
	if err != nil || len(withIcon) != 1 || withIcon[0].Icon != icon || p.Icon != "" {
		t.Fatalf("optional plugin icon: %+v, %v", withIcon, err)
	}
	if !p.NewerThan("v1.9.9") || !p.NewerThan("1.10.0-rc.1") || p.NewerThan("v1.10.0") || p.NewerThan("2.0.0") {
		t.Fatal("incorrect version ordering")
	}
	file, err := Download(t.Context(), "", &p)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != body {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	body = "changed"
	if file, err := Download(t.Context(), "", &p); err == nil || file != "" || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("accepted changed archive: %q, %v", file, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("failed download leaked files: %v, %v", files, err)
	}
	for _, bad := range []string{"{}", strings.Replace(index, `"asset":`, `"dependencies":null,"asset":`, 1), strings.Replace(index, "files.zip", "../files.zip", 1), strings.Replace(index, "1.10.0", "invalid", 1), strings.Replace(index, "sha256", "unknown", 1), strings.Replace(index, record, record+","+record, 1)} {
		if _, err := parseIndex(bad); err == nil {
			t.Errorf("accepted invalid catalog %s", bad)
		}
	}
}

func TestIndexDependencies(t *testing.T) {
	record := func(id string, deps ...string) Plugin {
		return Plugin{ID: id, Name: id, Version: "1.2.3", Asset: id + ".zip", SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(id))), Dependencies: deps}
	}
	parse := func(plugins ...Plugin) ([]Plugin, error) {
		t.Helper()
		raw, err := json.Marshal(map[string][]Plugin{"plugins": plugins})
		if err != nil {
			t.Fatal(err)
		}
		return parseIndex(string(raw))
	}
	app, lib, base := record("app", "lib", "base"), record("lib", "base"), record("base")
	got, err := parse(app, lib, base)
	if err != nil || len(got) != 3 || !slices.Equal(got[0].Dependencies, app.Dependencies) || !slices.Equal(got[1].Dependencies, lib.Dependencies) || got[2].Dependencies != nil {
		t.Fatalf("dependency metadata: %+v, %v", got, err)
	}
	for name, plugins := range map[string][]Plugin{
		"missing":             {record("app", "lib"), lib},
		"wrong case":          {record("app", "Base"), base},
		"duplicate id":        {base, record("BASE")},
		"duplicate reference": {record("app", "base", "base"), base},
		"self":                {record("base", "base")},
		"cycle":               {app, lib, record("base", "app")},
		"reserved":            {record("apla.layout")},
		"invalid":             {record("app", "../../lib")},
	} {
		if _, err := parse(plugins...); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	for _, field := range []string{"asset", "version", "digest"} {
		bad := base
		switch field {
		case "asset":
			bad.Asset = "other.zip"
		case "version":
			bad.Version = "latest"
		case "digest":
			bad.SHA256 = "deadbeef"
		}
		if _, err := parse(app, lib, bad); err == nil {
			t.Errorf("accepted dependency with invalid %s", field)
		}
	}
}

func TestReleaseDownloadLimits(t *testing.T) {
	const address = "https://plugins.invalid/file?token=secret"
	for _, raw := range []string{"http://plugins.invalid", "https://user:secret@plugins.invalid", "https://plugins.invalid/#secret", "https://plugins.invalid/%00"} {
		if err := ValidateURL(raw); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("unsafe URL result: %v", err)
		}
	}
	for _, tc := range []string{"empty", "oversize", "unknown-length", "redirect", "missing", "offline"} {
		t.Run(tc, func(t *testing.T) {
			serve(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != address {
					t.Error("followed unsafe redirect")
				}
				resp := response("")
				switch tc {
				case "oversize":
					resp.ContentLength = 5
				case "unknown-length":
					resp = response("12345")
				case "redirect":
					resp.StatusCode = 302
					resp.Header.Set("Location", "http://plugins.invalid/secret")
				case "missing":
					resp.StatusCode = 404
				case "offline":
					return nil, fmt.Errorf("unreachable %s", address)
				}
				return resp, nil
			})
			if err := fetch(t.Context(), address, 4, io.Discard); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unsafe download result: %v", err)
			}
		})
	}
}

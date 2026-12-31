package main

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func serviceTestForm(t *testing.T, models ...string) (string, string) {
	t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	for _, field := range []string{"image", "mask"} {
		file, err := form.CreateFormFile(field, field+".png")
		if err != nil {
			t.Fatal(err)
		}
		file.Write([]byte{0, 1, 128, 255})
	}
	form.WriteField("prompt", "test")
	for _, model := range models {
		form.WriteField("model", model)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return form.FormDataContentType(), b.String()
}

func TestGatewayServiceForward(t *testing.T) {
	formType, formBody := serviceTestForm(t, "image-2")
	for _, tc := range []struct{ suffix, model, media, body, reply string }{
		{"/systemone", "jev", "application/json", `{"model":"jev", "state":{"model":"nested"},"questions":{}}`, `{ "answers": {} }`},
		{"/embeddings", "embed", "application/json; charset=utf-8", `{"input":"text","dimensions":32,"model":"embed"}`, `{"data":[{"embedding":[0.123]}]}`},
		{"/images/generations", "image-2", "application/json", `{"model":"image-2","prompt":"test","n":1}`, `{"data":[{"b64_json":"YQ=="}]}`},
		{"/images/edits", "image-2", formType, formBody, `{ "data":[{"b64_json":"YQ=="}] }`},
	} {
		t.Run(tc.suffix, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != tc.body || r.Method != "POST" || r.RequestURI != "/prefix/v1"+tc.suffix || r.Header.Get("Content-Type") != tc.media {
					t.Error("request changed in transit", err)
				}
				if r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("Cookie") != "" {
					t.Error("incorrect authorization")
				}
				w.Header().Set("Set-Cookie", "secret=fixture-key")
				w.WriteHeader(http.StatusCreated)
				io.WriteString(w, tc.reply)
			}))
			defer upstream.Close()
			p := gatewayProvider{BaseURL: upstream.URL + "/prefix/v1", Upstream: "anthropic", APIKey: "fixture-key"}
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1"+tc.suffix+"?override=unused", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.media)
			r.Header.Set("Authorization", "Bearer local-token")
			r.Header.Set("X-Api-Key", "unrelated")
			r.Header.Set("Cookie", "a=b")
			rec := httptest.NewRecorder()
			serveGatewayService(rec, r, p, tc.model, tc.suffix)
			if rec.Code != http.StatusCreated || rec.Body.String() != tc.reply || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatal("incorrect service response", rec.Code)
			}
		})
	}
}

func TestGatewayServiceReject(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("invalid request reached provider") }))
	defer upstream.Close()
	p := gatewayProvider{BaseURL: upstream.URL}
	check := func(suffix, media, body string, status int) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", media)
		rec := httptest.NewRecorder()
		serveGatewayService(rec, r, p, "selected", suffix)
		if rec.Code != status {
			t.Fatalf("got %d, expected %d", rec.Code, status)
		}
	}
	for _, body := range []string{
		`{"model":"different"}`, `{"model":"other","model":"selected"}`, `{"model":"selected","MODEL":"other"}`, `{"m\u006fdel":"other","model":"selected"}`,
		`{"nested":{"model":"selected"}}`, `{"model":null}`, `{"model":42}`, `{"model":"selected"} {}`, `{"model":"selected"`, `[]`,
	} {
		check("/systemone", "application/json", body, 400)
	}
	for _, models := range [][]string{nil, {"other"}, {"other", "selected"}, {"selected", "selected"}} {
		media, body := serviceTestForm(t, models...)
		check("/images/edits", media, body, 400)
	}
	media, body := serviceTestForm(t, "selected")
	check("/images/edits", media, body[:len(body)-12], 400)
	check("/images/edits", "multipart/form-data", body, 415)
	check("/embeddings", media, body, 415)
	check("/images/generations", "application/json", strings.Repeat(" ", (16<<20)+1), 413)
	check("/other", "application/json", `{"model":"selected"}`, 404)
}

func TestGatewayServiceUpstreamFailure(t *testing.T) {
	for _, mode := range []string{"cancel", "redirect", "error", "jsonError", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			stopped := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/systemone" {
					t.Error("redirect followed")
					return
				}
				io.Copy(io.Discard, r.Body)
				switch mode {
				case "cancel":
					cancel()
					select {
					case <-r.Context().Done():
						close(stopped)
					case <-time.After(2 * time.Second):
						t.Error("request not canceled")
					}
				case "redirect":
					http.Redirect(w, r, "/fixture-key", 307)
				case "error":
					http.Error(w, "fixture-key", 429)
				case "jsonError":
					io.WriteString(w, `{"error":{"message":"fixture-key"}}`)
				case "oversize":
					io.WriteString(w, "fixture-key"+strings.Repeat(" ", 4<<20))
				}
			}))
			defer upstream.Close()
			p := gatewayProvider{BaseURL: upstream.URL, APIKey: "fixture-key"}
			r := httptest.NewRequestWithContext(ctx, "POST", "/", strings.NewReader(`{"model":"jev"}`))
			r.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			serveGatewayService(rec, r, p, "jev", "/systemone")
			if mode == "cancel" {
				select {
				case <-stopped:
				case <-time.After(3 * time.Second):
					t.Fatal("upstream remained active")
				}
			}
			status := 502
			if mode == "error" {
				status = 429
			}
			if rec.Code != status || strings.Contains(rec.Body.String(), "fixture-key") || rec.Header().Get("Location") != "" {
				t.Fatal("unsafe response", rec.Code)
			}
		})
	}
}

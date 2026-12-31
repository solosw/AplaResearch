package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestFetchGatewayModels(t *testing.T) {
	for _, protocol := range []string{"openai", "responses", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			const key = "sample-test-key"
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/prefix/v1/models" || strings.Contains(r.RequestURI, key) || r.Header.Get("Accept") != "application/json" {
					t.Error("incorrect model list request")
				}
				cursor := "after"
				if protocol == "anthropic" {
					cursor = "after_id"
					if r.Header.Get("Anthropic-Version") != "2023-06-01" || r.Header.Get("X-Api-Key") != key || r.Header.Get("Authorization") != "" {
						t.Error("incorrect Anthropic credentials")
					}
				} else if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("X-Api-Key") != "" || r.Header.Get("Anthropic-Version") != "" {
					t.Error("incorrect OpenAI credentials")
				}
				switch r.URL.Query().Get(cursor) {
				case "":
					io.WriteString(w, `{"data":[{"id":"model-b"},{"id":""},{"id":"bad model"},{"id":"echo-sample-test-key"},{"id":"model-a"}],"has_more":true,"last_id":"next+1"}`)
				case "next+1":
					io.WriteString(w, `{"data":[{"id":"model-b"},{"id":"model-c"}],"has_more":true}`)
				case "model-c":
					io.WriteString(w, `{"data":[{"id":"model-d"}],"has_more":false}`)
				default:
					t.Error("incorrect cursor")
				}
			}))
			defer upstream.Close()
			models, err := fetchGatewayModels(t.Context(), gatewayProvider{BaseURL: upstream.URL + "/prefix/v1", Upstream: protocol, APIKey: key})
			if err != nil || !slices.Equal(models, []string{"model-b", "model-a", "model-c", "model-d"}) {
				t.Fatal("invalid model list", err)
			}
		})
	}
}

func TestFetchGatewayModelsSafety(t *testing.T) {
	for _, mode := range []string{"empty", "cancel", "redirect", "error", "malformed", "tooLarge", "tooMany", "cursorLoop", "secretCursor"} {
		t.Run(mode, func(t *testing.T) {
			const secret = "fixture-secret"
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/models" || strings.Contains(r.RequestURI, secret) {
					t.Error("unsafe model request")
					return
				}
				switch mode {
				case "empty":
					if r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" {
						t.Error("unexpected credentials")
					}
					io.WriteString(w, `{"data":[]}`)
				case "cancel":
					t.Error("cancelled request reached upstream")
				case "redirect":
					http.Redirect(w, r, "/other", 307)
				case "error":
					http.Error(w, secret, 401)
				case "malformed":
					io.WriteString(w, `{"error":"fixture-secret"}`)
				case "tooLarge":
					io.WriteString(w, `{"data":[]}`+strings.Repeat(" ", 4<<20))
				case "tooMany":
					io.WriteString(w, `{"data":[{"id":"one"}`)
					for i := range 4096 {
						fmt.Fprintf(w, `,{"id":"test-%d"}`, i)
					}
					io.WriteString(w, `]}`)
				case "cursorLoop":
					io.WriteString(w, `{"data":[{"id":"a"}],"has_more":true,"last_id":"a"}`)
				case "secretCursor":
					io.WriteString(w, `{"data":[],"has_more":true,"last_id":"fixture-secret"}`)
				}
			}))
			defer upstream.Close()
			provider := gatewayProvider{BaseURL: upstream.URL, Upstream: "openai", APIKey: secret}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			if mode == "empty" {
				provider.APIKey = ""
			}
			models, err := fetchGatewayModels(ctx, provider)
			if mode == "empty" {
				if err != nil || models == nil || len(models) != 0 {
					t.Error("expected empty list", err)
				}
				return
			}
			if err == nil || models != nil || strings.Contains(err.Error(), secret) {
				t.Fatal("expected redacted error without partial results")
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Error("cancellation lost")
			}
		})
	}
}

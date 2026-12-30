package workdocument

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestOpenURLRequiresCurrentConfirmation(t *testing.T) {
	for _, address := range []string{"https://example.org/a%20b?one=1&two=2#heading", "http://[::1]:8080/测试"} {
		alive := true
		current := func() bool { return alive }
		var prompts, launches int
		confirm := func(_ context.Context, message string) error {
			prompts++
			if !strings.Contains(message, "demo") || !strings.HasSuffix(message, address) {
				t.Fatal(message)
			}
			return nil
		}
		launch := func(got string) error {
			launches++
			if got != address {
				t.Fatal(got)
			}
			return nil
		}
		if err := openURL(t.Context(), "demo", address, current, confirm, launch); err != nil {
			t.Fatal(err)
		}
		deny := errors.New("denied")
		if err := openURL(t.Context(), "demo", address, current, func(context.Context, string) error { return deny }, launch); !errors.Is(err, deny) {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if err := openURL(ctx, "demo", address, current, func(context.Context, string) error { cancel(); return nil }, launch); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err := openURL(t.Context(), "demo", address, current, func(context.Context, string) error { alive = false; return nil }, launch); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err := openURL(t.Context(), "demo", address, current, confirm, launch); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if prompts != 1 || launches != 1 {
			t.Fatal(prompts, launches)
		}
	}
}

func TestOpenURLRejectsInvalidDestinations(t *testing.T) {
	for _, address := range []string{"file:///tmp/file", "javascript:alert(1)", "data:text/html,hello", "//example.org", "http:relative", "https:///path", "https://:443/", "https://user@host/", "https://host:65536/", "https://host:0/", "https://host\\x", "https://host/\nhello", "https://host/?a=%0d", "https://host/\u202eabc", "https://host/%E2%80%AEabc", "https://host/" + strings.Repeat("x", 4096)} {
		err := openURL(t.Context(), "demo", address, func() bool { return true }, func(context.Context, string) error { t.Fatal("unexpected prompt for", address); return nil }, func(string) error { t.Fatal("unexpected launch"); return nil })
		if err == nil {
			t.Fatal(address)
		}
	}
}

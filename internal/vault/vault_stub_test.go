//go:build !darwin || ios || !cgo

package vault

import "testing"

func TestUnavailable(t *testing.T) {
	if Available() {
		t.Fatal("unexpected keychain support")
	}
	if value, err := Get("example"); value != "" || err != errUnavailable {
		t.Error("Get did not report an unavailable keychain")
	}
}

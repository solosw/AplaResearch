//go:build !darwin || ios || !cgo

package vault

import "errors"

var errUnavailable = errors.New("SSH keychain unavailable on this build")

func Available() bool            { return false }
func get(string) (string, error) { return "", errUnavailable }
func put(string, string) error   { return errUnavailable }
func remove(string) error        { return errUnavailable }

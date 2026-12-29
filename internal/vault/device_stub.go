//go:build !windows && (!darwin || ios || !cgo)

package vault

import "errors"

var errUnavailable = errors.New("system credential store unavailable")

const DeviceAvailable = false

func DeviceGet(string) ([]byte, error) { return nil, errUnavailable }
func DevicePut(string, []byte) error   { return errUnavailable }
func DeviceDelete(string) error        { return errUnavailable }

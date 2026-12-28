//go:build !windows && (!darwin || ios || !cgo)

package vault

const DeviceAvailable = false

func DeviceGet(string) ([]byte, error) { return nil, errUnavailable }
func DevicePut(string, []byte) error   { return errUnavailable }
func DeviceDelete(string) error        { return errUnavailable }

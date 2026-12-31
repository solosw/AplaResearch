//go:build !windows && (!darwin || ios || !cgo)

package pages

import "gioui.org/app"

type nativeDrop struct{}

func (*nativeDrop) event(*app.Window, app.ViewEvent, func(string, int, int, []string)) {}
func (*nativeDrop) close()                                                             {}

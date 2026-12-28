//go:build !windows && (!darwin || ios || !cgo)

package pages

import (
	"image"

	"gioui.org/app"
)

type nativeDrop struct{}

func (*nativeDrop) event(*app.Window, app.ViewEvent, func(string, int, int, []string)) {}
func (*nativeDrop) close()                                                             {}

type vueView struct{}

func (*vueView) failure() string                  { return "" }
func (*vueView) event(*app.Window, app.ViewEvent) {}
func (*vueView) available() bool                  { return false }
func (*vueView) place(C, string, image.Rectangle) {}
func (*vueView) show(string, image.Rectangle)     {}
func (*vueView) close()                           {}

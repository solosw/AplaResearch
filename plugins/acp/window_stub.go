//go:build !darwin || ios || !cgo

package main

import "errors"

const nativeWindow = false

func closeWindow() {}

func showWindow(address string) error {
	return errors.New("独立对话窗口仅支持启用 cgo 的 macOS 桌面版")
}

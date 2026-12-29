// Package nativeprompt serializes native permission prompts across all WebViews.
package nativeprompt

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

var confirming = make(chan struct{}, 1)

func Confirm(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if message == "" || !utf8.ValidString(message) || strings.ContainsRune(message, 0) {
		return errors.New("无效的权限请求")
	}
	select {
	case confirming <- struct{}{}:
		defer func() { <-confirming }()
	default:
		return errors.New("请先完成当前权限确认")
	}
	if !ask(ctx, message) {
		return errors.New("未授予权限")
	}
	return ctx.Err()
}

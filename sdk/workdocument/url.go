package workdocument

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/solosw/AplaResearch/sdk/nativeprompt"
)

// OpenURL confirms each destination on the desktop. The caller owns the page
// binding and must recheck it after the native prompt returns.
func OpenURL(ctx context.Context, owner, address string, current func() bool) error {
	return openURL(ctx, owner, address, current, nativeprompt.Confirm, launchURL)
}

func openURL(ctx context.Context, owner, address string, current func() bool, confirm func(context.Context, string) error, open func(string) error) error {
	invalid := errors.New("只能打开不含登录信息的 HTTP 或 HTTPS 网页链接")
	if unsafeText(owner) || unsafeText(address) || strings.ContainsAny(address, "\\\"<>") || strings.IndexFunc(address, unicode.IsSpace) >= 0 {
		return invalid
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") {
		return invalid
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return invalid
		}
	}
	if decoded, err := url.PathUnescape(address); err != nil || unsafeText(decoded) {
		return invalid
	}
	if ctx.Err() != nil || !current() {
		return context.Canceled
	}
	if err := confirm(ctx, "插件「"+owner+"」请求用本机浏览器打开网页。\n\n"+address); err != nil {
		return err
	}
	if ctx.Err() != nil || !current() {
		return context.Canceled
	}
	if err := open(address); err != nil {
		return errors.New("无法启动系统浏览器")
	}
	return nil
}

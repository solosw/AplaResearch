//go:build !windows && (!darwin || !cgo)

package pages

import (
	"context"
	"errors"
)

func nativeUploadFiles(context.Context) ([]string, error) {
	return nil, errors.New("此平台不支持文件选择器，请将本机文件拖到文件树上传")
}

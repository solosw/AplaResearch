package pages

import (
	"context"
	"errors"
)

const uploadPickerLimit = 64

var (
	uploadPickerBusy        = make(chan struct{}, 1)
	errUploadSelectionLimit = errors.New("每次最多选择 64 个文件")
)

// Called off the UI thread. A selection belongs only to the original workspace.
func pickUploadFiles(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case uploadPickerBusy <- struct{}{}:
		defer func() { <-uploadPickerBusy }()
	default:
		return nil, errors.New("请先完成当前文件选择")
	}
	paths, err := nativeUploadFiles(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return paths, err
}

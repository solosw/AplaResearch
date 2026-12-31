package pages

import (
	"context"
	"errors"
	"testing"
)

func TestUploadPickerCancelledOrBusy(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if paths, err := pickUploadFiles(ctx); !errors.Is(err, context.Canceled) || paths != nil {
		t.Fatalf("cancelled selection returned %q, %v", paths, err)
	}
	uploadPickerBusy <- struct{}{}
	defer func() { <-uploadPickerBusy }()
	if paths, err := pickUploadFiles(t.Context()); err == nil || paths != nil {
		t.Fatalf("concurrent selection returned %q, %v", paths, err)
	}
}

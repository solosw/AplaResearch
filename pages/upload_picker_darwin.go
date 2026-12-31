//go:build darwin && cgo

package pages

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

// The panel and cancellation state are confined to the AppKit queue.
static NSOpenPanel *uploadPanel;
static uint64_t uploadToken, cancelledUploadToken;

static void cancelUploadPanel(uint64_t token) {
 dispatch_async(dispatch_get_main_queue(), ^{
  if (token > cancelledUploadToken) cancelledUploadToken = token;
  if (uploadToken == token) [uploadPanel cancel:nil];
 });
}

static char *chooseUploadFiles(uint64_t token, int limit) {
 dispatch_semaphore_t done = dispatch_semaphore_create(0);
 __block char *selection = NULL;
 dispatch_async(dispatch_get_main_queue(), ^{
  @autoreleasepool {
   if (token <= cancelledUploadToken) {
    dispatch_semaphore_signal(done);
    return;
   }
   NSOpenPanel *panel = [NSOpenPanel openPanel];
   panel.canChooseDirectories = NO;
   panel.canChooseFiles = YES;
   panel.allowsMultipleSelection = YES;
   panel.resolvesAliases = NO;
   panel.title = @"选择要上传的文件";
   uploadPanel = panel;
   uploadToken = token;
   [panel beginWithCompletionHandler:^(NSModalResponse response) {
    if (response == NSModalResponseOK) {
     if (panel.URLs.count > limit) {
      selection = strdup("limit");
     } else {
      NSMutableArray *paths = [NSMutableArray array];
      for (NSURL *url in panel.URLs) [paths addObject:url.path];
      NSData *data = [NSJSONSerialization dataWithJSONObject:paths options:0 error:nil];
      selection = data ? strndup(data.bytes, data.length) : strdup("error");
     }
    }
    uploadPanel = nil;
    dispatch_semaphore_signal(done);
   }];
  }
 });
 dispatch_semaphore_wait(done, DISPATCH_TIME_FOREVER);
 dispatch_release(done);
 return selection;
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"unsafe"
)

func nativeUploadFiles(ctx context.Context) ([]string, error) {
	token := C.uint64_t(folderToken.Add(1))
	stop := context.AfterFunc(ctx, func() { C.cancelUploadPanel(token) })
	defer stop()
	result := C.chooseUploadFiles(token, uploadPickerLimit)
	if result == nil {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(result))
	data := C.GoString(result)
	if data == "limit" {
		return nil, errUploadSelectionLimit
	}
	var paths []string
	if err := json.Unmarshal([]byte(data), &paths); err != nil {
		return nil, err
	}
	return paths, nil
}

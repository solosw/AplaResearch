//go:build darwin && cgo

package pages

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

// Only the AppKit main queue touches the panel. A stale cancellation must
// never dismiss the next connection's dialog.
static NSOpenPanel *activeFolderPanel;
static uint64_t activeFolderToken;

static void cancelFolder(uint64_t token) {
 dispatch_async(dispatch_get_main_queue(), ^{
  if (activeFolderToken == token) [activeFolderPanel cancel:nil];
 });
}

static char *chooseFolder(const char *start, uint64_t token) {
 dispatch_semaphore_t done = dispatch_semaphore_create(0);
 __block char *selection = NULL;
 dispatch_async(dispatch_get_main_queue(), ^{
  @autoreleasepool {
   NSOpenPanel *panel = [NSOpenPanel openPanel];
   panel.canChooseDirectories = YES;
   panel.canChooseFiles = NO;
   panel.allowsMultipleSelection = NO;
   panel.prompt = @"打开";
   panel.title = @"打开文件夹";
   panel.directoryURL = [NSURL fileURLWithPath:[NSString stringWithUTF8String:start] isDirectory:YES];
   activeFolderPanel = panel;
   activeFolderToken = token;
   [panel beginWithCompletionHandler:^(NSModalResponse response) {
    if (response == NSModalResponseOK && panel.URL) selection = strdup(panel.URL.fileSystemRepresentation);
    if (activeFolderToken == token) activeFolderPanel = nil;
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
	"os"
	"path/filepath"
	"sync/atomic"
	"unsafe"
)

var folderToken atomic.Uint64

func init() {
	nativeFolder = func(ctx context.Context) (string, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		start := filepath.Join(home, "Desktop")
		if info, err := os.Stat(start); err != nil || !info.IsDir() {
			start = home
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		initial := C.CString(start)
		defer C.free(unsafe.Pointer(initial))
		token := C.uint64_t(folderToken.Add(1))
		stop := context.AfterFunc(ctx, func() { C.cancelFolder(token) })
		defer stop()
		selected := C.chooseFolder(initial, token)
		if selected == nil {
			return "", nil
		}
		defer C.free(unsafe.Pointer(selected))
		return C.GoString(selected), nil
	}
}

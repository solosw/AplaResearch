//go:build darwin && !ios && cgo

#import <AppKit/AppKit.h>
#import <objc/runtime.h>

extern void aplaDropEmit(uint64_t token, const char *phase, int x, int y, const char **paths, int count);

enum { AplaDropLimit = 64 };
static char dropKey;

@interface AplaFileDrag : NSObject {
@public
    uint64_t token;
    BOOL active;
    NSPoint position;
}
@end
@implementation AplaFileDrag
@end

// Gio v0.10.3 has no file drop destination. Register the existing content view
// so WKWebView children retain their own drag handling and mouse routing.
@interface GioView : NSView
@end

static BOOL acceptsFiles(NSView *view, id<NSDraggingInfo> sender) {
    NSPoint point = [view.superview convertPoint:sender.draggingLocation fromView:nil];
    if ([view hitTest:point] != view || !(sender.draggingSourceOperationMask & NSDragOperationCopy)) return NO;
    NSUInteger count = sender.draggingPasteboard.pasteboardItems.count;
    return count > 0 && count <= AplaDropLimit;
}

static void emitDrag(NSView *view, id<NSDraggingInfo> sender, const char *phase, const char **paths, int count) {
    AplaFileDrag *drag = objc_getAssociatedObject(view, &dropKey);
    if (!drag || !drag->active) return;
    if (sender) {
        NSPoint p = [view convertPoint:sender.draggingLocation fromView:nil];
        drag->position = [view convertPointToBacking:NSMakePoint(p.x, NSMaxY(view.bounds) - p.y)];
    }
    aplaDropEmit(drag->token, phase, floor(drag->position.x), floor(drag->position.y), paths, count);
    if (strcmp(phase, "enter") && strcmp(phase, "over")) drag->active = NO;
}

@implementation GioView (AplaFileDrop)
- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)sender {
    return [self draggingUpdated:sender];
}

- (NSDragOperation)draggingUpdated:(id<NSDraggingInfo>)sender {
    AplaFileDrag *drag = objc_getAssociatedObject(self, &dropKey);
    if (!drag || !acceptsFiles(self, sender)) {
        emitDrag(self, sender, "leave", NULL, 0);
        return NSDragOperationNone;
    }
    BOOL entering = !drag->active;
    drag->active = YES;
    emitDrag(self, sender, entering ? "enter" : "over", NULL, 0);
    return NSDragOperationCopy;
}

- (BOOL)wantsPeriodicDraggingUpdates { return NO; }

- (void)draggingExited:(id<NSDraggingInfo>)sender {
    emitDrag(self, sender, "leave", NULL, 0);
}

- (void)draggingEnded:(id<NSDraggingInfo>)sender {
    emitDrag(self, sender, "cancel", NULL, 0);
}

- (BOOL)performDragOperation:(id<NSDraggingInfo>)sender {
    AplaFileDrag *drag = objc_getAssociatedObject(self, &dropKey);
    if (!drag || !drag->active) return NO;
    NSPasteboard *board = sender.draggingPasteboard;
    NSArray<NSURL *> *urls = acceptsFiles(self, sender) ? [board readObjectsForClasses:@[[NSURL class]]
                                                 options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}] : nil;
    if (!urls.count || urls.count > AplaDropLimit || urls.count != board.pasteboardItems.count) {
        emitDrag(self, sender, "cancel", NULL, 0);
        return NO;
    }
    const char *paths[AplaDropLimit];
    int count = 0;
    for (NSURL *url in urls) {
        NSString *path = url.path;
        const char *name = path.UTF8String;
        if (!url.isFileURL || (url.host.length && ![url.host isEqualToString:@"localhost"]) ||
            ![path hasPrefix:@"/"] || !name || strlen(name) != [path lengthOfBytesUsingEncoding:NSUTF8StringEncoding]) {
            emitDrag(self, sender, "cancel", NULL, 0);
            return NO;
        }
        paths[count++] = name;
    }
    emitDrag(self, sender, "drop", paths, count);
    return YES;
}
@end

// Gio may be waiting on the main queue during a frame. Keep the view alive
// through asynchronous unregistration, even after its AppKitViewEvent expires.
void aplaDropAttach(uintptr_t parent, uint64_t token) {
    NSView *view = [(NSView *)parent retain];
    dispatch_async(dispatch_get_main_queue(), ^{
        AplaFileDrag *drag = [[AplaFileDrag alloc] init];
        drag->token = token;
        objc_setAssociatedObject(view, &dropKey, drag, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        [drag release];
        [view registerForDraggedTypes:@[NSPasteboardTypeFileURL]];
    });
}

void aplaDropDetach(uintptr_t parent) {
    dispatch_async(dispatch_get_main_queue(), ^{
        NSView *view = (NSView *)parent;
        [view unregisterDraggedTypes];
        objc_setAssociatedObject(view, &dropKey, nil, OBJC_ASSOCIATION_ASSIGN);
        [view release];
    });
}

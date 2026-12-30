//go:build darwin && !ios && cgo

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

@interface ACPWindowDelegate : NSObject <NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate>
@property(nonatomic, copy) NSString *address;
@end

@implementation ACPWindowDelegate
- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    BOOL allow = action.targetFrame.mainFrame && [action.request.HTTPMethod isEqualToString:@"GET"] &&
        [action.request.URL.absoluteString isEqualToString:self.address];
    if (@available(macOS 11.3, *)) {
        if (action.shouldPerformDownload) allow = NO;
    }
    decide(allow ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationResponse:(WKNavigationResponse *)response decisionHandler:(void (^)(WKNavigationResponsePolicy))decide {
    BOOL allow = response.forMainFrame && response.canShowMIMEType &&
        [response.response.MIMEType isEqualToString:@"text/html"] &&
        [response.response.URL.absoluteString isEqualToString:self.address];
    decide(allow ? WKNavigationResponsePolicyAllow : WKNavigationResponsePolicyCancel);
}

- (WKWebView *)webView:(WKWebView *)web createWebViewWithConfiguration:(WKWebViewConfiguration *)config forNavigationAction:(WKNavigationAction *)action windowFeatures:(WKWindowFeatures *)features {
    return nil;
}

- (void)webView:(WKWebView *)web runOpenPanelWithParameters:(WKOpenPanelParameters *)params initiatedByFrame:(WKFrameInfo *)frame completionHandler:(void (^)(NSArray<NSURL *> *))complete {
    complete(nil);
}

// Return control to Go so the Agent can be shut down before the process exits.
- (void)windowWillClose:(NSNotification *)notification {
    [NSApp stop:nil];
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)sender {
    [sender stop:nil];
    return NSTerminateCancel;
}

- (void)dealloc {
    [_address release];
    [super dealloc];
}
@end

static NSMenu *addMenu(NSMenu *bar, NSString *title) {
    NSMenuItem *item = [bar addItemWithTitle:title action:NULL keyEquivalent:@""];
    NSMenu *menu = [[[NSMenu alloc] initWithTitle:title] autorelease];
    item.submenu = menu;
    return menu;
}

static void installMenu(void) {
    NSMenu *bar = [[[NSMenu alloc] initWithTitle:@""] autorelease];
    NSMenu *app = addMenu(bar, @"AI 对话");
    [app addItemWithTitle:@"关闭窗口" action:@selector(performClose:) keyEquivalent:@"w"];
    [app addItemWithTitle:@"退出对话" action:@selector(terminate:) keyEquivalent:@"q"];
    NSMenu *edit = addMenu(bar, @"编辑");
    [edit addItemWithTitle:@"撤销" action:@selector(undo:) keyEquivalent:@"z"];
    NSMenuItem *redo = [edit addItemWithTitle:@"重做" action:@selector(redo:) keyEquivalent:@"z"];
    redo.keyEquivalentModifierMask = NSEventModifierFlagCommand | NSEventModifierFlagShift;
    [edit addItem:[NSMenuItem separatorItem]];
    [edit addItemWithTitle:@"剪切" action:@selector(cut:) keyEquivalent:@"x"];
    [edit addItemWithTitle:@"复制" action:@selector(copy:) keyEquivalent:@"c"];
    [edit addItemWithTitle:@"粘贴" action:@selector(paste:) keyEquivalent:@"v"];
    [edit addItemWithTitle:@"全选" action:@selector(selectAll:) keyEquivalent:@"a"];
    NSApp.mainMenu = bar;
}

// The controller runs on a Go thread. Post an event so AppKit also wakes
// when the window is hidden and no native input is pending.
void acpCloseWindow(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
            location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil
            subtype:0 data1:0 data2:0] atStart:YES];
    });
}

void acpRunWindow(const char *address) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        ACPWindowDelegate *delegate = [[ACPWindowDelegate alloc] init];
        delegate.address = [NSString stringWithUTF8String:address];
        NSApp.delegate = delegate;
        installMenu();

        NSScreen *screen = NSScreen.mainScreen;
        NSRect area = screen.visibleFrame;
        NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
            NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
        NSWindow *window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 475, 730)
            styleMask:style backing:NSBackingStoreBuffered defer:NO screen:screen];
        window.releasedWhenClosed = NO;
        window.delegate = delegate;
        window.title = @"AI 对话";
        window.contentMinSize = NSMakeSize(320, 360);
        // AppKit's usual window cascade is private to each process.
        int pid = NSProcessInfo.processInfo.processIdentifier;
        NSRect frame = window.frame;
        frame.size.width = MIN(NSWidth(frame), NSWidth(area));
        frame.size.height = MIN(NSHeight(frame), NSHeight(area));
        frame.origin.x = MAX(NSMinX(area), NSMaxX(area) - NSWidth(frame) - 16 - (pid % 9) * 20);
        frame.origin.y = MAX(NSMinY(area), NSMaxY(area) - NSHeight(frame) - 12 - (pid % 7) * 12);
        [window setFrame:frame display:NO];

        WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
        config.websiteDataStore = [WKWebsiteDataStore nonPersistentDataStore];
        config.preferences.javaScriptCanOpenWindowsAutomatically = NO;
        config.allowsAirPlayForMediaPlayback = NO;
        // Cancel WebKit's menu after the page's own context menu handlers run.
        WKUserScript *noMenu = [[WKUserScript alloc]
            initWithSource:@"window.addEventListener('contextmenu', event => event.preventDefault())"
            injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:NO];
        [config.userContentController addUserScript:noMenu];
        [noMenu release];
        WKWebView *web = [[WKWebView alloc] initWithFrame:window.contentView.bounds configuration:config];
        [config release];
        web.navigationDelegate = delegate;
        web.UIDelegate = delegate;
        web.allowsLinkPreview = NO;
        window.contentView = web;
        [web loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:delegate.address]]];
        [window makeKeyAndOrderFront:nil];
        [window makeFirstResponder:web];
        if (@available(macOS 14.0, *)) {
            [NSApp activate];
        } else {
            [NSApp activateIgnoringOtherApps:YES];
        }
        [NSApp run];

        [web stopLoading];
        web.navigationDelegate = nil;
        web.UIDelegate = nil;
        window.delegate = nil;
        NSApp.delegate = nil;
        [window orderOut:nil];
        [web release];
        [window release];
        [delegate release];
    }
}

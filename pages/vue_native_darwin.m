//go:build darwin && !ios && cgo

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>

@interface AplaVuePage : NSObject <WKNavigationDelegate, WKUIDelegate> {
    NSString *_address;
    WKWebView *_web;
}
- (instancetype)initWithAddress:(const char *)address;
- (void)showIn:(NSView *)parent pixels:(NSRect)pixels;
@end

@implementation AplaVuePage
- (instancetype)initWithAddress:(const char *)address {
    if ((self = [super init])) _address = [[NSString alloc] initWithUTF8String:address];
    return self;
}

- (void)hide {
    if (!_web || _web.hidden) return;
    NSResponder *focus = _web.window.firstResponder;
    if ([focus isKindOfClass:[NSView class]] && [(NSView *)focus isDescendantOf:_web]) {
        [_web.window makeFirstResponder:_web.superview];
    }
    _web.hidden = YES;
}

- (void)showIn:(NSView *)parent pixels:(NSRect)pixels {
    if (!parent.window) {
        [self hide];
        return;
    }
    // Gio measures from the top left in backing pixels, AppKit from the bottom left in points.
    NSRect frame = [parent convertRectFromBacking:pixels];
    frame.origin.y = NSMaxY(parent.bounds) - NSMaxY(frame);
    frame = NSIntersectionRect(frame, parent.bounds);
    if (NSIsEmptyRect(frame)) {
        [self hide];
        return;
    }
    if (!_web) {
        // Load WebKit on the AppKit thread only for a visible web panel.
        NSBundle *kit = [NSBundle bundleWithPath:@"/System/Library/Frameworks/WebKit.framework"];
        WKWebViewConfiguration *config = [[[kit classNamed:@"WKWebViewConfiguration"] alloc] init];
        config.websiteDataStore = [[kit classNamed:@"WKWebsiteDataStore"] nonPersistentDataStore];
        config.preferences.javaScriptCanOpenWindowsAutomatically = NO;
        config.allowsAirPlayForMediaPlayback = NO;
        // Cancel WebKit's menu after the page's own context menu handlers run.
        WKUserScript *noMenu = [[[kit classNamed:@"WKUserScript"] alloc]
            initWithSource:@"window.addEventListener('contextmenu', event => event.preventDefault())"
            injectionTime:WKUserScriptInjectionTimeAtDocumentStart forMainFrameOnly:NO];
        [config.userContentController addUserScript:noMenu];
        [noMenu release];
        _web = [[[kit classNamed:@"WKWebView"] alloc] initWithFrame:frame configuration:config];
        [config release];
        _web.navigationDelegate = self;
        _web.UIDelegate = self;
        _web.allowsLinkPreview = NO;
        // Keep the themed Gio surface visible while WebKit prepares its first frame.
        _web.alphaValue = 0;
        [parent addSubview:_web];
        [_web loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:_address]]];
    }
    if (!NSEqualRects(frame, _web.frame)) _web.frame = frame;
    if (_web.hidden) _web.hidden = NO;
}

- (void)webView:(WKWebView *)web didFinishNavigation:(WKNavigation *)navigation {
    web.alphaValue = 1;
}

- (void)webView:(WKWebView *)web didFailNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    web.alphaValue = 1;
}

- (void)webView:(WKWebView *)web didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    web.alphaValue = 1;
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationAction:(WKNavigationAction *)action decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    BOOL allow = action.targetFrame.mainFrame && [action.request.HTTPMethod isEqualToString:@"GET"] &&
        [action.request.URL.absoluteString isEqualToString:_address];
    if (@available(macOS 11.3, *)) {
        if (action.shouldPerformDownload) allow = NO;
    }
    decide(allow ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)webView:(WKWebView *)web decidePolicyForNavigationResponse:(WKNavigationResponse *)response decisionHandler:(void (^)(WKNavigationResponsePolicy))decide {
    BOOL allow = response.forMainFrame && response.canShowMIMEType &&
        [response.response.MIMEType isEqualToString:@"text/html"] &&
        [response.response.URL.absoluteString isEqualToString:_address];
    decide(allow ? WKNavigationResponsePolicyAllow : WKNavigationResponsePolicyCancel);
}

- (void)webView:(WKWebView *)web runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters initiatedByFrame:(WKFrameInfo *)frame completionHandler:(void (^)(NSArray<NSURL *> *))complete {
    complete(nil);
}

- (void)webView:(WKWebView *)web requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin initiatedByFrame:(WKFrameInfo *)frame type:(WKMediaCaptureType)type decisionHandler:(void (^)(WKPermissionDecision))decide {
    decide(WKPermissionDecisionDeny);
}

- (void)dealloc {
    [self hide];
    [_web stopLoading];
    _web.navigationDelegate = nil;
    _web.UIDelegate = nil;
    [_web removeFromSuperview];
    [_web release];
    [_address release];
    [super dealloc];
}
@end

uintptr_t aplaVueNew(const char *url) {
    return (uintptr_t)[[AplaVuePage alloc] initWithAddress:url];
}

// Gio can be waiting for Frame on the main thread. Never synchronously dispatch
// back to it. The copied blocks retain the page and parent until they run.
void aplaVueShow(uintptr_t ref, uintptr_t parentRef, int x, int y, int width, int height) {
    AplaVuePage *page = (AplaVuePage *)ref;
    NSView *parent = (NSView *)parentRef;
    dispatch_async(dispatch_get_main_queue(), ^{
        [page showIn:parent pixels:NSMakeRect(x, y, width, height)];
    });
}

void aplaVueClose(uintptr_t ref) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [(AplaVuePage *)ref release];
    });
}

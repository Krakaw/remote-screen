#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#import "_cgo_export.h"

void showSettings(void);

int isAppBundle(void) {
    @autoreleasepool {
        return [NSBundle.mainBundle.bundleIdentifier isEqualToString:@"com.krakaw.RemoteScreen"];
    }
}

void startupAlert(const char *message) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp activateIgnoringOtherApps:YES];
        NSAlert *alert = [NSAlert new];
        alert.messageText = @"Remote Screen couldn’t start";
        alert.informativeText = [NSString stringWithUTF8String:message];
        [alert runModal];
    }
}

// Return from NSApp.run so Go can stop the sessions and wait for capture children.
void stopApp(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApp stop:nil];
        [NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined
            location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil
            subtype:0 data1:0 data2:0] atStart:YES];
    });
}

@interface RemoteScreenApp : NSObject <NSApplicationDelegate, NSMenuDelegate, NSWindowDelegate, WKNavigationDelegate>
@property uintptr_t host;
@property BOOL showInitially;
@property(strong) NSWindow *desktop;
@property(weak) id<NSWindowDelegate> desktopDelegate;
@property(strong) NSURL *dashboard;
@property(strong) NSStatusItem *item;
@property(strong) NSTimer *inputTimer;
@property NSInteger inputState;
@property(strong) NSWindow *window;
@end

@implementation RemoteScreenApp
- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    [self installMenu];
    if (self.showInitially) [self openDashboard:nil];
}

- (void)settings:(id)sender { showSettings(); }

- (void)installMenu {
    self.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
    NSImage *icon = [NSImage imageWithSystemSymbolName:@"display.2" accessibilityDescription:@"Remote Screen"];
    if (!icon) icon = [NSImage imageWithSystemSymbolName:@"display" accessibilityDescription:@"Remote Screen"];
    icon.template = YES;
    self.item.button.image = icon;
    self.item.button.toolTip = @"Remote Screen";

    NSMenu *menu = [NSMenu new];
    menu.delegate = self;
    [menu addItemWithTitle:@"Remote Screen" action:nil keyEquivalent:@""];
    [menu addItem:NSMenuItem.separatorItem];
    if (self.desktop) {
        [menu addItemWithTitle:@"Open Remote Screen" action:@selector(openDesktop:) keyEquivalent:@"o"].target = self;
    }
    [menu addItemWithTitle:@"Open Dashboard" action:@selector(openDashboard:) keyEquivalent:@""].target = self;
    [menu addItemWithTitle:@"Copy Pairing Code" action:@selector(copyCode:) keyEquivalent:@""].target = self;
    [menu addItemWithTitle:@"Settings…" action:@selector(settings:) keyEquivalent:@","].target = self;
    [menu addItemWithTitle:@"Display Settings…" action:@selector(displaySettings:) keyEquivalent:@""].target = self;
    [menu addItem:NSMenuItem.separatorItem];
    [menu addItemWithTitle:@"Quit Remote Screen" action:@selector(terminate:) keyEquivalent:@"q"];
    self.item.menu = menu;
    self.item.button.imagePosition = NSImageLeft;
    self.inputTimer = [NSTimer scheduledTimerWithTimeInterval:0.2 target:self
        selector:@selector(updateInput:) userInfo:nil repeats:YES];

    // Keyboard commands in the dashboard of a menu bar-only app.
    NSMenu *main = [NSMenu new];
    NSMenu *commands = [NSMenu new];
    [commands addItemWithTitle:@"Settings…" action:@selector(settings:) keyEquivalent:@","].target = self;
    [commands addItemWithTitle:@"Close" action:@selector(performClose:) keyEquivalent:@"w"];
    [commands addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [commands addItemWithTitle:@"Quit Remote Screen" action:@selector(terminate:) keyEquivalent:@"q"];
    [main addItemWithTitle:@"Remote Screen" action:nil keyEquivalent:@""].submenu = commands;
    NSApp.mainMenu = main;
}

- (void)updateInput:(NSTimer *)timer {
    int state = hostInputState(self.host);
    if (state == self.inputState) return;
    self.inputState = state;
    NSArray *titles = @[@"", @" Review", @" …", @" Mac", @" Linux", @" Paired"];
    self.item.button.title = titles[state];
    self.item.button.toolTip = state == 1 ? @"Review the input request in the dashboard" :
        state == 5 ? @"Waiting for the paired Linux viewer" :
        state > 2 ? @"Ctrl + Option + Space to switch computers" : @"Remote Screen";
}

- (void)removeMenu {
    [self.inputTimer invalidate];
    [NSStatusBar.systemStatusBar removeStatusItem:self.item];
}

- (void)openDesktop:(id)sender {
    if (NSApp.activationPolicy == NSApplicationActivationPolicyAccessory) {
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
    }
    [NSApp activateIgnoringOtherApps:YES];
    [self.desktop makeKeyAndOrderFront:nil];
}

- (BOOL)windowShouldClose:(NSWindow *)window {
    if (window != self.desktop) return YES;
    [window orderOut:nil];
    return NO;
}

- (void)menuNeedsUpdate:(NSMenu *)menu {
    int count = hostDisplayCount(self.host);
    [menu itemAtIndex:0].title = [NSString stringWithFormat:@"Remote Screen · %d display%@", count, count == 1 ? @"" : @"s"];
}

- (void)copyCode:(id)sender {
    char *code = hostPairingCode(self.host);
    NSPasteboard *board = NSPasteboard.generalPasteboard;
    [board clearContents];
    [board setString:[NSString stringWithUTF8String:code] forType:NSPasteboardTypeString];
    free(code);
}

- (void)displaySettings:(id)sender {
    [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.Displays-Settings.extension"]];
}

- (void)openDashboard:(id)sender {
    if (!self.window) {
        NSWindowStyleMask style = NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                                  NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable;
        self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 960, 800)
            styleMask:style backing:NSBackingStoreBuffered defer:NO];
        self.window.releasedWhenClosed = NO;
        self.window.delegate = self;
        self.window.title = @"Remote Screen";
        self.window.contentMinSize = NSMakeSize(480, 440);
        WKWebViewConfiguration *config = [WKWebViewConfiguration new];
        config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
        WKWebView *view = [[WKWebView alloc] initWithFrame:self.window.contentView.bounds configuration:config];
        view.navigationDelegate = self;
        self.window.contentView = view;
        [self.window center];
        [view loadRequest:[NSURLRequest requestWithURL:self.dashboard]];
    }
    [NSApp activateIgnoringOtherApps:YES];
    [self.window makeKeyAndOrderFront:nil];
}

- (void)webView:(WKWebView *)view decidePolicyForNavigationAction:(WKNavigationAction *)action
        decisionHandler:(void (^)(WKNavigationActionPolicy))decide {
    NSURL *url = action.request.URL;
    if ([url.absoluteString hasPrefix:[self.dashboard.absoluteString stringByAppendingString:@"downloads/"]]) {
        [NSWorkspace.sharedWorkspace openURL:url];
    }
    decide([url isEqual:self.dashboard] ? WKNavigationActionPolicyAllow : WKNavigationActionPolicyCancel);
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)view {
    [view reload];
}

- (void)windowWillClose:(NSNotification *)notification {
    self.window = nil;
}

- (BOOL)applicationShouldHandleReopen:(NSApplication *)app hasVisibleWindows:(BOOL)visible {
    [self openDashboard:nil];
    return NO;
}

- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)app {
    stopApp();
    return NSTerminateCancel;
}
@end

void runApp(uintptr_t handle, const char *dashboard, int show) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        RemoteScreenApp *delegate = [RemoteScreenApp new];
        delegate.host = handle;
        delegate.dashboard = [NSURL URLWithString:[NSString stringWithUTF8String:dashboard]];
        delegate.showInitially = show;
        NSApp.delegate = delegate;
        [NSApp run];
        [delegate removeMenu];
        NSApp.delegate = nil;
    }
}

// The role picker and host share the same main-thread event loop. Only
// intercept the desktop close button while the menu can bring it back.
static RemoteScreenApp *hostMenu;

void attachHostMenu(uintptr_t handle, const char *dashboard) {
    @autoreleasepool {
        hostMenu = [RemoteScreenApp new];
        hostMenu.host = handle;
        hostMenu.dashboard = [NSURL URLWithString:[NSString stringWithUTF8String:dashboard]];
    // A paired launch can start hosting before the first window appears.
    // Settings and dashboard windows must never become the desktop window.
    for (NSWindow *candidate in NSApp.windows) {
        if ([candidate.identifier isEqualToString:@"RemoteScreenDesktop"]) {
            hostMenu.desktop = candidate;
            break;
        }
    }
    if (!hostMenu.desktop) hostMenu.desktop = NSApp.mainWindow;
        hostMenu.desktopDelegate = hostMenu.desktop.delegate;
        hostMenu.desktop.delegate = hostMenu;
        [hostMenu installMenu];
    }
}

void showHostDashboard(void) {
    @autoreleasepool {
        [hostMenu openDashboard:nil];
    }
}

void detachHostMenu(void) {
    @autoreleasepool {
        [hostMenu removeMenu];
        [hostMenu.window close];
        hostMenu.desktop.delegate = hostMenu.desktopDelegate;
        [hostMenu openDesktop:nil];
        hostMenu = nil;
    }
}

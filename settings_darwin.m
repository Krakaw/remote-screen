#import <AppKit/AppKit.h>
#import <ServiceManagement/ServiceManagement.h>

@interface RSSettings : NSWindowController <NSWindowDelegate>
@property(strong) NSButton *launch;
@property(strong) NSButton *quiet;
@property(strong) NSTextField *detail;
@end

@implementation RSSettings
- (instancetype)init {
    NSPanel *panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0, 0, 424, 222)
        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable
        backing:NSBackingStoreBuffered defer:NO];
    self = [super initWithWindow:panel];
    if (!self) return nil;
    panel.title = @"Remote Screen Settings";
    panel.delegate = self;
    panel.releasedWhenClosed = NO;
    [panel center];

    self.launch = [NSButton checkboxWithTitle:@"Start Remote Screen at login"
        target:self action:@selector(changeLogin:)];
    self.launch.frame = NSMakeRect(22, 175, 380, 24);
    [panel.contentView addSubview:self.launch];

    self.quiet = [NSButton checkboxWithTitle:@"Keep a paired host in the menu bar at login"
        target:self action:@selector(changeQuiet:)];
    self.quiet.frame = NSMakeRect(40, 141, 370, 24);
    [panel.contentView addSubview:self.quiet];

    self.detail = [NSTextField wrappingLabelWithString:@""];
    self.detail.textColor = NSColor.secondaryLabelColor;
    self.detail.frame = NSMakeRect(40, 62, 360, 68);
    [panel.contentView addSubview:self.detail];

    NSButton *manage = [NSButton buttonWithTitle:@"Open Login Items…" target:self action:@selector(manage:)];
    manage.frame = NSMakeRect(17, 15, 178, 32);
    [panel.contentView addSubview:manage];
    NSButton *done = [NSButton buttonWithTitle:@"Done" target:panel action:@selector(performClose:)];
    done.keyEquivalent = @"\r";
    done.frame = NSMakeRect(313, 15, 94, 32);
    [panel.contentView addSubview:done];
    return self;
}

- (void)windowDidBecomeKey:(NSNotification *)note {
    [self refresh];
}

- (void)refresh {
    if (@available(macOS 13.0, *)) {
        SMAppServiceStatus status = SMAppService.mainAppService.status;
        self.launch.state = status == SMAppServiceStatusEnabled ? NSControlStateValueOn : NSControlStateValueOff;
        NSString *path = NSBundle.mainBundle.bundlePath;
        BOOL installed = [path hasPrefix:@"/Applications/"] ||
            [path hasPrefix:[NSHomeDirectory() stringByAppendingString:@"/Applications/"]];
        self.launch.enabled = installed && status != SMAppServiceStatusRequiresApproval;
        self.quiet.enabled = installed && status == SMAppServiceStatusEnabled;
        self.quiet.state = [NSUserDefaults.standardUserDefaults boolForKey:@"StartPairedInMenuBar"] ?
            NSControlStateValueOn : NSControlStateValueOff;
        if (!installed)
            self.detail.stringValue = @"Drag Remote Screen to Applications and open it from there to enable launch at login.";
        else if (status == SMAppServiceStatusRequiresApproval)
            self.detail.stringValue = @"Allow Remote Screen in System Settings → Login Items to finish enabling launch at login.";
        else
            self.detail.stringValue = @"A paired Mac resumes hosting automatically. Use the menu bar icon to open Remote Screen. Without a pairing, the app asks you to choose a role.";
    }
}

- (void)changeQuiet:(NSButton *)sender {
    [NSUserDefaults.standardUserDefaults setBool:sender.state == NSControlStateValueOn
                                         forKey:@"StartPairedInMenuBar"];
}

- (void)changeLogin:(NSButton *)sender {
    if (@available(macOS 13.0, *)) {
        NSError *error = nil;
        SMAppService *app = SMAppService.mainAppService;
        BOOL ok = sender.state == NSControlStateValueOn ?
            [app registerAndReturnError:&error] : [app unregisterAndReturnError:&error];
        [self refresh];
        if (!ok && app.status != SMAppServiceStatusRequiresApproval)
            self.detail.stringValue = error.localizedDescription ?: @"Couldn’t change the login item.";
    }
}

- (void)manage:(id)sender {
    if (@available(macOS 13.0, *)) [SMAppService openSystemSettingsLoginItems];
}
@end

void showSettings(void) {
    @autoreleasepool {
        static RSSettings *settings;
        if (!settings) settings = [RSSettings new];
        [NSApp activateIgnoringOtherApps:YES];
        [settings showWindow:nil];
        [settings.window makeKeyAndOrderFront:nil];
    }
}

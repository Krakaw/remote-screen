//go:build darwin && cgo && !sdlviewer

#import <AppKit/AppKit.h>
#import <Metal/Metal.h>
#import <QuartzCore/CAMetalLayer.h>
#import <QuartzCore/CATransaction.h>
#import <CoreVideo/CoreVideo.h>

static BOOL quitting, sleeping, cursorHidden, fullscreen;

static BOOL loginLaunch(NSAppleEventDescriptor *event) {
    return event.eventID == kAEOpenApplication &&
        ([event paramDescriptorForKeyword:keyAEPropData].enumCodeValue == keyAELaunchedAsLogInItem ||
         [event paramDescriptorForKeyword:keyAELaunchedAsLogInItem].booleanValue);
}

int isFullscreen(void) { return fullscreen; }
@interface ScreenDelegate : NSObject <NSApplicationDelegate, NSWindowDelegate>
@property BOOL quietLogin;
@end
@implementation ScreenDelegate
- (void)applicationDidFinishLaunching:(NSNotification *)note {
    NSAppleEventDescriptor *event = NSAppleEventManager.sharedAppleEventManager.currentAppleEvent;
    self.quietLogin = loginLaunch(event) &&
        [NSUserDefaults.standardUserDefaults boolForKey:@"StartPairedInMenuBar"];
}

// Wait for the actual content bounds after AppKit's animation, including
// fullscreen entered via the green window button or a system shortcut.
- (void)windowDidEnterFullScreen:(NSNotification *)note { fullscreen = YES; }
- (void)windowWillExitFullScreen:(NSNotification *)note { fullscreen = NO; }
- (void)windowDidFailToExitFullScreen:(NSWindow *)sender { fullscreen = YES; }
- (BOOL)windowShouldClose:(NSWindow *)sender {
    quitting = YES;
    return NO;
}
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)app {
    quitting = YES;
    return NSTerminateCancel;
}
- (void)sleep:(NSNotification *)n {
    sleeping = YES;
}
@end

static ScreenDelegate *delegate;
static NSWindow *window;
static CAMetalLayer *video;
static CALayer *root, *tiles, *pointer, *controls;
static NSMutableDictionary<NSNumber *, CALayer *> *images;
static id<MTLCommandQueue> commands;
static CVMetalTextureCacheRef textures;
static CGRect dest;
static CGFloat scale, sw, sh;

// Metal calls the presented handler on a private thread. Keep its data
// independent of any Go object and ignore callbacks from a prior session.
static uint64_t generation;
static double displayDelay;
double presentationDelay(void) {
    @synchronized(delegate) {
        return displayDelay;
    }
}

static CALayer *layer(void) {
    CALayer *l = [CALayer layer];
    l.contentsGravity = kCAGravityResize;
    [root addSublayer:l];
    return l;
}

int openWindow(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        delegate = [ScreenDelegate new];
        NSApp.delegate = delegate;
        NSNotificationCenter *nc = NSWorkspace.sharedWorkspace.notificationCenter;
        [nc addObserver:delegate selector:@selector(sleep:) name:NSWorkspaceWillSleepNotification object:nil];
        [nc addObserver:delegate
               selector:@selector(sleep:)
                   name:NSWorkspaceScreensDidSleepNotification
                 object:nil];
        [NSApp finishLaunching];
        window =
            [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 960, 640)
                                        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable |
                                                  NSWindowStyleMaskResizable | NSWindowStyleMaskMiniaturizable
                                          backing:NSBackingStoreBuffered
                                            defer:NO];
        window.delegate = delegate;
        window.identifier = @"RemoteScreenDesktop";
        window.title = @"Remote Screen";
        window.releasedWhenClosed = NO;
        window.acceptsMouseMovedEvents = YES;
        window.contentMinSize = NSMakeSize(540, 510);
        window.collectionBehavior = NSWindowCollectionBehaviorFullScreenPrimary;
        window.backgroundColor = NSColor.blackColor;
        root = [CALayer layer];
        root.backgroundColor = NSColor.blackColor.CGColor;
        root.masksToBounds = YES;
        window.contentView.layer = root;
        window.contentView.wantsLayer = YES;
        video = [CAMetalLayer layer];
        video.device = MTLCreateSystemDefaultDevice();
        if (!video.device)
            return 0;
        video.pixelFormat = MTLPixelFormatBGRA8Unorm;
        video.framebufferOnly = NO;
        video.maximumDrawableCount = 3;
        video.opaque = YES;
        [root addSublayer:video];
        commands = [video.device newCommandQueue];
        if (!commands || CVMetalTextureCacheCreate(NULL, NULL, video.device, NULL, &textures))
            return 0;
        tiles = layer();
        images = [NSMutableDictionary dictionary];
        pointer = layer();
        NSImage *arrow = NSCursor.arrowCursor.image;
        pointer.contents = (__bridge id)[arrow CGImageForProposedRect:NULL context:nil hints:nil];
        pointer.hidden = YES;
        controls = layer();
        [window center];
        return 1;
    }
}

// Do not activate a login item over the user's other windows. Only hide a
// paired host once its menu is installed and can bring the window back.
void showOnLaunch(int hosting) {
    @autoreleasepool {
        if (hosting && delegate.quietLogin && window.delegate != delegate) {
            [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
            return;
        }
        [window makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
    }
}

void cursorVisible(int visible) {
    if (!visible && !cursorHidden && window.isKeyWindow) {
        [NSCursor hide];
        cursorHidden = YES;
    }
    if (visible && cursorHidden) {
        [NSCursor unhide];
        cursorHidden = NO;
    }
}
void closeWindow(void) {
    @autoreleasepool {
        cursorVisible(1);
        [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:delegate];
        [window orderOut:nil];
        [window close];
        if (textures)
            CFRelease(textures);
    }
}
void toggleFullscreen(void) {
    @autoreleasepool {
        [window toggleFullScreen:nil];
    }
}
double monitorSize(int *w, int *h) {
    @autoreleasepool {
        NSScreen *screen = window.screen ?: NSScreen.mainScreen;
        CGFloat s = screen.backingScaleFactor;
        *w = (int)round(screen.frame.size.width * s);
        *h = (int)round(screen.frame.size.height * s);
        return s;
    }
}
double windowSize(int *w, int *h) {
    @autoreleasepool {
        NSSize size = window.contentView.bounds.size;
        CGFloat factor = window.backingScaleFactor;
        *w = (int)round(size.width * factor);
        *h = (int)round(size.height * factor);
        return factor;
    }
}
static int input(NSString *s, char *text, int kind) {
    if (![s length] || ![s getCString:text maxLength:1024 encoding:NSUTF8StringEncoding])
        return 0;
    return kind;
}
int nextEvent(char *text, int *x, int *y) {
    @autoreleasepool {
        for (;;) {
            if (quitting)
                return 6;
            if (sleeping) {
                sleeping = NO;
                return 7;
            }
            if (!window.isKeyWindow)
                cursorVisible(1);
            NSEvent *e = [NSApp nextEventMatchingMask:NSEventMaskAny
                                            untilDate:[NSDate distantPast]
                                               inMode:NSDefaultRunLoopMode
                                              dequeue:YES];
            if (!e)
                return 0;
            if (e.type == NSEventTypeKeyDown && e.window == window) {
                NSString *s = e.charactersIgnoringModifiers.lowercaseString;
                if (e.modifierFlags & NSEventModifierFlagCommand) {
                    if ([s isEqual:@","])
                        return input(@"settings", text, 3);
                    if ([s isEqual:@"v"])
                        return input([NSPasteboard.generalPasteboard stringForType:NSPasteboardTypeString],
                                     text, 5);
                    if ([s isEqual:@"q"])
                        return 6;
                    if ([s isEqual:@"w"]) {
                        [window performClose:nil];
                        continue;
                    }
                    if ([s isEqual:@"a"])
                        return input(@"all", text, 3);
                    if ([s isEqual:@"f"]) {
                        toggleFullscreen();
                        continue;
                    }
                } else {
                    switch (e.keyCode) {
                    case 36:
                    case 76:
                        return input(@"return", text, 3);
                    case 48:
                        return input(@"tab", text, 3);
                    case 51:
                    case 117:
                        return input(@"backspace", text, 3);
                    case 53:
                        return input(@"escape", text, 3);
                    case 123:
                        return input(@"left", text, 3);
                    case 124:
                        return input(@"right", text, 3);
                    }
                    return input(e.characters, text, 4);
                }
            }
            if (e.window == window &&
                (e.type == NSEventTypeMouseMoved || e.type == NSEventTypeLeftMouseDown)) {
                NSPoint pt = [window.contentView convertPoint:e.locationInWindow fromView:nil];
                if (NSPointInRect(pt, window.contentView.bounds)) {
                    *x = pt.x * window.backingScaleFactor;
                    *y = (window.contentView.bounds.size.height - pt.y) * window.backingScaleFactor;
                    return e.type == NSEventTypeMouseMoved ? 1 : 2;
                }
            }
            [NSApp sendEvent:e];
            [NSApp updateWindows];
        }
    }
}

static void clearTiles(void) {
    for (CALayer *l in images.allValues)
        [l removeFromSuperlayer];
    [images removeAllObjects];
}

void drawStart(int clear, int reset, int x, int y, int w, int h, int width, int height) {
    @autoreleasepool {
        [CATransaction begin];
        [CATransaction setDisableActions:YES];
        scale = window.backingScaleFactor;
        sw = width;
        sh = height;
        dest = CGRectMake(x / scale, root.bounds.size.height - (y + h) / scale, w / scale, h / scale);
        if (clear || reset) {
            clearTiles();
            @synchronized(delegate) {
                generation++;
                displayDelay = 0;
            }
        }
        video.hidden = width <= 0;
        tiles.hidden = video.hidden;
        if (width > 0) {
            video.frame = dest;
            CGSize size = CGSizeMake(width, height);
            if (!CGSizeEqualToSize(video.drawableSize, size))
                video.drawableSize = size;
            tiles.bounds = CGRectMake(0, 0, width, height);
            tiles.position = CGPointMake(CGRectGetMidX(dest), CGRectGetMidY(dest));
            tiles.transform = CATransform3DMakeScale(dest.size.width / width, dest.size.height / height, 1);
        }
    }
}

// Import the VideoToolbox IOSurface directly. Only the GPU copies pixels.
int presentSurface(void *buffer, double age) {
    @autoreleasepool {
        if (!buffer)
            return 0;
        CFTimeInterval received = CACurrentMediaTime() - age;
        uint64_t session = generation;
        CVPixelBufferRef pixels = buffer;
        CVMetalTextureRef ref = NULL;
        if (CVMetalTextureCacheCreateTextureFromImage(NULL, textures, pixels, NULL, MTLPixelFormatBGRA8Unorm,
                                                      sw, sh, 0, &ref))
            return 0;
        id<CAMetalDrawable> drawable = [video nextDrawable];
        if (!drawable) {
            CFRelease(ref);
            return 1;
        }
        id<MTLCommandBuffer> command = [commands commandBuffer];
        id<MTLBlitCommandEncoder> blit = [command blitCommandEncoder];
        [blit copyFromTexture:CVMetalTextureGetTexture(ref)
                  sourceSlice:0
                  sourceLevel:0
                 sourceOrigin:MTLOriginMake(0, 0, 0)
                   sourceSize:MTLSizeMake(MIN(sw, drawable.texture.width), MIN(sh, drawable.texture.height),
                                          1)
                    toTexture:drawable.texture
             destinationSlice:0
             destinationLevel:0
            destinationOrigin:MTLOriginMake(0, 0, 0)];
        [blit endEncoding];
        [drawable addPresentedHandler:^(id<MTLDrawable> presented) {
          CFTimeInterval t = presented.presentedTime;
          @synchronized(delegate) {
              if (session == generation && t > received)
                  displayDelay = t - received;
          }
        }];
        [command presentDrawable:drawable];
        CVPixelBufferRetain(pixels);
        [command addCompletedHandler:^(id<MTLCommandBuffer> b) {
          CFRelease(ref);
          CVPixelBufferRelease(pixels);
        }];
        [command commit];
        return 1;
    }
}

void drawBitmap(int index, void *pixels, int x, int y, int w, int h) {
    @autoreleasepool {
        CALayer *l = index == -2 ? controls : images[@(index)];
        if (!pixels) {
            if (index == -2)
                controls.contents = nil;
            else {
                [l removeFromSuperlayer];
                [images removeObjectForKey:@(index)];
            }
            return;
        }
        if (!l) {
            l = [CALayer layer];
            [tiles addSublayer:l];
            images[@(index)] = l;
        }
        l.frame = index == -2
                      ? CGRectMake(x / scale, root.bounds.size.height - (y + h) / scale, w / scale, h / scale)
                      : CGRectMake(x, sh - y - h, w, h);
        NSData *copy = [NSData dataWithBytes:pixels length:(NSUInteger)w * h * 4];
        CGDataProviderRef provider = CGDataProviderCreateWithCFData((__bridge CFDataRef)copy);
        CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
        CGImageRef img =
            CGImageCreate(w, h, 8, 32, w * 4, space, kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big,
                          provider, NULL, true, kCGRenderingIntentDefault);
        l.contents = (__bridge id)img;
        CGImageRelease(img);
        CGColorSpaceRelease(space);
        CGDataProviderRelease(provider);
    }
}

void drawEnd(int px, int py) {
    @autoreleasepool {
        pointer.hidden = px < 0 || py < 0 || px >= sw || py >= sh;
        if (!pointer.hidden) {
            NSCursor *arrow = NSCursor.arrowCursor;
            NSSize size = arrow.image.size;
            pointer.frame =
                CGRectMake(dest.origin.x + px * dest.size.width / sw - arrow.hotSpot.x,
                           CGRectGetMaxY(dest) - py * dest.size.height / sh - size.height + arrow.hotSpot.y,
                           size.width, size.height);
        }
        [CATransaction commit];
        [CATransaction flush];
    }
}

#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>
#import <Foundation/Foundation.h>
#import <IOKit/hidsystem/IOLLEvent.h>
#import "_cgo_export.h"

struct RSTap {
    uintptr_t router;
    CFMachPortRef port;
    CFRunLoopSourceRef source;
    bool active, hidden, failed, shortcut;
    int keysDown, buttonsDown;
    CGEventFlags localModifiers;
    bool remoteKeys[128];
};

int rsInputPermission(void) {
    @autoreleasepool {
        NSDictionary *options = @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES};
        return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)options);
    }
}

int rsSessionAvailable(void) {
    @autoreleasepool {
        if (IsSecureEventInputEnabled() || !AXIsProcessTrusted()) return 0;
        NSDictionary *session = CFBridgingRelease(CGSessionCopyCurrentDictionary());
        return [session[(__bridge NSString *)kCGSessionOnConsoleKey] boolValue] &&
               [session[(__bridge NSString *)kCGSessionLoginDoneKey] boolValue] &&
               ![session[@"CGSSessionScreenIsLocked"] boolValue];
    }
}

static void restore(RSTap *tap) {
    if (tap->hidden) CGDisplayShowCursor(kCGDirectMainDisplay);
    tap->hidden = tap->active = false;
}

static int scroll(CGEventRef event, CGEventField points, CGEventField lines) {
    // Quartz uses positive deltas for up/left. Approximate one wheel detent
    // per 40 points of trackpad motion. Bound a single accelerated swipe.
    int64_t n = CGEventGetIntegerValueField(event, kCGScrollWheelEventIsContinuous)
        ? CGEventGetIntegerValueField(event, points) * 3
        : CGEventGetIntegerValueField(event, lines) * 120;
    return (int)MAX(-3840, MIN(3840, -n));
}

static CGEventFlags modifierMask(int code) {
    switch (code) {
        case kVK_Shift:        return NX_DEVICELSHIFTKEYMASK;
        case kVK_RightShift:   return NX_DEVICERSHIFTKEYMASK;
        case kVK_Option:       return NX_DEVICELALTKEYMASK;
        case kVK_RightOption:  return NX_DEVICERALTKEYMASK;
        case kVK_Control:      return NX_DEVICELCTLKEYMASK;
        case kVK_RightControl: return NX_DEVICERCTLKEYMASK;
        case kVK_Command:      return NX_DEVICELCMDKEYMASK;
        case kVK_RightCommand: return NX_DEVICERCMDKEYMASK;
        default: return 0;
    }
}

static CGEventRef route(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *user) {
    RSTap *tap = user;
    if (type == kCGEventTapDisabledByUserInput || type == kCGEventTapDisabledByTimeout) {
        tap->failed = true;
        restore(tap);
        return event;
    }
    if (tap->failed) return event;
    CGPoint at = CGEventGetLocation(event);
    RSMotion m = {.x = (int)floor(at.x), .y = (int)floor(at.y)};
    CGEventFlags flags = CGEventGetFlags(event);
    const CGEventFlags modifiers = kCGEventFlagMaskControl | kCGEventFlagMaskAlternate |
                                   kCGEventFlagMaskShift | kCGEventFlagMaskCommand;

    switch (type) {
        case kCGEventMouseMoved:
        case kCGEventLeftMouseDragged:
        case kCGEventRightMouseDragged:
        case kCGEventOtherMouseDragged:
            m.kind = RSMove;
            m.dx = CGEventGetIntegerValueField(event, kCGMouseEventDeltaX);
            m.dy = CGEventGetIntegerValueField(event, kCGMouseEventDeltaY);
            m.down = type != kCGEventMouseMoved || tap->keysDown || tap->buttonsDown || (flags & modifiers);
            break;
        case kCGEventKeyDown:
        case kCGEventKeyUp: {
            bool repeat = CGEventGetIntegerValueField(event, kCGKeyboardEventAutorepeat);
            m.code = CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
            m.down = type == kCGEventKeyDown;
            if (m.code == kVK_Space) {
                if (tap->shortcut) {
                    if (!m.down) tap->shortcut = false;
                    return NULL;
                }
                // Do not switch away mid-drag or mid-keystroke. Switching
                // back must always work, even with a Linux button held.
                CGEventFlags chord = kCGEventFlagMaskControl | kCGEventFlagMaskAlternate;
                bool canSwitch = tap->active ? (flags & chord) == chord :
                    !tap->keysDown && !tap->buttonsDown && (flags & modifiers) == chord;
                if (m.down && !repeat && canSwitch) {
                    tap->shortcut = true;
                    if (!tap->active) tap->localModifiers = flags;
                    m.kind = RSToggle;
                    break;
                }
            }
            bool known = m.code >= 0 && m.code < 128;
            bool remote = known && tap->remoteKeys[m.code];
            if (repeat) return tap->active || remote ? NULL : event;
            tap->keysDown = MAX(0, tap->keysDown + (m.down ? 1 : -1));
            if (known) tap->remoteKeys[m.code] = tap->active && m.down;
            if (!tap->active) return remote && !m.down ? NULL : event;
            m.kind = RSKey;
            break;
        }
        case kCGEventFlagsChanged: {
            m.code = CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
            CGEventFlags mask = modifierMask(m.code);
            // The Mac received the Ctrl and Option downs that began the
            // shortcut. Give it the corresponding ups, even after entry.
            if (tap->localModifiers & mask) {
                if (!(flags & mask)) tap->localModifiers &= ~mask;
                return event;
            }
            if (!tap->active) return event;
            m.kind = m.code == kVK_CapsLock ? RSCapsLock : RSKey;
            m.down = (flags & mask) != 0;
            break;
        }
        case kCGEventScrollWheel:
            if (!tap->active) return event;
            m.kind = RSScroll;
            m.dx = scroll(event, kCGScrollWheelEventPointDeltaAxis2, kCGScrollWheelEventDeltaAxis2);
            m.dy = scroll(event, kCGScrollWheelEventPointDeltaAxis1, kCGScrollWheelEventDeltaAxis1);
            break;
        default:
            m.kind = RSButton;
            m.code = CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber);
            m.down = type == kCGEventLeftMouseDown || type == kCGEventRightMouseDown ||
                     type == kCGEventOtherMouseDown;
            tap->buttonsDown = MAX(0, tap->buttonsDown + (m.down ? 1 : -1));
            if (!tap->active) return event;
            break;
    }
    switch (routeMacInput(tap->router, &m)) {
        case RSPass: return event;
        case RSEnter:
            tap->active = true;
            tap->hidden = CGDisplayHideCursor(kCGDirectMainDisplay) == kCGErrorSuccess;
            break;
        case RSLeave:
            CGWarpMouseCursorPosition(CGPointMake(m.x, m.y));
            restore(tap);
            break;
        case RSFail:
            tap->failed = true;
            restore(tap);
            break;
    }
    return NULL;
}

RSTap *rsOpenTap(uintptr_t router) {
    CGEventMask mask = CGEventMaskBit(kCGEventKeyDown) | CGEventMaskBit(kCGEventKeyUp) |
        CGEventMaskBit(kCGEventFlagsChanged) | CGEventMaskBit(kCGEventMouseMoved) |
        CGEventMaskBit(kCGEventScrollWheel) | CGEventMaskBit(kCGEventLeftMouseDown) |
        CGEventMaskBit(kCGEventLeftMouseUp) | CGEventMaskBit(kCGEventRightMouseDown) |
        CGEventMaskBit(kCGEventRightMouseUp) | CGEventMaskBit(kCGEventOtherMouseDown) |
        CGEventMaskBit(kCGEventOtherMouseUp) | CGEventMaskBit(kCGEventLeftMouseDragged) |
        CGEventMaskBit(kCGEventRightMouseDragged) | CGEventMaskBit(kCGEventOtherMouseDragged);
    RSTap *tap = calloc(1, sizeof(*tap));
    if (!tap) return NULL;
    tap->router = router;
    tap->port = CGEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap,
                                 kCGEventTapOptionDefault, mask, route, tap);
    if (!tap->port) { free(tap); return NULL; }
    tap->source = CFMachPortCreateRunLoopSource(NULL, tap->port, 0);
    if (!tap->source) { CFRelease(tap->port); free(tap); return NULL; }
    CFRunLoopAddSource(CFRunLoopGetCurrent(), tap->source, kCFRunLoopDefaultMode);
    CGEventTapEnable(tap->port, true);
    if (!CGEventTapIsEnabled(tap->port)) {
        rsCloseTap(tap);
        return NULL;
    }
    return tap;
}

int rsRunTap(RSTap *tap) {
    @autoreleasepool {
        CFRunLoopRunInMode(kCFRunLoopDefaultMode, .015, false);
        return !tap->failed && CGEventTapIsEnabled(tap->port);
    }
}

void rsCloseTap(RSTap *tap) {
    CGEventTapEnable(tap->port, false);
    CFRunLoopRemoveSource(CFRunLoopGetCurrent(), tap->source, kCFRunLoopDefaultMode);
    CFMachPortInvalidate(tap->port);
    CFRelease(tap->source);
    CFRelease(tap->port);
    restore(tap);
    free(tap);
}

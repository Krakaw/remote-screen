#import <ApplicationServices/ApplicationServices.h>
#include <assert.h>

static int hides, shows, detaches, attaches, warps;
static bool refuseDetach, refuseAttach, refuseWarp, refuseHide;
static CGPoint position;

static CGError hide(CGDirectDisplayID id) {
    if (refuseHide) return kCGErrorFailure;
    ++hides;
    return kCGErrorSuccess;
}

static CGError show(CGDirectDisplayID id) {
    assert(shows < hides);
    ++shows;
    return kCGErrorSuccess;
}

static CGError associate(boolean_t connected) {
    if (!connected && refuseDetach) return kCGErrorFailure;
    if (connected && refuseAttach) return kCGErrorFailure;
    if (connected) ++attaches;
    else ++detaches;
    return kCGErrorSuccess;
}

static CGError warp(CGPoint target) {
    if (refuseWarp) return kCGErrorFailure;
    position = target;
    ++warps;
    return kCGErrorSuccess;
}

#define CGDisplayHideCursor hide
#define CGDisplayShowCursor show
#define CGAssociateMouseAndMouseCursorPosition associate
#define CGWarpMouseCursorPosition warp
#import "../source_darwin.m"

static int action;
static const CGPoint start = {7679, 400}, park = {7519, 400}, home = {7664, 510};

int routeMacInput(uintptr_t handle, RSMotion *m) {
    assert(m->kind == RSToggle || (m->kind == RSMove && m->dx == 18 && m->dy == -7));
    if (action == RSEnter) { m->x = park.x; m->y = park.y; }
    if (action == RSLeave) { m->x = home.x; m->y = home.y; }
    return action;
}

static void move(RSTap *tap, CGEventType type, CGPoint at, int result) {
    action = result;
    CGEventRef e = CGEventCreateMouseEvent(NULL, type, at, kCGMouseButtonLeft);
    CGEventSetIntegerValueField(e, kCGMouseEventDeltaX, 18);
    CGEventSetIntegerValueField(e, kCGMouseEventDeltaY, -7);
    assert(route(NULL, type, e, tap) == (result == RSPass ? e : NULL));
    CFRelease(e);
}

static void shortcut(RSTap *tap, int result) {
    action = result;
    CGEventRef e = CGEventCreateKeyboardEvent(NULL, kVK_Space, true);
    CGEventSetFlags(e, kCGEventFlagMaskControl | kCGEventFlagMaskAlternate);
    CGEventSetLocation(e, position);
    assert(route(NULL, kCGEventKeyDown, e, tap) == NULL);
    assert(route(NULL, kCGEventKeyUp, e, tap) == NULL);
    CFRelease(e);
}

int main(void) {
    RSTap tap = {0};
    move(&tap, kCGEventMouseMoved, start, RSPass);
    assert(!hides && !detaches && !warps);
    move(&tap, kCGEventMouseMoved, start, RSEnter);
    assert(tap.active && detaches == 1 && hides == 1 && CGPointEqualToPoint(position, park));
    move(&tap, kCGEventMouseMoved, park, RSConsume);
    assert(warps == 1);
    move(&tap, kCGEventLeftMouseDragged, start, RSConsume);
    assert(warps == 2 && CGPointEqualToPoint(position, park));
    move(&tap, kCGEventMouseMoved, park, RSLeave);
    assert(!tap.active && attaches == 1 && shows == 1 && CGPointEqualToPoint(position, home));
    restore(&tap);
    assert(attaches == 1 && shows == 1 && warps == 3);

    // A background app can lose the association. Re-pin on motion even then.
    refuseDetach = true;
    move(&tap, kCGEventMouseMoved, start, RSEnter);
    move(&tap, kCGEventMouseMoved, home, RSConsume);
    assert(warps == 5 && CGPointEqualToPoint(position, park));
    restore(&tap); // Session cancelled while away.
    assert(attaches == 1 && shows == 2 && CGPointEqualToPoint(position, start));
    refuseDetach = false;

    move(&tap, kCGEventMouseMoved, start, RSEnter);
    refuseAttach = true;
    move(&tap, kCGEventMouseMoved, park, RSLeave);
    assert(tap.failed && tap.detached && !tap.active && hides == shows);
    refuseAttach = false;
    restore(&tap);
    assert(!tap.detached && detaches == attaches && hides == shows);

    tap = (RSTap){0};
    shortcut(&tap, RSEnter);
    assert(tap.active && tap.detached && CGPointEqualToPoint(position, park));
    shortcut(&tap, RSLeave);
    assert(!tap.active && !tap.detached && CGPointEqualToPoint(position, home));
    assert(hides == shows && detaches == attaches);

    // The shortcut can be for another PC. Its tap needs both halves of Space.
    tap = (RSTap){0};
    action = RSPass;
    CGEventRef space = CGEventCreateKeyboardEvent(NULL, kVK_Space, true);
    CGEventSetFlags(space, kCGEventFlagMaskControl | kCGEventFlagMaskAlternate);
    assert(route(NULL, kCGEventKeyDown, space, &tap) == space);
    assert(!tap.shortcut && !tap.localModifiers && !tap.active);
    assert(route(NULL, kCGEventKeyUp, space, &tap) == space && !tap.keysDown);
    CFRelease(space);

    for (int i = 0; i < 3; i++) {
        tap = (RSTap){0};
        move(&tap, kCGEventMouseMoved, start, RSEnter);
        if (i == 0) route(NULL, kCGEventTapDisabledByTimeout, NULL, &tap);
        if (i == 1) move(&tap, kCGEventMouseMoved, park, RSFail);
        if (i == 2) {
            refuseWarp = true;
            move(&tap, kCGEventMouseMoved, home, RSConsume);
            assert(tap.cursorError);
        }
        assert(tap.failed && !tap.active && !tap.detached);
        assert(attaches == detaches && hides == shows);
    }
    tap = (RSTap){0};
    refuseHide = true;
    move(&tap, kCGEventMouseMoved, start, RSEnter);
    assert(tap.cursorError && tap.failed && !tap.active && attaches == detaches && hides == shows);
    return 0;
}

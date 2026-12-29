// Watching this Mac's keyboard and mouse, and controlling its pointer.
#import <ApplicationServices/ApplicationServices.h>
#import <Carbon/Carbon.h>
#import <IOKit/IOKitLib.h>
#import <SystemConfiguration/SystemConfiguration.h>
#include <pthread.h>
#include <stdatomic.h>
#include "mac.h"
#include "_cgo_export.h"

// Private but long-standing WindowServer calls. Without them macOS only lets
// the frontmost app hide the pointer, and Seam is never frontmost.
typedef int CGSConnectionID;
extern CGSConnectionID CGSMainConnectionID(void);
extern CGError CGSSetConnectionProperty(CGSConnectionID, CGSConnectionID, CFStringRef, CFTypeRef);

static CFMachPortRef tap;
static atomic_int tap_wanted = 1;

// Marks events that Seam itself created.
const int64_t kSeamTag = 0x5345414D;

// Undocumented, and what other mouse utilities rely on too: the registry id of
// the device an event came from. If it ever goes away, every device counts as
// shared, which is how Seam behaves without a choice of devices.
static const CGEventField kSenderField = (CGEventField)87;

int mac_trusted(int prompt) {
	NSDictionary *o = @{(__bridge id)kAXTrustedCheckOptionPrompt : prompt ? @YES : @NO};
	return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)o);
}

// ---- The Mac's pointer while the PC has the mouse
//
// Dropping mouse movement in the tap does not stop the pointer: it has to be
// disconnected from the mouse. macOS forgets about that, and about hiding the
// pointer, whenever the screens change, for example when a monitor is switched
// between split and full screen. The mouse would then move both computers.

// When the pointer was last frozen, or 0 while it is free.
static _Atomic uint64_t frozen_at;

static uint64_t now(void) { return clock_gettime_nsec_np(CLOCK_UPTIME_RAW); }

// These calls wait for the window server, which is busy while the screens change.
// Input must not wait for that: macOS stops asking a tap that takes a second to
// answer, and gives everything to the Mac's apps instead.
static dispatch_queue_t pointer_queue(void) {
	static dispatch_queue_t q;
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		q = dispatch_queue_create("seam pointer",
			dispatch_queue_attr_make_with_qos_class(DISPATCH_QUEUE_SERIAL, QOS_CLASS_USER_INTERACTIVE, 0));
	});
	return q;
}

static int pointer_visible(void) {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
	return CGCursorIsVisible(); // there is no replacement
#pragma clang diagnostic pop
}

static void freeze(void) {
	CGAssociateMouseAndMouseCursorPosition(false);
	if (pointer_visible()) {
		// Hiding is counted. Showing first keeps the count at one, whether or
		// not macOS has forgotten the last time.
		CGDisplayShowCursor(kCGDirectMainDisplay);
		CGDisplayHideCursor(kCGDirectMainDisplay);
	}
	frozen_at = now();
}

void mac_capture(void) { dispatch_async(pointer_queue(), ^{ freeze(); }); }

void mac_release(double x, double y) {
	dispatch_async(pointer_queue(), ^{
		frozen_at = 0;
		CGWarpMouseCursorPosition(CGPointMake(x, y));
		// Reconnecting after the warp also skips the quarter second in which
		// macOS otherwise ignores the mouse following a warp.
		CGAssociateMouseAndMouseCursorPosition(true);
		CGDisplayShowCursor(kCGDirectMainDisplay);
	});
}

static void freeze_again(void) {
	dispatch_async(pointer_queue(), ^{ if (frozen_at) freeze(); });
}

static void on_screens(CGDirectDisplayID d, CGDisplayChangeSummaryFlags f, void *ctx) {
	if (!(f & kCGDisplayBeginConfigurationFlag)) freeze_again();
}

// check_frozen gets the position of every movement that went to the PC. It is
// always the same one, unless the Mac's pointer moves too.
static void check_frozen(double x, double y) {
	static uint64_t since;
	static double was_x, was_y;
	uint64_t f = frozen_at;
	if (!f || now() - f < 50 * NSEC_PER_MSEC) return; // some are still on their way
	if (since == f && (x != was_x || y != was_y)) {
		freeze_again();
		goLoose();
	}
	since = f;
	was_x = x;
	was_y = y;
}

void mac_check(void) {
	if (frozen_at && pointer_visible()) {
		freeze_again();
		goLoose();
	}
	if (tap && tap_wanted && !CGEventTapIsEnabled(tap)) {
		CGEventTapEnable(tap, true);
		goMissed();
	}
}

// ---- Watching

static CGEventRef on_event(CGEventTapProxy proxy, CGEventType type, CGEventRef e, void *ctx) {
	if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
		if (tap_wanted) {
			CGEventTapEnable(tap, true);
			goMissed();
		}
		return e;
	}
	if (CGEventGetIntegerValueField(e, kCGEventSourceUserData) == kSeamTag) return e;
	seam_event ev = {0};
	ev.sender = (uint64_t)CGEventGetIntegerValueField(e, kSenderField);
	ev.flags = CGEventGetFlags(e);
	switch (type) {
	case kCGEventMouseMoved:
	case kCGEventLeftMouseDragged:
	case kCGEventRightMouseDragged:
	case kCGEventOtherMouseDragged: {
		CGPoint p = CGEventGetLocation(e);
		ev.kind = KIND_MOVE;
		ev.x = p.x;
		ev.y = p.y;
		ev.dx = CGEventGetDoubleValueField(e, kCGMouseEventDeltaX);
		ev.dy = CGEventGetDoubleValueField(e, kCGMouseEventDeltaY);
		break;
	}
	case kCGEventLeftMouseDown:
	case kCGEventRightMouseDown:
	case kCGEventOtherMouseDown:
		ev.down = 1; // fall through
	case kCGEventLeftMouseUp:
	case kCGEventRightMouseUp:
	case kCGEventOtherMouseUp:
		ev.kind = KIND_BUTTON;
		ev.code = (int)CGEventGetIntegerValueField(e, kCGMouseEventButtonNumber);
		break;
	case kCGEventScrollWheel:
		ev.kind = KIND_WHEEL;
		ev.pixels = CGEventGetIntegerValueField(e, kCGScrollWheelEventIsContinuous) != 0;
		if (ev.pixels) {
			ev.dy = CGEventGetDoubleValueField(e, kCGScrollWheelEventPointDeltaAxis1);
			ev.dx = CGEventGetDoubleValueField(e, kCGScrollWheelEventPointDeltaAxis2);
		} else {
			ev.dy = CGEventGetDoubleValueField(e, kCGScrollWheelEventFixedPtDeltaAxis1);
			ev.dx = CGEventGetDoubleValueField(e, kCGScrollWheelEventFixedPtDeltaAxis2);
		}
		break;
	case kCGEventKeyDown:
		ev.down = 1; // fall through
	case kCGEventKeyUp:
		ev.kind = KIND_KEY;
		ev.code = (int)CGEventGetIntegerValueField(e, kCGKeyboardEventKeycode);
		break;
	case kCGEventFlagsChanged:
		ev.kind = KIND_MODIFIER;
		ev.code = (int)CGEventGetIntegerValueField(e, kCGKeyboardEventKeycode);
		break;
	default:
		return e;
	}
	if (!goEvent(&ev)) return e;
	if (ev.kind == KIND_MOVE) check_frozen(ev.x, ev.y);
	return NULL;
}

// The tap has its own thread so an open menu or a busy UI never delays input.
static void *tap_thread(void *source) {
	pthread_setname_np("seam input");
	pthread_set_qos_class_self_np(QOS_CLASS_USER_INTERACTIVE, 0);
	CFRunLoopAddSource(CFRunLoopGetCurrent(), source, kCFRunLoopCommonModes);
	CGEventTapEnable(tap, tap_wanted);
	CFRunLoopRun();
	return NULL;
}

int mac_start_tap(void) {
	CGEventMask mask = CGEventMaskBit(kCGEventMouseMoved) |
		CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventLeftMouseUp) |
		CGEventMaskBit(kCGEventLeftMouseDragged) |
		CGEventMaskBit(kCGEventRightMouseDown) | CGEventMaskBit(kCGEventRightMouseUp) |
		CGEventMaskBit(kCGEventRightMouseDragged) |
		CGEventMaskBit(kCGEventOtherMouseDown) | CGEventMaskBit(kCGEventOtherMouseUp) |
		CGEventMaskBit(kCGEventOtherMouseDragged) |
		CGEventMaskBit(kCGEventScrollWheel) | CGEventMaskBit(kCGEventKeyDown) |
		CGEventMaskBit(kCGEventKeyUp) | CGEventMaskBit(kCGEventFlagsChanged);
	tap = CGEventTapCreate(kCGHIDEventTap, kCGHeadInsertEventTap, kCGEventTapOptionDefault, mask, on_event, NULL);
	if (!tap) return 0;
	CGSConnectionID c = CGSMainConnectionID();
	CGSSetConnectionProperty(c, c, CFSTR("SetsCursorInBackground"), kCFBooleanTrue);
	CGDisplayRemoveReconfigurationCallback(on_screens, NULL); // from an earlier start
	CGDisplayRegisterReconfigurationCallback(on_screens, NULL);
	CFRunLoopSourceRef src = CFMachPortCreateRunLoopSource(NULL, tap, 0);
	pthread_t t;
	return pthread_create(&t, NULL, tap_thread, src) == 0;
}

void mac_enable_tap(int on) {
	tap_wanted = on;
	if (tap) CGEventTapEnable(tap, on);
}

int mac_displays(double *out, int max) {
	CGDirectDisplayID ids[16];
	uint32_t n = 0;
	CGGetActiveDisplayList(max < 16 ? max : 16, ids, &n);
	for (uint32_t i = 0; i < n; i++) {
		CGRect r = CGDisplayBounds(ids[i]);
		out[i * 4] = r.origin.x;
		out[i * 4 + 1] = r.origin.y;
		out[i * 4 + 2] = r.size.width;
		out[i * 4 + 3] = r.size.height;
	}
	return (int)n;
}

int mac_secure_input(void) { return IsSecureEventInputEnabled(); }

char *mac_computer_name(void) {
	@autoreleasepool {
		NSString *n = CFBridgingRelease(SCDynamicStoreCopyComputerName(NULL, NULL));
		return strdup(n.length ? n.UTF8String : "Mac");
	}
}

static id prop(io_registry_entry_t s, NSString *key) {
	return CFBridgingRelease(IORegistryEntrySearchCFProperty(s, kIOServicePlane, (__bridge CFStringRef)key,
		NULL, kIORegistryIterateRecursively | kIORegistryIterateParents));
}

static int describe(io_registry_entry_t s, seam_device *out) {
	NSString *name = prop(s, @"Product");
	if (![name isKindOfClass:NSString.class] || !name.length) return 0;
	strlcpy(out->name, name.UTF8String, sizeof out->name);
	out->vendor = [prop(s, @"VendorID") intValue];
	out->product = [prop(s, @"ProductID") intValue];
	return 1;
}

int mac_device(uint64_t sender, seam_device *out) {
	@autoreleasepool {
		memset(out, 0, sizeof *out);
		io_service_t s = IOServiceGetMatchingService(kIOMainPortDefault, IORegistryEntryIDMatching(sender));
		if (!s) return 0;
		int ok = describe(s, out);
		IOObjectRelease(s);
		return ok;
	}
}

static int find(int usage, seam_device *out, int n, int max) {
	NSMutableDictionary *m = CFBridgingRelease(IOServiceMatching("IOHIDEventService"));
	m[@kIOPropertyMatchKey] = @{@"PrimaryUsagePage" : @1, @"PrimaryUsage" : @(usage)};
	io_iterator_t it;
	if (IOServiceGetMatchingServices(kIOMainPortDefault, (CFDictionaryRef)CFBridgingRetain(m), &it)) return n;
	for (io_service_t s; n < max && (s = IOIteratorNext(it)); IOObjectRelease(s)) {
		memset(&out[n], 0, sizeof *out);
		if (!describe(s, &out[n])) continue;
		out[n].keyboard = usage == 6;
		out[n].mouse = usage == 2;
		n++;
	}
	IOObjectRelease(it);
	return n;
}

int mac_devices(seam_device *out, int max) {
	@autoreleasepool { return find(2, out, find(6, out, 0, max), max); }
}

// Performing input that comes from the PC.
#import <Cocoa/Cocoa.h>
#import <IOKit/hidsystem/IOHIDLib.h>
#import <IOKit/hidsystem/IOHIDParameter.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#include "mac.h"

extern const int64_t kSeamTag;

static CGEventSourceRef source(void) {
	static CGEventSourceRef s;
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		s = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
		CGEventSourceSetUserData(s, kSeamTag);
		// Without this macOS ignores the Mac's own mouse for a moment.
		CGEventSourceSetLocalEventsSuppressionInterval(s, 0);
	});
	return s;
}

static void post(CGEventRef e) {
	if (!e) return;
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

void mac_inject_wake(void) {
	static IOPMAssertionID assertion;
	IOPMAssertionDeclareUserActivity(CFSTR("Pointer arrived from the PC"), kIOPMUserActiveLocal, &assertion);
}

void mac_inject_move(double x, double y, int dx, int dy, int held) {
	CGEventType type = kCGEventMouseMoved;
	CGMouseButton button = kCGMouseButtonLeft;
	if (held & 1) {
		type = kCGEventLeftMouseDragged;
	} else if (held & 2) {
		type = kCGEventRightMouseDragged;
		button = kCGMouseButtonRight;
	} else if (held) {
		type = kCGEventOtherMouseDragged;
		button = (CGMouseButton)__builtin_ctz(held);
	}
	CGEventRef e = CGEventCreateMouseEvent(source(), type, CGPointMake(x, y), button);
	CGEventSetIntegerValueField(e, kCGMouseEventDeltaX, dx);
	CGEventSetIntegerValueField(e, kCGMouseEventDeltaY, dy);
	post(e);
}

void mac_inject_button(double x, double y, int button, int down, int clicks, uint64_t flags) {
	CGEventType type = down ? kCGEventOtherMouseDown : kCGEventOtherMouseUp;
	if (button == 0) type = down ? kCGEventLeftMouseDown : kCGEventLeftMouseUp;
	if (button == 1) type = down ? kCGEventRightMouseDown : kCGEventRightMouseUp;
	CGEventRef e = CGEventCreateMouseEvent(source(), type, CGPointMake(x, y), (CGMouseButton)button);
	CGEventSetIntegerValueField(e, kCGMouseEventClickState, clicks);
	CGEventSetFlags(e, flags); // ⌘-click and the like
	post(e);
}

void mac_inject_wheel(int dx, int dy, uint64_t flags) {
	CGEventRef e = CGEventCreateScrollWheelEvent(source(), kCGScrollEventUnitPixel, 2, dy, dx);
	CGEventSetFlags(e, flags);
	post(e);
}

void mac_inject_key(int code, int down, int repeat, uint64_t flags) {
	CGEventRef e = CGEventCreateKeyboardEvent(source(), (CGKeyCode)code, down);
	// Keep what macOS adds for the key itself (arrows and keypad), but take the
	// modifiers from the PC only.
	CGEventFlags own = CGEventGetFlags(e) & (kCGEventFlagMaskNumericPad | kCGEventFlagMaskSecondaryFn);
	CGEventSetFlags(e, own | flags);
	CGEventSetIntegerValueField(e, kCGKeyboardEventAutorepeat, repeat);
	post(e);
}

// Posting a Caps Lock key press has no effect; the lock has to be set.
static io_connect_t hid_system(void) {
	static io_connect_t c;
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		io_service_t s = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching(kIOHIDSystemClass));
		if (s) {
			IOServiceOpen(s, mach_task_self(), kIOHIDParamConnectType, &c);
			IOObjectRelease(s);
		}
	});
	return c;
}

int mac_caps_lock(void) {
	bool on = false;
	IOHIDGetModifierLockState(hid_system(), kIOHIDCapsLockState, &on);
	return on;
}

void mac_set_caps_lock(int on) { IOHIDSetModifierLockState(hid_system(), kIOHIDCapsLockState, on); }

double mac_double_click_time(void) { return NSEvent.doubleClickInterval; }

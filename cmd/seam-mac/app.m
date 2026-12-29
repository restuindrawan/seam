// The menu bar item.
#import <Cocoa/Cocoa.h>
#include "mac.h"

extern dispatch_queue_t mac_clip_queue(void);

@interface SeamApp : NSObject <NSApplicationDelegate>
@property(copy) NSString *code;
@property NSStatusItem *item;
@property NSMenuItem *status;
@property NSMenuItem *clipHelp;
@end

static SeamApp *app;
static NSString *statusText = @"Starting…", *statusSymbol = @"rectangle.split.2x1";

@implementation SeamApp

- (void)applicationDidFinishLaunching:(NSNotification *)n {
	self.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSSquareStatusItemLength];
	NSMenu *menu = [NSMenu new];
	menu.autoenablesItems = NO;

	self.status = [menu addItemWithTitle:@"" action:nil keyEquivalent:@""];
	self.status.enabled = NO;
	self.clipHelp = [menu addItemWithTitle:@"Allow Copying to the PC…" action:@selector(openClipSettings) keyEquivalent:@""];
	self.clipHelp.target = self;
	self.clipHelp.hidden = YES;
	[menu addItem:NSMenuItem.separatorItem];

	NSString *title = [@"Copy Pairing Code: " stringByAppendingString:self.code];
	[menu addItemWithTitle:title action:@selector(copyCode) keyEquivalent:@""].target = self;
	[menu addItemWithTitle:@"Open Accessibility Settings…" action:@selector(openSettings) keyEquivalent:@""].target = self;
	[menu addItem:NSMenuItem.separatorItem];
	[menu addItemWithTitle:@"Switch with ⌃⌥⌘← and ⌃⌥⌘→" action:nil keyEquivalent:@""].enabled = NO;
	[menu addItem:NSMenuItem.separatorItem];
	[menu addItemWithTitle:@"Quit Seam" action:@selector(terminate:) keyEquivalent:@"q"].target = NSApp;
	self.item.menu = menu;
	[self showStatus];
}

- (void)showStatus {
	self.status.title = statusText;
	self.item.button.image = [NSImage imageWithSystemSymbolName:statusSymbol accessibilityDescription:statusText];
	self.item.button.toolTip = [@"Seam: " stringByAppendingString:statusText];
}

- (void)copyCode {
	NSString *code = self.code;
	dispatch_async(mac_clip_queue(), ^{
		[NSPasteboard.generalPasteboard clearContents];
		[NSPasteboard.generalPasteboard setString:code forType:NSPasteboardTypeString];
	});
}

- (void)openClipSettings {
	[NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:
		@"x-apple.systempreferences:com.apple.preference.security?Privacy_Pasteboard"]];
}

- (void)openSettings {
	[NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:
		@"x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"]];
}

@end

void mac_run_app(const char *code) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
		app = [SeamApp new];
		app.code = @(code);
		NSApp.delegate = app;
		// Without this macOS slows down background apps, and the pointer with them.
		id activity = [NSProcessInfo.processInfo
			beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep | NSActivityLatencyCritical
			reason:@"Sharing the keyboard and mouse"];
		[NSApp run];
		[NSProcessInfo.processInfo endActivity:activity];
	}
}

void mac_set_status(const char *text, const char *symbol) {
	NSString *t = @(text), *s = @(symbol);
	dispatch_async(dispatch_get_main_queue(), ^{
		if ([t isEqual:statusText] && [s isEqual:statusSymbol]) return;
		statusText = t;
		statusSymbol = s;
		[app showStatus];
	});
}

void mac_set_clip_blocked(int blocked) {
	dispatch_async(dispatch_get_main_queue(), ^{ app.clipHelp.hidden = !blocked; });
}

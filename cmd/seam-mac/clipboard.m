// The Mac clipboard.
#import <Cocoa/Cocoa.h>
#include "mac.h"

enum { CLIP_TEXT = 1, CLIP_PNG = 2 }; // link.ClipKind

// NSPasteboard crashes when two threads use it at once, so everything that
// touches one goes through this queue, including the menu.
dispatch_queue_t mac_clip_queue(void) {
	static dispatch_queue_t q;
	static dispatch_once_t once;
	dispatch_once(&once, ^{ q = dispatch_queue_create("seam clipboard", DISPATCH_QUEUE_SERIAL); });
	return q;
}

static NSPasteboard *board(const char *name) {
	return name ? [NSPasteboard pasteboardWithName:@(name)] : NSPasteboard.generalPasteboard;
}

long mac_clip_count(const char *name) {
	__block long n;
	dispatch_sync(mac_clip_queue(), ^{ @autoreleasepool { n = board(name).changeCount; } });
	return n;
}

// macOS lets people decide per app who may read what they copied. With "ask",
// every single copy would bring up an alert, so Seam waits for "allow" instead.
// An app that never tried has the default state and is not listed in Settings
// yet, so in that state Seam does try once.
static int blocked(void) {
	if (@available(macOS 15.4, *)) {
		@autoreleasepool {
			NSPasteboardAccessBehavior b = NSPasteboard.generalPasteboard.accessBehavior;
			return b == NSPasteboardAccessBehaviorAsk || b == NSPasteboardAccessBehaviorAlwaysDeny;
		}
	}
	return 0;
}

static int read_board(const char *name, int *kind, void **data, size_t *size) {
	@autoreleasepool {
		NSPasteboard *b = board(name);
		NSArray *types = b.types; // allowed without permission
		if (types.count == 0) return -1;
		for (NSString *skip in @[
			 NSPasteboardTypeFileURL,               // files are not shared
			 @"org.nspasteboard.ConcealedType",     // passwords
			 @"org.nspasteboard.TransientType",     // not meant to last
			 @"com.apple.is-remote-clipboard" ]) {  // still on an iPhone or iPad
			if ([types containsObject:skip]) return 0;
		}
		NSData *d = nil;
		if ([types containsObject:NSPasteboardTypeString]) {
			NSString *s = [b stringForType:NSPasteboardTypeString];
			s = [s stringByReplacingOccurrencesOfString:@"\r\n" withString:@"\n"];
			d = [s dataUsingEncoding:NSUTF8StringEncoding];
			*kind = CLIP_TEXT;
		} else if ([types containsObject:NSPasteboardTypePNG]) {
			d = [b dataForType:NSPasteboardTypePNG];
			*kind = CLIP_PNG;
		} else if ([types containsObject:NSPasteboardTypeTIFF]) {
			NSData *tiff = [b dataForType:NSPasteboardTypeTIFF];
			NSBitmapImageRep *r = tiff ? [NSBitmapImageRep imageRepWithData:tiff] : nil;
			d = [r representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
			*kind = CLIP_PNG;
		}
		if (d.length == 0) return 0;
		*size = d.length;
		*data = malloc(d.length);
		memcpy(*data, d.bytes, d.length);
		return 1;
	}
}

static int write_board(const char *name, int kind, const void *data, size_t size) {
	@autoreleasepool {
		NSPasteboard *b = board(name);
		NSData *d = [NSData dataWithBytes:data length:size];
		if (kind == CLIP_TEXT) {
			NSString *s = [[NSString alloc] initWithData:d encoding:NSUTF8StringEncoding];
			if (!s) return 0;
			[b clearContents];
			return [b setString:s forType:NSPasteboardTypeString];
		}
		// Older Mac apps only look for TIFF.
		NSData *tiff = [[NSBitmapImageRep imageRepWithData:d]
			TIFFRepresentationUsingCompression:NSTIFFCompressionLZW factor:0];
		if (kind != CLIP_PNG || !tiff) return 0;
		[b clearContents];
		return [b setData:d forType:NSPasteboardTypePNG] && [b setData:tiff forType:NSPasteboardTypeTIFF];
	}
}

int mac_clip_blocked(void) {
	__block int r;
	dispatch_sync(mac_clip_queue(), ^{ r = blocked(); });
	return r;
}

int mac_clip_read(const char *name, int *kind, void **data, size_t *size) {
	__block int r;
	dispatch_sync(mac_clip_queue(), ^{ r = read_board(name, kind, data, size); });
	return r;
}

int mac_clip_write(const char *name, int kind, const void *data, size_t size) {
	__block int r;
	dispatch_sync(mac_clip_queue(), ^{ r = write_board(name, kind, data, size); });
	return r;
}

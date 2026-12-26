//go:build darwin && cgo

#include <dlfcn.h>
#include <objc/runtime.h>
#include <stdatomic.h>
#include <string.h>
#include "native.h"
#include "clipboard.h"

// WebKit lets any script write to the clipboard during a click. No setting of WebKit's stops that,
// and a script can't: each empty frame brings functions of its own. But the page's process has no
// clipboard. WebKit gets it here, in fazai's, by its name. While a page is open, whoever asks for
// one gets a pasteboard nobody pastes from, except AppKit and fazai themselves. So a WebKit that
// asked from another place would lose the clipboard, not gain it.

typedef NSPasteboard *(*fz_ui_named)(id, SEL, NSPasteboardName);
typedef NSPasteboard *(*fz_ui_general)(id, SEL);

static fz_ui_named fz_ui_real_named;
static fz_ui_general fz_ui_real_general;
static NSPasteboard *fz_ui_decoy;
static atomic_int fz_ui_pages;
static _Atomic double fz_ui_copy_until; // the user pressed the keys for copying

static BOOL fz_ui_refuses(void *code) {
	if (atomic_load(&fz_ui_pages) == 0 || NSProcessInfo.processInfo.systemUptime < atomic_load(&fz_ui_copy_until)) return NO;
	Dl_info at, us;
	if (!dladdr(code, &at) || !dladdr((void *)fz_ui_refuses, &us)) return YES;
	return at.dli_fbase != us.dli_fbase && !(at.dli_fname && strstr(at.dli_fname, "/AppKit.framework/"));
}

static NSPasteboard *fz_ui_give_named(id self, SEL cmd, NSPasteboardName name) {
	// What the user drags is on one of its own.
	if (![name isEqual:NSPasteboardNameDrag] && fz_ui_refuses(__builtin_return_address(0))) return fz_ui_decoy;
	return fz_ui_real_named(self, cmd, name);
}

static NSPasteboard *fz_ui_give_general(id self, SEL cmd) {
	if (fz_ui_refuses(__builtin_return_address(0))) return fz_ui_decoy;
	return fz_ui_real_general(self, cmd);
}

BOOL fz_ui_clipboard_keep(void) {
	Method named = class_getClassMethod(NSPasteboard.class, @selector(pasteboardWithName:));
	Method general = class_getClassMethod(NSPasteboard.class, @selector(generalPasteboard));
	if (!named || !general) return NO;
	if (!fz_ui_decoy) {
		fz_ui_decoy = [NSPasteboard pasteboardWithUniqueName];
		if (!fz_ui_decoy) return NO;
		fz_ui_real_named = (fz_ui_named)(void *)method_getImplementation(named);
		fz_ui_real_general = (fz_ui_general)(void *)method_getImplementation(general);
		method_setImplementation(named, (IMP)(void *)fz_ui_give_named);
		method_setImplementation(general, (IMP)(void *)fz_ui_give_general);
	}
	if (method_getImplementation(named) != (IMP)(void *)fz_ui_give_named || method_getImplementation(general) != (IMP)(void *)fz_ui_give_general) return NO;
	atomic_fetch_add(&fz_ui_pages, 1);
	return YES;
}

void fz_ui_clipboard_drop(void) {
	if (atomic_fetch_sub(&fz_ui_pages, 1) == 1) [fz_ui_decoy clearContents];
}

void fz_ui_clipboard_copying(void) {
	atomic_store(&fz_ui_copy_until, NSProcessInfo.processInfo.systemUptime + 1);
}

// The page's own paste gets a copy, so it never has the real one to write to.
void fz_ui_clipboard_pasting(void) {
	atomic_store(&fz_ui_copy_until, 0);
	NSMutableArray<NSPasteboardItem *> *items = [NSMutableArray array];
	for (NSPasteboardItem *from in NSPasteboard.generalPasteboard.pasteboardItems) {
		NSPasteboardItem *to = [NSPasteboardItem new];
		for (NSPasteboardType t in from.types) {
			NSData *d = [from dataForType:t];
			if (d) [to setData:d forType:t];
		}
		[items addObject:to];
	}
	[fz_ui_decoy clearContents];
	[fz_ui_decoy writeObjects:items];
	NSInteger was = fz_ui_decoy.changeCount;
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 2 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{
		if (fz_ui_decoy.changeCount == was) [fz_ui_decoy clearContents];
	});
}

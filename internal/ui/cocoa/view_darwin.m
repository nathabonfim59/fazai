//go:build darwin && cgo

#import <Carbon/Carbon.h>
#import <QuartzCore/QuartzCore.h>
#include "clipboard.h"
#include "native.h"
#include "text.h"
#include "view.h"
#include "view_native.h"

// As cocoa.PointerKind and cocoa.ViewEventKind.
enum { fz_ui_at_move, fz_ui_at_down, fz_ui_at_up, fz_ui_at_leave, fz_ui_at_wheel };
enum { fz_ui_view_key, fz_ui_view_close, fz_ui_view_resized, fz_ui_view_looks };

static void *fz_ui_looks_changed = &fz_ui_looks_changed;

@interface FZUIViewContent : NSView
@end

// Holds the pixels and a page above them: a view that is given its layer, as the pixels' is, must
// have no views in it.
@interface FZUIViewStack : NSView
@end

@interface FZUIView ()
@property(nonatomic) FZUIViewContent *pixels;
@property(nonatomic, weak) NSView *page;
@end

static FZUIView *fz_ui_view_of(NSView *v) { return (FZUIView *)v.window; }

@implementation FZUIViewStack
- (BOOL)isFlipped {
	return YES;
}
@end

@implementation FZUIViewContent
- (BOOL)isFlipped {
	return YES;
}
- (BOOL)acceptsFirstResponder {
	return YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)e {
	return YES;
}
- (BOOL)mouseDownCanMoveWindow {
	return NO;
}
// Without this a click gives a panel that doesn't activate its app no keyboard.
- (BOOL)needsPanelToBecomeKey {
	return fz_ui_view_of(self).keyed;
}
- (void)updateTrackingAreas {
	[super updateTrackingAreas];
	for (NSTrackingArea *a in self.trackingAreas) [self removeTrackingArea:a];
	NSTrackingAreaOptions o = NSTrackingMouseEnteredAndExited | NSTrackingMouseMoved | NSTrackingActiveAlways |
				  NSTrackingInVisibleRect | NSTrackingEnabledDuringMouseDrag;
	[self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect options:o owner:self userInfo:nil]];
}
- (void)tell:(int)kind event:(NSEvent *)e wheel:(double)wheel {
	FZUIView *w = fz_ui_view_of(self);
	if (!w.ident) return;
	NSPoint p = [self convertPoint:e.locationInWindow fromView:nil];
	fz_ui_go_pointer(w.ident, kind, p.x, p.y, wheel, fz_ui_millis(e.timestamp), fz_ui_own_event(e.CGEvent));
}
- (void)mouseEntered:(NSEvent *)e {
	[self tell:fz_ui_at_move event:e wheel:0];
}
- (void)mouseMoved:(NSEvent *)e {
	[self tell:fz_ui_at_move event:e wheel:0];
}
- (void)mouseDragged:(NSEvent *)e {
	[self tell:fz_ui_at_move event:e wheel:0];
}
- (void)mouseExited:(NSEvent *)e {
	[self tell:fz_ui_at_leave event:e wheel:0];
}
- (void)mouseDown:(NSEvent *)e {
	[self tell:fz_ui_at_down event:e wheel:0];
}
- (void)mouseUp:(NSEvent *)e {
	[self tell:fz_ui_at_up event:e wheel:0];
}
- (void)scrollWheel:(NSEvent *)e {
	// A notched wheel counts lines; a trackpad counts points, and goes on after a flick.
	[self tell:fz_ui_at_wheel event:e wheel:e.scrollingDeltaY / (e.hasPreciseScrollingDeltas ? 40 : 1)];
}
- (void)keyDown:(NSEvent *)e {
	FZUIView *w = fz_ui_view_of(self);
	if (!w.ident) return;
	fz_ui_go_view(w.ident, fz_ui_view_key, e.keyCode, (char *)(e.characters.UTF8String ?: ""), (uint64_t)e.modifierFlags,
		      e.ARepeat, fz_ui_millis(e.timestamp), fz_ui_own_event(e.CGEvent));
}
@end

@implementation FZUIView
- (BOOL)canBecomeKeyWindow {
	return self.keyed;
}
- (BOOL)canBecomeMainWindow {
	return NO;
}
// fazai places a view without a frame itself, whatever the menu bar or the camera housing.
- (NSRect)constrainFrameRect:(NSRect)r toScreen:(NSScreen *)s {
	return self.framed ? [super constrainFrameRect:r toScreen:s] : r;
}
- (void)sendEvent:(NSEvent *)e {
	if (fz_ui_drops(self.ident, e)) return;
	// fazai's own pointer is nothing to a page, as it is nothing to the pixels.
	if (self.page && (e.type == NSEventTypeMouseMoved || e.type == NSEventTypeMouseEntered) && fz_ui_own_event(e.CGEvent)) return;
	if (self.page && (e.type == NSEventTypeKeyDown || e.type == NSEventTypeKeyUp) && e.keyCode == kVK_Escape) {
		// The way out of a page, which it never sees.
		if (e.type == NSEventTypeKeyDown) [self.pixels keyDown:e];
		return;
	}
	[super sendEvent:e];
}
- (void)addChildWindow:(NSWindow *)w ordered:(NSWindowOrderingMode)o {
	if (self.childless)
		[w orderOut:nil];
	else
		[super addChildWindow:w ordered:o];
}
- (void)host:(NSView *)page radius:(double)radius {
	[self.page removeFromSuperview];
	if (self.contentView == self.pixels) {
		FZUIViewStack *stack = [[FZUIViewStack alloc] initWithFrame:self.pixels.frame];
		stack.wantsLayer = YES;
		self.contentView = stack;
		self.pixels.frame = stack.bounds;
		self.pixels.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
		[stack addSubview:self.pixels];
	}
	self.contentView.layer.cornerRadius = radius;
	self.contentView.layer.masksToBounds = radius > 0;
	[self.contentView addSubview:page positioned:NSWindowAbove relativeTo:self.pixels];
	self.page = page;
}
- (void)unhost:(NSView *)page {
	if (page && self.page == page) {
		[self lead:nil];
		self.page = nil;
	}
	[page removeFromSuperview];
}
- (void)lead:(NSView *)page {
	self.leader = page;
	[self makeFirstResponder:page ?: self.pixels];
}
- (void)tell:(int)what {
	if (self.ident)
		fz_ui_go_view(self.ident, what, 0, "", 0, 0, fz_ui_millis(NSProcessInfo.processInfo.systemUptime), 0);
}
- (BOOL)performKeyEquivalent:(NSEvent *)e {
	if (fz_ui_drops(self.ident, e)) return YES;
	NSEventModifierFlags held = e.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagShift |
						       NSEventModifierFlagOption | NSEventModifierFlagControl);
	// The user's own copying and pasting in a page, as the other systems' engines have it. Scripts
	// can do neither.
	if (self.leader && held == NSEventModifierFlagCommand) {
		NSString *key = e.charactersIgnoringModifiers.lowercaseString;
		if ([key isEqualToString:@"c"] || [key isEqualToString:@"x"]) fz_ui_clipboard_copying();
		if ([key isEqualToString:@"v"]) fz_ui_clipboard_pasting();
	}
	if (self.leader && ![e.charactersIgnoringModifiers.lowercaseString isEqualToString:@"w"] && fz_ui_edits(self, e)) return YES;
	if (self.framed && held == NSEventModifierFlagCommand && [e.charactersIgnoringModifiers isEqualToString:@"w"]) {
		[self tell:fz_ui_view_close];
		return YES;
	}
	return NO;
}
// Esc reaches the content as a key; AppKit's own meaning for it is not wanted too.
- (void)cancelOperation:(id)sender {
}
- (BOOL)windowShouldClose:(NSWindow *)w {
	[self tell:fz_ui_view_close];
	return NO;
}
- (void)windowDidResize:(NSNotification *)n {
	[self tell:fz_ui_view_resized];
}
- (void)windowDidChangeBackingProperties:(NSNotification *)n {
	[self tell:fz_ui_view_resized];
}
- (void)observeValueForKeyPath:(NSString *)path ofObject:(id)o change:(NSDictionary *)c context:(void *)context {
	if (context == fz_ui_looks_changed)
		[self tell:fz_ui_view_looks];
	else
		[super observeValueForKeyPath:path ofObject:o change:c context:context];
}
// More contrast or less motion, in System Settings under Accessibility.
- (void)displayOptionsChanged:(NSNotification *)n {
	[self tell:fz_ui_view_looks];
}
@end

char *fz_ui_view_new(uint64_t id, int mode, void **view) {
	FZ_UI_TRY
		FZ_UI_MAIN
		BOOL framed = mode == fz_ui_view_window;
		NSWindowStyleMask style = NSWindowStyleMaskNonactivatingPanel;
		style |= framed ? NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable : NSWindowStyleMaskBorderless;
		FZUIView *p = [[FZUIView alloc] initWithContentRect:NSMakeRect(0, 0, 400, 300)
							  styleMask:style
							    backing:NSBackingStoreBuffered
							      defer:YES];
		if (!p) return fz_ui_error(@"no window");
		p.framed = framed;
		p.keyed = mode != fz_ui_view_panel;
		p.releasedWhenClosed = NO;
		p.hidesOnDeactivate = NO;
		p.becomesKeyOnlyIfNeeded = NO;
		p.restorable = NO;
		p.animationBehavior = NSWindowAnimationBehaviorNone;
		p.title = @"fazai";
		if (framed) {
			p.floatingPanel = NO;
			p.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenNone;
			p.contentMinSize = NSMakeSize(360, 240);
			[p standardWindowButton:NSWindowZoomButton].hidden = YES;
			[p standardWindowButton:NSWindowMiniaturizeButton].hidden = YES;
		} else {
			p.opaque = NO;
			p.backgroundColor = NSColor.clearColor;
			p.hasShadow = NO;
			p.canHide = NO;
			p.excludedFromWindowsMenu = YES;
			p.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary |
					       NSWindowCollectionBehaviorStationary | NSWindowCollectionBehaviorIgnoresCycle;
			// Over the menu bar and its items, under every surface of the HUD: a level is what no
			// ordering within another can pass.
			p.level = NSStatusWindowLevel + 1;
		}
		// Set either way: left alone, AppKit lets clicks through transparent pixels.
		p.ignoresMouseEvents = NO;
		FZUIViewContent *v = [[FZUIViewContent alloc] initWithFrame:NSMakeRect(0, 0, 400, 300)];
		CALayer *l = [CALayer layer];
		l.contentsGravity = kCAGravityResize;
		v.layer = l;
		v.wantsLayer = YES;
		p.contentView = v;
		p.pixels = v;
		p.initialFirstResponder = v;
		p.delegate = p;
		p.ident = id;
		[NSApp addObserver:p forKeyPath:@"effectiveAppearance" options:0 context:fz_ui_looks_changed];
		[NSWorkspace.sharedWorkspace.notificationCenter addObserver:p
								   selector:@selector(displayOptionsChanged:)
								       name:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification
								     object:nil];
		*view = (void *)CFBridgingRetain(p);
	FZ_UI_CATCH
}

char *fz_ui_view_present(void *view, const uint8_t *bgra, size_t w, size_t h, double x, double y, double pw, double ph) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIView *p = (__bridge FZUIView *)view;
		void *img = NULL;
		char *err = fz_ui_image_new(bgra, w, h, &img);
		if (err) return err;
		[CATransaction begin];
		CATransaction.disableActions = YES;
		if (!p.framed) {
			NSRect r = fz_ui_flip(x, y, pw, ph);
			if (!NSEqualRects(p.frame, r)) [p setFrame:r display:NO];
		}
		p.pixels.layer.contents = (__bridge id)(CGImageRef)img;
		[CATransaction commit];
		fz_ui_image_free(img);
	FZ_UI_CATCH
}

char *fz_ui_view_open(void *view, double x, double y, double w, double h) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIView *p = (__bridge FZUIView *)view;
		NSRect r = [p frameRectForContentRect:fz_ui_flip(x, y, w, h)];
		NSScreen *on = nil;
		for (NSScreen *s in NSScreen.screens)
			if (NSPointInRect(NSMakePoint(NSMidX(r), NSMidY(r)), s.frame)) on = s;
		if (on) r = [p constrainFrameRect:r toScreen:on];
		[p setFrame:r display:NO];
	FZ_UI_CATCH
}

char *fz_ui_view_title(void *view, const char *title) {
	FZ_UI_TRY
		FZ_UI_MAIN
		((__bridge FZUIView *)view).title = [NSString stringWithUTF8String:title] ?: @"fazai";
	FZ_UI_CATCH
}

char *fz_ui_view_light(void *view, int on) {
	FZ_UI_TRY
		FZ_UI_MAIN
		((__bridge FZUIView *)view).appearance =
			[NSAppearance appearanceNamed:on ? NSAppearanceNameAqua : NSAppearanceNameDarkAqua];
	FZ_UI_CATCH
}

char *fz_ui_view_show(void *view, int on, int key, int *visible, int *number, int *has_key) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIView *p = (__bridge FZUIView *)view;
		if (on) {
			if (key) [p makeKeyAndOrderFront:nil];
			[p orderFrontRegardless]; // fazai is not the active app
			if (key) [p lead:p.leader];
		} else {
			[p orderOut:nil];
		}
		[CATransaction flush];
		*visible = p.visible;
		*number = (int)p.windowNumber;
		*has_key = p.keyWindow;
	FZ_UI_CATCH
}

char *fz_ui_view_ignore(void *view, int on, int *ignores) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIView *p = (__bridge FZUIView *)view;
		p.ignoresMouseEvents = on != 0;
		[CATransaction flush];
		*ignores = p.ignoresMouseEvents;
	FZ_UI_CATCH
}

char *fz_ui_view_hit(void *view, int *hit) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIView *p = (__bridge FZUIView *)view;
		*hit = p.visible && [NSWindow windowNumberAtPoint:NSMakePoint(NSMidX(p.frame), NSMidY(p.frame))
				      belowWindowWithWindowNumber:0] == p.windowNumber;
	FZ_UI_CATCH
}

int fz_ui_view_is_key(void *view) { return ((__bridge FZUIView *)view).keyWindow; }

void fz_ui_view_size(void *view, double *w, double *h, double *scale) {
	FZUIView *p = (__bridge FZUIView *)view;
	NSSize s = p.contentView.bounds.size;
	*w = s.width;
	*h = s.height;
	*scale = p.backingScaleFactor;
}

void fz_ui_view_free(void *view) {
	@autoreleasepool { @try {
		FZUIView *p = CFBridgingRelease(view);
		p.ident = 0;
		p.delegate = nil;
		[NSApp removeObserver:p forKeyPath:@"effectiveAppearance" context:fz_ui_looks_changed];
		[NSWorkspace.sharedWorkspace.notificationCenter removeObserver:p];
		[p orderOut:nil];
		[p close];
	FZ_UI_QUIET
}

void fz_ui_view_read(void *view, fz_ui_view_state *out) {
	@autoreleasepool { @try {
		FZUIView *p = (__bridge FZUIView *)view;
		*out = (fz_ui_view_state){
			.visible = p.visible,
			.can_key = p.canBecomeKeyWindow,
			.main = p.canBecomeMainWindow,
			.ignores = p.ignoresMouseEvents,
			.everywhere = (p.collectionBehavior & NSWindowCollectionBehaviorCanJoinAllSpaces) != 0,
			.level = p.level,
		};
	FZ_UI_QUIET
}

void fz_ui_looks(int *dark, int *reduced, int *contrast) {
	@autoreleasepool { @try {
		NSAppearanceName best = [NSApp.effectiveAppearance
			bestMatchFromAppearancesWithNames:@[ NSAppearanceNameAqua, NSAppearanceNameDarkAqua ]];
		*dark = [best isEqualToString:NSAppearanceNameDarkAqua];
		*reduced = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
		*contrast = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldIncreaseContrast;
	FZ_UI_QUIET
}

int fz_ui_main_screen(void) {
	@autoreleasepool { @try {
		NSScreen *s = NSScreen.mainScreen;
		NSUInteger i = s ? [NSScreen.screens indexOfObject:s] : NSNotFound;
		if (i != NSNotFound) return (int)i;
	FZ_UI_QUIET
	return -1;
}

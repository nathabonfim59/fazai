//go:build darwin && cgo

#include "native.h"

void fz_ui_dress(NSWindow *w, int theme) {
	// nil has the window follow the app, which follows the system.
	NSAppearance *a = nil;
	if (theme == 1) a = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
	if (theme == 2) a = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
	w.appearance = a;
}

static NSColor *fz_ui_rgb(uint32_t rgb) {
	return [NSColor colorWithSRGBRed:((rgb >> 16) & 0xff) / 255.0
				   green:((rgb >> 8) & 0xff) / 255.0
				    blue:(rgb & 0xff) / 255.0
				   alpha:1];
}

static NSColor *fz_ui_either(uint32_t light, uint32_t dark, BOOL ink) {
	return [NSColor colorWithName:nil
		      dynamicProvider:^NSColor *(NSAppearance *a) {
			      NSAppearanceName n = [a bestMatchFromAppearancesWithNames:@[ NSAppearanceNameAqua, NSAppearanceNameDarkAqua ]];
			      BOOL on = [n isEqualToString:NSAppearanceNameDarkAqua];
			      if (ink && NSWorkspace.sharedWorkspace.accessibilityDisplayShouldIncreaseContrast)
				      return on ? NSColor.whiteColor : NSColor.blackColor;
			      return fz_ui_rgb(on ? dark : light);
		      }];
}

NSColor *fz_ui_ink(uint32_t light, uint32_t dark) { return fz_ui_either(light, dark, YES); }
NSColor *fz_ui_ground(uint32_t light, uint32_t dark) { return fz_ui_either(light, dark, NO); }

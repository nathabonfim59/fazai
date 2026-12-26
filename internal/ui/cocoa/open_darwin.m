//go:build darwin && cgo

#include "native.h"
#include "open.h"

@interface FZUIOpen : NSObject
@property(nonatomic) uint64_t ident;
@property(nonatomic, strong) NSOpenPanel *panel;
@property(nonatomic) BOOL shown, freed;
@end
@implementation FZUIOpen
@end

char *fz_ui_open_new(uint64_t id, int files, const char *message, const char *button, void **out) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIOpen *o = [FZUIOpen new];
		o.ident = id;
		o.panel = [NSOpenPanel openPanel];
		if (!o.panel) return fz_ui_error(@"no open panel");
		o.panel.canChooseFiles = files != 0;
		o.panel.canChooseDirectories = files == 0;
		o.panel.allowsMultipleSelection = YES;
		o.panel.canCreateDirectories = NO;
		o.panel.resolvesAliases = YES;
		o.panel.message = [NSString stringWithUTF8String:message] ?: @"";
		o.panel.prompt = [NSString stringWithUTF8String:button] ?: @"";
		*out = (void *)CFBridgingRetain(o);
	FZ_UI_CATCH
}

char *fz_ui_open_show(void *panel, int *visible, int *number) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIOpen *o = (__bridge FZUIOpen *)panel;
		if (!o.shown) {
			o.shown = YES;
			[NSApp activate]; // fazai has no other window that activates it
			[o.panel beginWithCompletionHandler:^(NSModalResponse r) {
				@autoreleasepool { @try {
					if (o.freed) return;
					if (r == NSModalResponseOK)
						for (NSURL *u in o.panel.URLs)
							if (u.fileURL && u.path) fz_ui_go_open_path(o.ident, (char *)u.path.UTF8String);
					fz_ui_go_open_done(o.ident);
				FZ_UI_QUIET
			}];
		}
		*visible = o.panel.visible;
		*number = (int)o.panel.windowNumber;
	FZ_UI_CATCH
}

char *fz_ui_open_theme(void *panel, int theme) {
	FZ_UI_TRY
		FZ_UI_MAIN
		fz_ui_dress(((__bridge FZUIOpen *)panel).panel, theme);
	FZ_UI_CATCH
}

char *fz_ui_open_hide(void *panel, int *visible, int *key) {
	FZ_UI_TRY
		FZ_UI_MAIN
		FZUIOpen *o = (__bridge FZUIOpen *)panel;
		if (o.panel.visible) [o.panel cancel:nil];
		if (o.panel.visible) [o.panel orderOut:nil];
		*visible = o.panel.visible;
		*key = o.panel.keyWindow;
	FZ_UI_CATCH
}

void fz_ui_open_free(void *panel) {
	@autoreleasepool { @try {
		FZUIOpen *o = CFBridgingRelease(panel);
		o.freed = YES;
		if (o.panel.visible) [o.panel cancel:nil];
	FZ_UI_QUIET
}

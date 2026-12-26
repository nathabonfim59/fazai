#import "native.h"
#include "clipboard.h"

char *fz_ui_copy(const char *utf8, size_t n) {
	FZ_UI_TRY
		FZ_UI_MAIN
		NSString *s = [[NSString alloc] initWithBytes:utf8 length:n encoding:NSUTF8StringEncoding];
		if (!s) return fz_ui_error(@"the text is not UTF-8");
		NSPasteboard *board = NSPasteboard.generalPasteboard;
		[board clearContents];
		if (![board setString:s forType:NSPasteboardTypeString])
			return fz_ui_error(@"the pasteboard did not take the text");
	FZ_UI_CATCH
}

#ifndef FZ_UI_CLIPBOARD_H
#define FZ_UI_CLIPBOARD_H
#import <AppKit/AppKit.h>

// Keeps the clipboard from pages. Main thread only.

// One more page is about to open: NO when the clipboard can't be kept from it. Each YES needs a
// drop once the page is gone.
BOOL fz_ui_clipboard_keep(void);
void fz_ui_clipboard_drop(void);
// The user pressed the keys for copying or cutting, or for pasting, with a page in front.
void fz_ui_clipboard_copying(void);
void fz_ui_clipboard_pasting(void);

#endif

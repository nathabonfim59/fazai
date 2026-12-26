#ifndef FZ_UI_CLIPBOARD_H
#define FZ_UI_CLIPBOARD_H
#include <stddef.h>

// Puts n bytes of UTF-8 on the general pasteboard as plain text. Main thread only; returns as
// app.h's functions do.
char *fz_ui_copy(const char *utf8, size_t n);

#endif

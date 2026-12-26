// Stand-ins for the names internal/ui/cocoa/native.h uses. Written for this check: only a Mac has
// the real ones.
#ifndef FAZAI_STUB_APPKIT_H
#define FAZAI_STUB_APPKIT_H
#include <CoreGraphics/CoreGraphics.h>
typedef signed char BOOL;
typedef double NSTimeInterval;
typedef CGRect NSRect;
typedef struct NSString NSString;
typedef struct NSException NSException;
typedef struct NSEvent NSEvent;
typedef struct NSWindow NSWindow;
typedef struct NSView NSView;
typedef struct NSColor NSColor;
#endif

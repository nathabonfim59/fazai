// See AppKit.h here.
#ifndef FAZAI_STUB_COREGRAPHICS_H
#define FAZAI_STUB_COREGRAPHICS_H
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
typedef double CGFloat;
typedef struct { CGFloat x, y; } CGPoint;
typedef struct { CGFloat width, height; } CGSize;
typedef struct { CGPoint origin; CGSize size; } CGRect;
typedef struct __CGEvent *CGEventRef;

// For internal/desktop/macos/cgtest. The values are not the real ones: nothing here ever runs.
typedef long CFIndex;
typedef const struct __CFString *CFStringRef;
typedef const struct __CFData *CFDataRef;
typedef struct CGDataProvider *CGDataProviderRef;
typedef struct CGColorSpace *CGColorSpaceRef;
typedef struct CGImage *CGImageRef;
typedef uint32_t CGBitmapInfo;
enum { kCGImageAlphaPremultipliedFirst, kCGBitmapByteOrder32Little, kCGRenderingIntentDefault };
extern const CFStringRef kCGColorSpaceSRGB;
CFDataRef CFDataCreate(const void *allocator, const uint8_t *bytes, CFIndex n);
void CFRelease(const void *what);
CGDataProviderRef CGDataProviderCreateWithCFData(CFDataRef data);
void CGDataProviderRelease(CGDataProviderRef p);
CGColorSpaceRef CGColorSpaceCreateWithName(CFStringRef name);
void CGColorSpaceRelease(CGColorSpaceRef space);
CGImageRef CGImageCreate(size_t w, size_t h, size_t bits, size_t pixel, size_t stride, CGColorSpaceRef space, CGBitmapInfo info,
	CGDataProviderRef p, const CGFloat *decode, bool interpolate, int intent);
#endif

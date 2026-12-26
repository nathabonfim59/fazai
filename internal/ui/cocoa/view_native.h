#ifndef FZ_UI_VIEW_NATIVE_H
#define FZ_UI_VIEW_NATIVE_H
#import <AppKit/AppKit.h>

// The window of view.h, for the page that lies in it.
@interface FZUIView : NSPanel <NSWindowDelegate>
@property(nonatomic) uint64_t ident; // 0 once it is being freed
@property(nonatomic) BOOL framed, keyed;
// No window may open on top of it, such as a page's calendar.
@property(nonatomic) BOOL childless;
// The page over the pixels, with the round corners Go drew those with, and which of the two gets
// the keys.
- (void)host:(NSView *)page radius:(double)radius;
- (void)unhost:(NSView *)page;
- (void)lead:(NSView *)page;
@property(nonatomic, weak) NSView *leader;
@end

#endif

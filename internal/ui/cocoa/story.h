#ifndef FZ_UI_STORY_H
#define FZ_UI_STORY_H

// The controls of a transcript in a form: a list with rows of two lines, and a long text to read.
// Main thread only; functions returning char * follow app.h.

enum {
	fz_ui_ctl_items = 20,
	fz_ui_ctl_story,
	fz_ui_ctl_note, // read-only text that scrolls, which the Tab key gets out of
};

// A stretch of a story's text, in UTF-16 units; ink as in StoryInk.
typedef struct {
	int at, len, ink;
	double above, in;
} fz_ui_run;

char *fz_ui_story_write(void *form, int ctl, int at, int n, const char *text, const fz_ui_run *runs, int count);
int fz_ui_story_at_end(void *form, int ctl);
void fz_ui_story_scroll(void *form, int ctl, int end);

// For tests.
char *fz_ui_story_state(void *form, int ctl, int *from, int *to, double *y);
void fz_ui_story_select(void *form, int ctl, int from, int to, double y);

#ifdef __OBJC__
#import <AppKit/AppKit.h>
#include "native.h"

// What form_darwin.m and story_darwin.m have of each other.
NSView *fz_ui_story_new(int kind, int ctl, int tone, NSString *text);
NSView *fz_ui_items_new(int ctl, id<NSTableViewDataSource, NSTableViewDelegate> owner);
BOOL fz_ui_is_items(NSTableView *t);
NSView *fz_ui_items_cell(NSTableView *t, NSString *row);

NSFont *fz_ui_form_font(BOOL heading);
NSColor *fz_ui_tone(int tone);
NSView *fz_ui_form_inner(void *form, int ctl);
uint64_t fz_ui_form_id(NSWindow *w);
fz_ui_cause fz_ui_form_cause(NSWindow *w);
#endif

#endif

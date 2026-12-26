#ifndef FZ_UI_VIEW_H
#define FZ_UI_VIEW_H
#include <stddef.h>
#include <stdint.h>

// The window of a plugin's view, which shows pixels Go drew and reports input under id: mouse
// through fz_ui_go_pointer, the rest through fz_ui_go_view. It never activates fazai. Main thread
// only; functions returning char * follow app.h.

enum { fz_ui_view_full, fz_ui_view_window, fz_ui_view_panel };

char *fz_ui_view_new(uint64_t id, int mode, void **view);
// Copies w x h premultiplied BGRA pixels into the view. One without a frame of the system's also
// goes to a rectangle in desktop points.
char *fz_ui_view_present(void *view, const uint8_t *bgra, size_t w, size_t h, double x, double y, double pw, double ph);
// Places a framed window by its content, in desktop points, where all of it can be reached.
char *fz_ui_view_open(void *view, double x, double y, double w, double h);
char *fz_ui_view_title(void *view, const char *title);
char *fz_ui_view_light(void *view, int on);
// Orders the window in, with the keyboard when key is set, or out.
char *fz_ui_view_show(void *view, int on, int key, int *visible, int *number, int *has_key);
char *fz_ui_view_ignore(void *view, int on, int *ignores);
char *fz_ui_view_hit(void *view, int *hit);
int fz_ui_view_is_key(void *view);
// The content's size in points and its pixels a point.
void fz_ui_view_size(void *view, double *w, double *h, double *scale);
void fz_ui_view_free(void *view);

typedef struct {
	int visible, can_key, main, ignores, everywhere;
	long level;
} fz_ui_view_state;
void fz_ui_view_read(void *view, fz_ui_view_state *out);

// The system's appearance, and the display with the keyboard focus as an index of its displays,
// -1 for none.
void fz_ui_looks(int *dark, int *reduced, int *contrast);
int fz_ui_main_screen(void);

#endif

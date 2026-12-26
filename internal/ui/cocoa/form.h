#ifndef FZ_UI_FORM_H
#define FZ_UI_FORM_H
#include <stdint.h>

// A titled window of native controls that takes the keyboard without activating fazai. Go decides
// where every control goes and what it shows. Lengths are points, y down from the top left of the
// window's content or, for a control in the scrolled body, of the body. Main thread only;
// functions returning char * follow app.h.

enum {
	fz_ui_ctl_text,
	fz_ui_ctl_heading,
	fz_ui_ctl_button,
	fz_ui_ctl_radio,
	fz_ui_ctl_check,
	fz_ui_ctl_edit,
	fz_ui_ctl_list,
	fz_ui_ctl_message, // read-only text that scrolls
	fz_ui_ctl_row,     // a flat button in bold, its text at the left
	fz_ui_ctl_flat,    // a flat button that reads like a link
	fz_ui_ctl_slider,
	fz_ui_ctl_rule, // a line across
	fz_ui_ctl_copy, // a field to copy from
};

char *fz_ui_form_new(uint64_t id, const char *title, double w, double h, double minw, double minh, void **form);
typedef struct {
	uint32_t light, dark; // 0xRRGGBB
} fz_ui_pair;
// Adds a control. ink is its text's colour, NULL for the plain one. group tells radio groups apart, from 0 to 7; a radio of group -1 stands alone, and
// Go turns the others of its choice off. name is for assistive technology.
char *fz_ui_form_add(void *form, int ctl, int kind, int body, const fz_ui_pair *ink, int group, const char *text, const char *name);
// Changes a control; text NULL leaves its text alone.
char *fz_ui_form_set(void *form, int ctl, const char *text, int hidden, int enabled, int on);
// Fills a list with rows separated by newlines and selects one, or none with -1.
char *fz_ui_form_rows(void *form, int ctl, const char *rows, int changed, int selected);
// Takes a control away, without an event.
char *fz_ui_form_remove(void *form, int ctl);
// Sets a slider of whole steps from 0 to max, unless the user holds it. spoken is its value in words.
char *fz_ui_form_slide(void *form, int ctl, int max, int pos, const char *spoken);
char *fz_ui_form_describe(void *form, int ctl, const char *name, const char *hint);
// Has the Tab key go through these controls in this order.
char *fz_ui_form_order(void *form, const int *ctls, int n);
char *fz_ui_form_place(void *form, int ctl, double x, double y, double w, double h);
// Sets where the scrolled body starts and how tall its content is.
char *fz_ui_form_body(void *form, double top, double content);
void fz_ui_form_size(void *form, double *w, double *h);
double fz_ui_form_width(void *form, int ctl);
double fz_ui_form_height(void *form, int ctl, double w);
// The size of text in the font of a kind of control, on one line or wrapped to width above 0.
void fz_ui_form_measure(int kind, const char *text, double width, double *w, double *h);
void fz_ui_form_metrics(double *line, double *row);
void fz_ui_form_focus(void *form, int ctl);
// The control with the keyboard within the window, or 0.
int fz_ui_form_focused(void *form);
// How far the body is scrolled and how much of it shows; to 0 or above scrolls it first.
void fz_ui_form_scroll(void *form, double to, double *y, double *h);

// key also gives it the keyboard; center puts it in the middle of the main display's work area.
char *fz_ui_form_show(void *form, int key, int center, int *visible, int *number);
// Has every key pressed in the window go to fz_ui_go_form_press first.
void fz_ui_form_record(void *form, int on);
char *fz_ui_form_hide(void *form, int *visible, int *key);
int fz_ui_form_is_key(void *form);
// 0 has it look as the system does, 1 light and 2 dark.
char *fz_ui_form_theme(void *form, int theme);
void fz_ui_form_free(void *form);

// For tests, which never show it.
void fz_ui_form_act(void *form, int ctl, const char *text, int row);
char *fz_ui_form_draw(void *form, double w, double h, int dark, uint8_t *bgra, int pw, int ph);

#endif

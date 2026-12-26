#ifndef FZ_UI_WEB_H
#define FZ_UI_WEB_H
#include <stddef.h>
#include <stdint.h>

// A page in a view of fz_ui_view_new, over the pixels Go drew. It decides nothing: every question
// goes to Go under id. Main thread only, but for fz_ui_web_rules; functions returning char *
// follow app.h.

// Why this WebKit can't be held to the rules, or NULL. Any thread.
char *fz_ui_web_missing(void);
// Compiles the block list every page gets, into a folder of fazai's. fz_ui_go_web_rules says how
// it went. Any thread, while the main thread runs its loop.
void fz_ui_web_rules(uint64_t id, const char *json, const char *folder);

typedef struct {
	const char *scheme, *policy, *script;
	const char *off, *must; // names of features, one a line
	double radius;
} fz_ui_web_settings;
char *fz_ui_web_new(uint64_t id, void *view, const fz_ui_web_settings *s, void **web);
char *fz_ui_web_load(void *web, const char *uri);
// Hands the page JSON, or asks it nothing at all; fz_ui_go_web_called follows either.
char *fz_ui_web_receive(void *web, const char *json);
char *fz_ui_web_ping(void *web);
// In points from the top left of the view's content.
char *fz_ui_web_place(void *web, double x, double y, double w, double h);
void fz_ui_web_show(void *web, int on);
void fz_ui_web_focus(void *web, int on);
void fz_ui_web_menus(void *web, int hold);
// Has the page believe that the pointer left, and keeps it there while on.
void fz_ui_web_mute(void *web, int on);
char *fz_ui_web_memory(void *web, int64_t *bytes);
// Ends the page and its process, hung or not.
void fz_ui_web_free(void *web);

// Answers to fz_ui_go_web_request, 0 once WebKit no longer wants one. headers are names and values
// in turn, one a line.
int fz_ui_web_respond(void *web, uint64_t task, int status, const char *headers);
int fz_ui_web_data(void *web, uint64_t task, const void *bytes, size_t n);
void fz_ui_web_finish(void *web, uint64_t task);
void fz_ui_web_refuse(void *web, uint64_t task);

// For tests: the page's processes, and the main loop run for a while.
void fz_ui_web_pids(void *web, int *page, int *gpu);
void fz_ui_web_run(double seconds);
// A click as the user's, or ⌘ and a key, handed to the view's window; and how many tracking areas
// the page has.
void fz_ui_web_click(void *web, double x, double y);
void fz_ui_web_press(void *web, const char *key, int code);
int fz_ui_web_areas(void *web);
// For tests too: fazai itself writes text to the clipboard, as its Copy button does.
int fz_ui_web_copy(const char *utf8);

#endif

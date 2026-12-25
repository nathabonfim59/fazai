// The few WebKitGTK 6 calls webview.go makes. The library is opened at run time, so fazai builds
// and starts without it; every type of its own is a plain pointer here.
#ifndef FAZAI_WEBVIEW_BRIDGE_H
#define FAZAI_WEBVIEW_BRIDGE_H

#include <gtk/gtk.h>
#include <stdint.h>

// fz_wv_open loads the library once and finds every call. It returns NULL, or why not.
const char *fz_wv_open(void);

// Everything below needs a fz_wv_open that returned NULL, and the GTK main thread.
typedef struct {
	uint64_t id;
	GtkWidget *view;
	void *content;
	void *menu; // the open menu of a select
	gboolean menus_off;
} fz_wv;

fz_wv *fz_wv_new(uint64_t id, const char *scheme, const char *csp, const char *script, const char *style, const GdkRGBA *ground);
void fz_wv_free(fz_wv *w);
void fz_wv_load(fz_wv *w, const char *uri);
void fz_wv_ground(fz_wv *w, const GdkRGBA *ground);
void fz_wv_call(fz_wv *w, const char *body, const char *data);
void fz_wv_kill(fz_wv *w);
void fz_wv_menus(fz_wv *w, gboolean off);

void fz_wv_answer(void *request, GInputStream *in, int64_t size, const char *type);
void fz_wv_answer_fd(void *request, int fd, int64_t size, const char *type);
void fz_wv_refuse(void *request);

// fz_wv_signals makes every signal handler a library installed run on the alternate stack, which
// Go requires of them.
void fz_wv_signals(void);

#endif

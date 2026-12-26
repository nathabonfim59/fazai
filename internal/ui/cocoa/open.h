#ifndef FZ_UI_OPEN_H
#define FZ_UI_OPEN_H
#include <stdint.h>

// The system's chooser of files or folders that exist. Main thread only; functions returning
// char * follow app.h.
char *fz_ui_open_new(uint64_t id, int files, const char *message, const char *button, void **panel);
// Shows it, once: the answer goes to fz_ui_go_open_path and fz_ui_go_open_done.
char *fz_ui_open_show(void *panel, int *visible, int *number);
// 0 has it look as the system does, 1 light and 2 dark.
char *fz_ui_open_theme(void *panel, int theme);
// Cancels it.
char *fz_ui_open_hide(void *panel, int *visible, int *key);
void fz_ui_open_free(void *panel);

extern void fz_ui_go_open_path(uint64_t panel, char *path);
extern void fz_ui_go_open_done(uint64_t panel);

#endif

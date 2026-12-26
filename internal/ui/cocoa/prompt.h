#ifndef FZ_UI_PROMPT_H
#define FZ_UI_PROMPT_H
#include <stdint.h>

// The panel to type a request in: one field on a plate. It takes the keyboard without
// activating fazai, so the app in front stays in front. Main thread only; functions returning
// char * follow app.h.

typedef struct {
	uint32_t light, dark; // 0xRRGGBB
} fz_ui_prompt_ink;

typedef struct {
	fz_ui_prompt_ink plate, border, text, muted;
	double radius, inset, size; // points
} fz_ui_prompt_look;

char *fz_ui_prompt_new(uint64_t id, const char *placeholder, const char *name, fz_ui_prompt_look look, void **prompt);
// Shows the panel at a rectangle in desktop points; key also gives it the keyboard.
char *fz_ui_prompt_show(void *prompt, double x, double y, double w, double h, int key, int *visible, int *number);
char *fz_ui_prompt_hide(void *prompt, int *visible, int *key);
int fz_ui_prompt_is_key(void *prompt);
// 0 has it look as the system does, 1 light and 2 dark.
char *fz_ui_prompt_theme(void *prompt, int theme);
char *fz_ui_prompt_clear(void *prompt);
void fz_ui_prompt_free(void *prompt);

// For tests, which never show it: types text and presses Return or Esc.
void fz_ui_prompt_type(void *prompt, const char *text, int escape);
// Draws the panel's content into w x h premultiplied BGRA pixels.
char *fz_ui_prompt_draw(void *prompt, double pw, double ph, uint8_t *bgra, int w, int h);

#endif

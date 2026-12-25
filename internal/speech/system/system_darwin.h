#pragma once

// One synthesizer speaks one line at a time. Every call may come from any thread and returns
// without waiting for sound.

// The voices, one per line: identifier, name, language, quality and traits, separated by tabs. The
// caller frees it; NULL when macOS gave none.
char *fz_voice_list(void);

enum { FZ_VOICE_OK, FZ_VOICE_MISSING, FZ_VOICE_FAILED };

// Starts a line. Text is plain, never SSML.
int fz_voice_speak(const char *identifier, const char *text, float rate, float volume);
// Whether the line still sounds or waits to.
int fz_voice_busy(void);
// Silences the line in the middle of a word.
void fz_voice_stop(void);
// Lets go of the synthesizer, and silences it.
void fz_voice_rest(void);

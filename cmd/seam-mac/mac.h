#pragma once
#include <stddef.h>
#include <stdint.h>

typedef struct {
	int kind; // see KIND_* below
	double x, y, dx, dy;
	int code; // key code or button number
	int down, repeat, pixels;
	uint64_t flags;
} seam_event;

enum { KIND_MOVE = 1, KIND_BUTTON, KIND_WHEEL, KIND_KEY, KIND_MODIFIER };

int mac_trusted(int prompt);
int mac_start_tap(void);
void mac_capture(void);
void mac_release(double x, double y);
int mac_displays(double *out, int max);
int mac_secure_input(void);
void mac_run_app(const char *code);
void mac_set_status(const char *text, const char *symbol);
void mac_set_clip_blocked(int blocked);

// Clipboard. name is NULL for the normal one; tests use a private one.
long mac_clip_count(const char *name);
int mac_clip_blocked(void);
// Returns 1 with data to free, 0 for nothing to share, -1 for empty.
int mac_clip_read(const char *name, int *kind, void **data, size_t *size);
int mac_clip_write(const char *name, int kind, const void *data, size_t size);

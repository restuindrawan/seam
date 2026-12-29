#pragma once
#include <stddef.h>
#include <stdint.h>

typedef struct {
	int kind; // see KIND_* below
	double x, y, dx, dy;
	int code; // key code or button number
	int down, pixels;
	uint64_t flags;
	uint64_t sender; // which device, see mac_device; 0 if unknown
} seam_event;

enum { KIND_MOVE = 1, KIND_BUTTON, KIND_WHEEL, KIND_KEY, KIND_MODIFIER };

typedef struct {
	int vendor, product;
	int keyboard, mouse;
	char name[128];
} seam_device;

typedef void (*seam_changed)(void);
static inline void seam_call(seam_changed f) { f(); }

int mac_trusted(int prompt);
int mac_start_tap(void);
void mac_enable_tap(int on);
void mac_capture(void);
void mac_release(double x, double y);
// Repairs what macOS undid without saying so. Call it now and then.
void mac_check(void);
int mac_displays(double *out, int max);
int mac_secure_input(void);
char *mac_computer_name(void); // free

// Fills in the device behind a seam_event's sender. Returns 0 if there is none.
int mac_device(uint64_t sender, seam_device *out);
// Lists connected keyboards and pointing devices.
int mac_devices(seam_device *out, int max);

// Input that comes from the PC. held is a bit per mouse button.
void mac_inject_wake(void);
void mac_inject_move(double x, double y, int dx, int dy, int held);
void mac_inject_button(double x, double y, int button, int down, int clicks, uint64_t flags);
void mac_inject_wheel(int dx, int dy, uint64_t flags);
void mac_inject_key(int code, int down, int repeat, uint64_t flags);
int mac_caps_lock(void);
void mac_set_caps_lock(int on);
double mac_double_click_time(void);

// Clipboard. name is NULL for the normal one; tests use a private one.
long mac_clip_count(const char *name);
int mac_clip_blocked(void);
// Returns 1 with data to free, 0 for nothing to share, -1 for empty.
int mac_clip_read(const char *name, int *kind, void **data, size_t *size);
int mac_clip_write(const char *name, int kind, const void *data, size_t size);

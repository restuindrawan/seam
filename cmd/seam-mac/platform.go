package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon -framework IOKit -framework SystemConfiguration
#include <stdlib.h>
#include "mac.h"
*/
import "C"

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"seam/internal/core"
	"seam/internal/engine"
)

// mac is this computer.
type mac struct {
	name     string
	displays atomic.Pointer[[]core.Rect]
	devices  atomic.Pointer[[]engine.Device]
	senders  sync.Map // uint64 → device id
	keys     atomic.Pointer[core.Keymap]
	in       injected
}

func newMac() *mac {
	n := C.mac_computer_name()
	defer C.free(unsafe.Pointer(n))
	m := &mac{name: C.GoString(n)}
	m.refresh()
	return m
}

// refresh looks for changed displays and devices and reports whether the
// devices are different from before.
func (m *mac) refresh() bool {
	var b [16 * 4]C.double
	rects := make([]core.Rect, int(C.mac_displays(&b[0], 16)))
	for i := range rects {
		r := b[i*4:]
		rects[i] = core.Rect{X: float64(r[0]), Y: float64(r[1]), W: float64(r[2]), H: float64(r[3])}
	}
	m.displays.Store(&rects)

	var d [32]C.seam_device
	var list []engine.Device
	for _, c := range d[:C.mac_devices(&d[0], 32)] {
		id, name := describe(&c)
		kind := "mouse"
		switch {
		case c.keyboard != 0:
			kind = "keyboard"
		case strings.Contains(strings.ToLower(name), "trackpad"):
			kind = "trackpad"
		}
		if i := slices.IndexFunc(list, func(o engine.Device) bool { return o.ID == id }); i < 0 {
			list = append(list, engine.Device{ID: id, Name: name, Kind: kind})
		} else if list[i].Kind != kind {
			list[i].Kind = "combo" // one receiver for a keyboard and a mouse
		}
	}
	old := m.devices.Swap(&list)
	return old != nil && !slices.Equal(*old, list)
}

// describe gives a device an id that survives reconnecting it. Two devices of
// the same model count as one.
func describe(c *C.seam_device) (id, name string) {
	name = C.GoString(&c.name[0])
	return fmt.Sprintf("%04x:%04x:%s", int(c.vendor), int(c.product), name), name
}

// deviceOf returns the id of the device an event came from, or "".
func (m *mac) deviceOf(sender uint64) string {
	if sender == 0 {
		return ""
	}
	if id, ok := m.senders.Load(sender); ok {
		return id.(string)
	}
	var d C.seam_device
	id := ""
	if C.mac_device(C.uint64_t(sender), &d) != 0 {
		id, _ = describe(&d)
	}
	m.senders.Store(sender, id)
	return id
}

func (m *mac) Name() string             { return m.name }
func (m *mac) Displays() []core.Rect    { return *m.displays.Load() }
func (m *mac) Devices() []engine.Device { return *m.devices.Load() }

func (*mac) Host(on bool)          { C.mac_enable_tap(C.int(flag(on))) }
func (*mac) Capture()              { C.mac_capture() }
func (*mac) Release(at core.Point) { C.mac_release(C.double(at.X), C.double(at.Y)) }

func (m *mac) setModifiers(command, option, control string) {
	k, err := core.NewKeymap(command, option, control)
	if err != nil {
		log.Printf("settings: %v; using the defaults", err)
		k, _ = core.NewKeymap("ctrl", "alt", "win")
	}
	m.keys.Store(&k)
}

// injected is the state of the input that comes from the PC. Only the goroutine
// that serves the connection uses it.
type injected struct {
	pos    core.Point
	held   int    // a bit per mouse button
	mods   uint64 // modifier flags
	caps   bool
	down   map[int32]bool
	clicks int
	last   struct {
		button int32
		pos    core.Point
		at     time.Time
	}
}

const flagCapsLock = 1 << 16

func (m *mac) Enter() {
	C.mac_inject_wake()
	m.in.caps = C.mac_caps_lock() != 0
}

func (m *mac) Leave() {}

func (m *mac) Move(x, y int32) {
	b := core.Bounds(m.Displays())
	p := core.Point{X: b.X + math.Floor(float64(x)*b.W/65536), Y: b.Y + math.Floor(float64(y)*b.H/65536)}
	dx, dy := p.X-m.in.pos.X, p.Y-m.in.pos.Y
	m.in.pos = p
	C.mac_inject_move(C.double(p.X), C.double(p.Y), C.int(dx), C.int(dy), C.int(m.in.held))
}

// Button also counts clicks: unlike Windows, macOS expects whoever creates a
// click to say whether it is the second of a double-click.
func (m *mac) Button(b int32, down bool) {
	if b < 0 || b > core.ButtonForward {
		return
	}
	in := &m.in
	if down {
		in.held |= 1 << b
		again := in.last.button == b && time.Since(in.last.at).Seconds() < float64(C.mac_double_click_time()) &&
			math.Hypot(in.pos.X-in.last.pos.X, in.pos.Y-in.last.pos.Y) < 5
		if !again {
			in.clicks = 0
		}
		in.clicks++
		in.last.button, in.last.pos, in.last.at = b, in.pos, time.Now()
	} else {
		in.held &^= 1 << b
	}
	C.mac_inject_button(C.double(in.pos.X), C.double(in.pos.Y), C.int(b), C.int(flag(down)), C.int(in.clicks), C.uint64_t(in.flags()))
}

func (m *mac) Wheel(dx, dy int32) {
	// One notch is 120 and scrolls about 100 pixels; Windows counts rightwards.
	C.mac_inject_wheel(C.int(-dx*5/6), C.int(dy*5/6), C.uint64_t(m.in.flags()))
}

func (m *mac) Key(scan int32, down bool) {
	code, ok := m.keys.Load().ToMac(scan)
	if !ok {
		return
	}
	in := &m.in
	if core.IsCapsLock(code) {
		if down && !in.down[scan] {
			in.caps = !in.caps
			C.mac_set_caps_lock(C.int(flag(in.caps)))
		}
	}
	repeat := down && in.down[scan]
	if in.down == nil {
		in.down = map[int32]bool{}
	}
	if down {
		in.down[scan] = true
	} else {
		delete(in.down, scan)
	}
	if core.IsCapsLock(code) {
		return
	}
	if core.MacModifierFlag(code) != 0 {
		if repeat {
			return // macOS never repeats these
		}
		in.mods = 0
		for s := range in.down {
			if c, ok := m.keys.Load().ToMac(s); ok {
				in.mods |= core.MacModifierFlag(c)
			}
		}
	}
	C.mac_inject_key(C.int(code), C.int(flag(down)), C.int(flag(repeat)), C.uint64_t(in.flags()))
}

func (in *injected) flags() uint64 {
	if in.caps {
		return in.mods | flagCapsLock
	}
	return in.mods
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

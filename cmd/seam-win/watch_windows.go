package main

import (
	"log"
	"math"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"seam/internal/core"
)

var (
	procSetWindowsHook   = user32.NewProc("SetWindowsHookExW")
	procUnhook           = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHook     = user32.NewProc("CallNextHookEx")
	procSetWinEventHook  = user32.NewProc("SetWinEventHook")
	procGetCursorPos     = user32.NewProc("GetCursorPos")
	procSetCursorPos     = user32.NewProc("SetCursorPos")
	procSetCursor        = user32.NewProc("SetCursor")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSetLayered       = user32.NewProc("SetLayeredWindowAttributes")
	procGetRawInputData  = user32.NewProc("GetRawInputData")
	procRegisterRawInput = user32.NewProc("RegisterRawInputDevices")
	procSetPriority      = kernel32.NewProc("SetThreadPriority")
	procCurrentThread    = kernel32.NewProc("GetCurrentThread")
	procSetTimer         = user32.NewProc("SetTimer")
	procKillTimer        = user32.NewProc("KillTimer")
	procTrackMouse       = user32.NewProc("TrackMouseEvent")
)

const hideTimer = 1

const (
	msgHost    = wmApp + iota // wParam: on
	msgCapture                // hide and freeze the pointer
	msgRelease                // wParam, lParam: where to show it
	msgMask
	msgHide // make the pointer invisible until it moves
	msgShow
)

const (
	injectedMouse = 0x01
	extendedKey   = 0x01
	injectedKey   = 0x10
	releasedKey   = 0x80
)

type mouseHookInfo struct {
	at                point
	data, flags, time uint32
	extra             uintptr
}

type keyHookInfo struct {
	vk, scan, flags, time uint32
	extra                 uintptr
}

// watcher follows this PC's own keyboard and mouse while they are the ones used.
// Windows calls hooks on the thread that set them, so all the work happens on
// one thread. Host, Capture and Release only post a message to it: they are
// called from inside a hook, where waiting for that thread would never end.
type watcher struct {
	sw       *core.Switcher           // set before Host(true)
	shared   func(device string) bool // same
	injected atomic.Bool              // tests: follow input made by programs too

	hwnd            uintptr
	mouseHook       uintptr
	keyHook         uintptr
	device          string // the mouse that moved last
	held            map[uint32]bool
	jumpedFrom      point // where the pointer was before Seam moved it
	jumped, trapped bool
	hidden          bool
	hiddenAt        point
}

// watch is what the callbacks below belong to; Windows passes them no context.
var watch watcher

func (w *watcher) start() error {
	ready := make(chan error)
	go func() {
		runtime.LockOSThread()
		const highest = 2
		thread, _, _ := procCurrentThread.Call()
		procSetPriority.Call(thread, highest) // every mouse movement waits for this thread

		const layered, topmost, toolWindow, noActivate, popup = 0x80000, 0x8, 0x80, 0x8000000, 0x80000000
		hwnd, err := newWindow("SeamInput", syscall.NewCallback(watchMessage), layered|topmost|toolWindow|noActivate, popup)
		if err == nil {
			// As good as invisible, but unlike a fully transparent window it
			// still decides what the pointer over it looks like: nothing.
			const useAlpha = 2
			procSetLayered.Call(hwnd, 0, 1, useAlpha)
			w.hwnd = hwnd
			const desktopSwitch, outOfContext = 0x20, 0
			procSetWinEventHook.Call(desktopSwitch, desktopSwitch, 0, syscall.NewCallback(onDesktopSwitch), 0, 0, outOfContext)
		}
		ready <- err
		if err == nil {
			runMessages()
		}
	}()
	return <-ready
}

func (w *watcher) Host(on bool) { post(w.hwnd, msgHost, oneIf(on), 0) }
func (w *watcher) Capture()     { post(w.hwnd, msgCapture, 0, 0) }
func (w *watcher) Release(at core.Point) {
	post(w.hwnd, msgRelease, uintptr(int(at.X)), uintptr(int(at.Y)))
}

// Hide and Show are for while the Mac's mouse is used.
func (w *watcher) Hide() { post(w.hwnd, msgHide, 0, 0) }
func (w *watcher) Show() { post(w.hwnd, msgShow, 0, 0) }

func watchMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	w := &watch
	switch msg {
	case msgHide: // once the last movement has arrived
		const settled = 30 // ms
		procSetTimer.Call(hwnd, hideTimer, settled, 0)
	case wmTimer:
		procKillTimer.Call(hwnd, hideTimer)
		w.hide()
	case msgShow:
		procKillTimer.Call(hwnd, hideTimer)
		w.show()
	case wmMouseMove, wmMouseLeave:
		if cursor() != w.hiddenAt {
			w.show() // someone uses this PC's own mouse
		} else if msg == wmMouseMove {
			w.trackLeaving()
		}
	case wmLeftDown, wmRightDown, wmMiddleDown, wmWheel:
		w.show()
	case msgHost:
		procKillTimer.Call(hwnd, hideTimer)
		w.show()
		w.unhook()
		if wParam != 0 {
			w.hook()
		}
	case msgCapture:
		w.trap()
	case msgRelease:
		w.trapped = false
		const hide = 0
		procShowWindow.Call(w.hwnd, hide)
		w.jump(point{int32(wParam), int32(lParam)})
	case msgMask:
		// Otherwise letting go of the Windows key after the shortcut opens the
		// Start menu. This key code is not assigned to anything.
		sendKey(keybdInput{vk: 0xE8})
		sendKey(keybdInput{vk: 0xE8, flags: keyUp})
	case wmDisplay: // the screens changed, and with them where the middle is
		if w.trapped {
			w.trap()
		}
	case wmSetCursor:
		procSetCursor.Call(0)
		return 1
	case wmInput:
		if h, ok := rawInputDevice(lParam); ok {
			w.device = mouseID(h)
		}
		return passOn(hwnd, msg, wParam, lParam)
	default:
		return passOn(hwnd, msg, wParam, lParam)
	}
	return 0
}

type rawInputRegistration struct {
	page, usage uint16
	flags       uint32
	target      uintptr
}

func (w *watcher) hook() {
	const keyboardLL, mouseLL = 13, 14
	var err error
	w.held = map[uint32]bool{}
	w.keyHook, _, err = procSetWindowsHook.Call(keyboardLL, keyCallback, instance(), 0)
	if w.keyHook == 0 {
		log.Printf("watching the keyboard: %v", err)
	}
	w.mouseHook, _, err = procSetWindowsHook.Call(mouseLL, mouseCallback, instance(), 0)
	if w.mouseHook == 0 {
		log.Printf("watching the mouse: %v", err)
	}
	const inBackground = 0x100
	w.registerRawInput(inBackground, w.hwnd)
}

func (w *watcher) unhook() {
	if w.mouseHook == 0 && w.keyHook == 0 {
		return
	}
	procUnhook.Call(w.mouseHook)
	procUnhook.Call(w.keyHook)
	w.mouseHook, w.keyHook = 0, 0
	const remove = 1
	w.registerRawInput(remove, 0)
}

// registerRawInput asks to hear about mice a second time. Hooks do not say which
// mouse moved, raw input does.
func (w *watcher) registerRawInput(flags uint32, target uintptr) {
	const genericDesktop, mouse = 1, 2
	r := rawInputRegistration{genericDesktop, mouse, flags, target}
	if ok, _, err := procRegisterRawInput.Call(uintptr(unsafe.Pointer(&r)), 1, unsafe.Sizeof(r)); ok == 0 {
		log.Printf("telling mice apart: %v", err)
	}
}

func rawInputDevice(input uintptr) (uintptr, bool) {
	const headerOnly = 0x10000005
	var h struct {
		kind, size     uint32
		device, wParam uintptr
	}
	size := uint32(unsafe.Sizeof(h))
	r, _, _ := procGetRawInputData.Call(input, headerOnly, uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(h))
	return h.device, int32(r) > 0
}

// trap keeps the pointer in the middle of the main screen, where it can move the
// same distance every way, under a window that makes it invisible.
func (w *watcher) trap() {
	w.trapped = true
	const half = 32
	c := point{metric(0) / 2, metric(1) / 2}
	const topmost, noActivate, show = ^uintptr(0), 0x10, 0x40
	procSetWindowPos.Call(w.hwnd, topmost, uintptr(c.x-half), uintptr(c.y-half), 2*half, 2*half, noActivate|show)
	w.jump(c)
}

// hide makes the pointer invisible where it is, with the same window, but so
// small that any movement leaves it. Then the pointer shows again by itself.
func (w *watcher) hide() {
	if w.mouseHook != 0 {
		return // this PC's own mouse is the one in use
	}
	c := cursor()
	const topmost, noActivate, show = ^uintptr(0), 0x10, 0x40
	procSetWindowPos.Call(w.hwnd, topmost, uintptr(c.x-1), uintptr(c.y-1), 3, 3, noActivate|show)
	w.hidden, w.hiddenAt = true, c
	procSetCursorPos.Call(uintptr(c.x), uintptr(c.y)) // makes Windows look what is under it
}

// trackLeaving asks for one wmMouseLeave. Windows only takes that from a window
// that already has the pointer, so not from hide.
func (w *watcher) trackLeaving() {
	const leave = 2
	track := struct {
		size, flags uint32
		hwnd        uintptr
		hover       uint32
	}{flags: leave, hwnd: w.hwnd}
	track.size = uint32(unsafe.Sizeof(track))
	procTrackMouse.Call(uintptr(unsafe.Pointer(&track)))
}

func (w *watcher) show() {
	if w.hidden {
		w.hidden = false
		const hide = 0
		procShowWindow.Call(w.hwnd, hide)
	}
}

func (w *watcher) jump(to point) {
	w.jumpedFrom, w.jumped = cursor(), true
	procSetCursorPos.Call(uintptr(to.x), uintptr(to.y))
}

func cursor() (p point) {
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

var mouseCallback = syscall.NewCallback(func(code int32, msg uintptr, m *mouseHookInfo) uintptr {
	if code == 0 && watch.mouse(msg, m) {
		return 1
	}
	r, _, _ := procCallNextHook.Call(0, uintptr(code), msg, uintptr(unsafe.Pointer(m)))
	return r
})

var keyCallback = syscall.NewCallback(func(code int32, msg uintptr, k *keyHookInfo) uintptr {
	if code == 0 && watch.key(k) {
		return 1
	}
	r, _, _ := procCallNextHook.Call(0, uintptr(code), msg, uintptr(unsafe.Pointer(k)))
	return r
})

// mouse handles one event and reports whether to keep it from this PC.
func (w *watcher) mouse(msg uintptr, m *mouseHookInfo) bool {
	if m.flags&injectedMouse != 0 && !w.injected.Load() {
		return false
	}
	shared := w.shared(w.device)
	extra := int16(m.data >> 16)
	switch msg {
	case 0x200: // WM_MOUSEMOVE
		from := cursor()
		dx, dy := m.at.x-from.x, m.at.y-from.y
		if w.jumped {
			// This movement may have been measured before the jump.
			w.jumped = false
			ox, oy := m.at.x-w.jumpedFrom.x, m.at.y-w.jumpedFrom.y
			if abs(ox)+abs(oy) < abs(dx)+abs(dy) {
				if !w.trapped {
					return true
				}
				dx, dy = ox, oy
			}
		}
		return w.sw.Move(core.Point{X: float64(from.x), Y: float64(from.y)}, core.Point{X: float64(m.at.x), Y: float64(m.at.y)},
			float64(dx), float64(dy), shared)
	case 0x201, 0x202:
		return w.sw.Button(core.ButtonLeft, msg == 0x201, shared)
	case 0x204, 0x205:
		return w.sw.Button(core.ButtonRight, msg == 0x204, shared)
	case 0x207, 0x208:
		return w.sw.Button(core.ButtonMiddle, msg == 0x207, shared)
	case 0x20B, 0x20C: // the side buttons, 1 and 2
		return w.sw.Button(core.ButtonBack+int(extra)-1, msg == 0x20B, shared)
	case 0x20A:
		return w.sw.Wheel(0, float64(extra), shared)
	case 0x20E:
		return w.sw.Wheel(float64(extra), 0, shared)
	}
	return false
}

const (
	vkPause    = 0x13
	vkLeft     = 0x25
	vkRight    = 0x27
	vkNumLock  = 0x90
	vkRShift   = 0xA1
	vkLeftWin  = 0x5B
	vkRightWin = 0x5C
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLeftAlt  = 0xA4
	vkRightAlt = 0xA5
)

// key handles one event and reports whether to keep it from this PC.
func (w *watcher) key(k *keyHookInfo) bool {
	if k.flags&injectedKey != 0 && !w.injected.Load() {
		return false
	}
	if k.scan == 0 || k.scan > 0xFF {
		return w.sw.Away() // such as the Ctrl that Windows makes up for AltGr
	}
	down := k.flags&releasedKey == 0
	switch k.vk {
	case vkLControl, vkRControl, vkLeftAlt, vkRightAlt, vkLeftWin, vkRightWin:
		w.held[k.vk] = down
	case vkLeft, vkRight:
		if down && w.shortcut() {
			post(w.hwnd, msgMask, 0, 0)
			to := core.ToMac
			if k.vk == vkRight {
				to = core.ToPC
			}
			return w.sw.Switch(to)
		}
	}
	return w.sw.Key(scanCode(k), down, true)
}

func (w *watcher) shortcut() bool {
	return (w.held[vkLControl] || w.held[vkRControl]) && (w.held[vkLeftAlt] || w.held[vkRightAlt]) &&
		(w.held[vkLeftWin] || w.held[vkRightWin])
}

// scanCode returns the code the key has in documentation, and in SendInput. For
// a few keys hooks report something else.
func scanCode(k *keyHookInfo) int {
	switch k.vk {
	case vkRShift:
		return 0x36
	case vkNumLock:
		return 0x45
	case vkPause:
		return 0xE11D
	}
	if k.flags&extendedKey != 0 {
		return 0xE000 | int(k.scan)
	}
	return int(k.scan)
}

// onDesktopSwitch runs when the lock screen or a permission prompt appears or
// goes. Hooks see nothing there, so what was held may have been let go.
func onDesktopSwitch(_, _, _, _, _, _, _ uintptr) uintptr {
	w := &watch
	if w.mouseHook != 0 {
		w.sw.Reset()
		w.unhook()
		w.hook()
	}
	return 0
}

func abs(v int32) int32 { return int32(math.Abs(float64(v))) }

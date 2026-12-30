package main

import (
	"log"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassEx  = user32.NewProc("RegisterClassExW")
	procCreateWindowEx   = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procGetMessage       = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessage  = user32.NewProc("DispatchMessageW")
	procPostMessage      = user32.NewProc("PostMessageW")
	procSendMessage      = user32.NewProc("SendMessageW")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procMessageBox       = user32.NewProc("MessageBoxW")
	procGetModuleHandle  = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmNull       = 0x0000
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmSize       = 0x0005
	wmSetFocus   = 0x0007
	wmClose      = 0x0010
	wmEndSession = 0x0016
	wmSettings   = 0x001A
	wmSetCursor  = 0x0020
	wmMinMax     = 0x0024
	wmDisplay    = 0x007E
	wmInput      = 0x00FF
	wmTimer      = 0x0113
	wmMouseMove  = 0x0200
	wmLeftDown   = 0x0201
	wmRightDown  = 0x0204
	wmMiddleDown = 0x0207
	wmWheel      = 0x020A
	wmDevices    = 0x0219
	wmMouseLeave = 0x02A3
	wmDPI        = 0x02E0
	wmColors     = 0x0320
	wmUser       = 0x0400
	wmApp        = 0x8000
)

type point struct{ x, y int32 }

type windowClass struct {
	size, style                        uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}

type message struct {
	hwnd   uintptr
	msg    uint32
	wParam uintptr
	lParam uintptr
	time   uint32
	at     point
}

// wide converts text for Windows. Text with a NUL inside is cut there.
func wide(s string) *uint16 {
	u := syscall.StringToUTF16(cutNUL(s))
	return &u[0]
}

func cutNUL(s string) string {
	for i := range len(s) {
		if s[i] == 0 {
			return s[:i]
		}
	}
	return s
}

func instance() uintptr {
	h, _, _ := procGetModuleHandle.Call(0)
	return h
}

// newWindow makes an invisible window that proc gets the messages of. Messages
// arrive on the calling thread, which must then run runMessages.
func newWindow(class string, proc uintptr, exStyle, style uintptr) (uintptr, error) {
	wc := windowClass{proc: proc, instance: instance(), name: wide(class)}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return 0, err
	}
	h, _, err := procCreateWindowEx.Call(exStyle, uintptr(unsafe.Pointer(wide(class))),
		uintptr(unsafe.Pointer(wide("Seam"))), style, 0, 0, 0, 0, 0, 0, instance(), 0)
	if h == 0 {
		return 0, err
	}
	return h, nil
}

// runMessages returns when the thread is asked to quit.
func runMessages() {
	var m message
	for {
		r, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			if int32(r) < 0 {
				log.Printf("GetMessage: %v", err)
			}
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func post(hwnd, msg, wParam, lParam uintptr) { procPostMessage.Call(hwnd, msg, wParam, lParam) }

func passOn(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	r, _, _ := procDefWindowProc.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func metric(i uintptr) int32 {
	r, _, _ := procGetSystemMetrics.Call(i)
	return int32(r)
}

func messageBox(text string, flags uintptr) uintptr {
	const setForeground, topmost = 0x10000, 0x40000
	r, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("Seam"))),
		flags|setForeground|topmost)
	return r
}

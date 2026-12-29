package main

import (
	"encoding/binary"
	"errors"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"seam/internal/clip"
	"seam/internal/link"
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procGlobalAlloc     = kernel32.NewProc("GlobalAlloc")
	procGlobalFree      = kernel32.NewProc("GlobalFree")
	procGlobalLock      = kernel32.NewProc("GlobalLock")
	procGlobalUnlock    = kernel32.NewProc("GlobalUnlock")
	procGlobalSize      = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory   = kernel32.NewProc("RtlMoveMemory")
	procOpenClipboard   = user32.NewProc("OpenClipboard")
	procCloseClipboard  = user32.NewProc("CloseClipboard")
	procEmptyClipboard  = user32.NewProc("EmptyClipboard")
	procGetClipData     = user32.NewProc("GetClipboardData")
	procSetClipData     = user32.NewProc("SetClipboardData")
	procHasFormat       = user32.NewProc("IsClipboardFormatAvailable")
	procClipSequence    = user32.NewProc("GetClipboardSequenceNumber")
	procRegisterFormat  = user32.NewProc("RegisterClipboardFormatW")
	procCreateWindowEx  = user32.NewProc("CreateWindowExW")
	procDestroyWindow   = user32.NewProc("DestroyWindow")
	errClipboardBusy    = errors.New("another program is using the clipboard")
	errClipboardRefused = errors.New("Windows refused the data")
)

const (
	formatDIB   = 8
	formatText  = 13 // CF_UNICODETEXT
	formatFiles = 15 // CF_HDROP
)

type clipboard struct{ png, exclude, history uintptr }

func newClipboard() *clipboard {
	return &clipboard{
		png: registerFormat("PNG"),
		// How password managers ask not to be recorded or synced.
		exclude: registerFormat("ExcludeClipboardContentFromMonitorProcessing"),
		history: registerFormat("CanIncludeInClipboardHistory"),
	}
}

func registerFormat(name string) uintptr {
	p, _ := syscall.UTF16PtrFromString(name)
	r, _, _ := procRegisterFormat.Call(uintptr(unsafe.Pointer(p)))
	return r
}

func (*clipboard) Count() int64 {
	r, _, _ := procClipSequence.Call()
	return int64(uint32(r))
}

// open must be paired with procCloseClipboard on the same OS thread.
func open(owner uintptr) bool {
	for range 5 {
		if r, _, _ := procOpenClipboard.Call(owner); r != 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func has(format uintptr) bool {
	r, _, _ := procHasFormat.Call(format)
	return format != 0 && r != 0
}

func (cb *clipboard) Read() (link.Clip, bool, error) {
	format, b, err := cb.fetch()
	if err != nil || b == nil {
		return link.Clip{}, false, err
	}
	c := link.Clip{Kind: link.ClipPNG}
	switch format {
	case formatText:
		c = link.Clip{Kind: link.ClipText, Data: clip.DecodeUTF16(b)}
	case formatDIB:
		c.Data, err = clip.DIBToPNG(b)
	default:
		c.Data, err = clip.TrimPNG(b)
	}
	// An image we cannot convert will not improve by trying again.
	return c, err == nil, nil
}

// fetch copies the raw data out, so that converting it, which can take a while
// for a big image, does not keep other programs off the clipboard.
func (cb *clipboard) fetch() (format uintptr, b []byte, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !open(0) {
		return 0, nil, errClipboardBusy
	}
	defer procCloseClipboard.Call()
	if has(formatFiles) || has(cb.exclude) {
		return 0, nil, nil
	}
	if has(cb.history) {
		if v := globalBytes(cb.history); len(v) >= 4 && binary.LittleEndian.Uint32(v) == 0 {
			return 0, nil, nil
		}
	}
	for _, f := range []uintptr{formatText, cb.png, formatDIB} {
		if has(f) {
			return f, globalBytes(f), nil
		}
	}
	return 0, nil, nil
}

func globalBytes(format uintptr) []byte {
	h, _, _ := procGetClipData.Call(format)
	if h == 0 {
		return nil
	}
	size, _, _ := procGlobalSize.Call(h)
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 || size == 0 {
		return nil
	}
	defer procGlobalUnlock.Call(h)
	b := make([]byte, size)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&b[0])), p, size)
	return b
}

func (cb *clipboard) Write(c link.Clip) error {
	formats := map[uintptr][]byte{}
	switch c.Kind {
	case link.ClipText:
		formats[formatText] = clip.EncodeUTF16(c.Data)
	case link.ClipPNG:
		dib, err := clip.PNGToDIB(c.Data)
		if err != nil {
			return err
		}
		formats[cb.png], formats[formatDIB] = c.Data, dib
	default:
		return nil
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// SetClipboardData needs an owner window. It only has to exist while
	// writing; destroying it right away means it never has to answer messages.
	class, _ := syscall.UTF16PtrFromString("STATIC")
	const messageOnly = ^uintptr(2) // HWND_MESSAGE, -3
	owner, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, messageOnly, 0, 0, 0)
	if owner == 0 {
		return err
	}
	defer procDestroyWindow.Call(owner)
	if !open(owner) {
		return errClipboardBusy
	}
	defer procCloseClipboard.Call()
	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		return err
	}
	for f, b := range formats {
		if !setGlobal(f, b) {
			return errClipboardRefused
		}
	}
	return nil
}

func setGlobal(format uintptr, b []byte) bool {
	const moveable = 0x0002
	h, _, _ := procGlobalAlloc.Call(moveable, uintptr(len(b)))
	if h == 0 {
		return false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return false
	}
	procRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	procGlobalUnlock.Call(h)
	if r, _, _ := procSetClipData.Call(format, h); r == 0 {
		procGlobalFree.Call(h) // on success Windows owns it
		return false
	}
	return true
}

package main

import (
	"encoding/binary"
	"log"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	comctl32          = syscall.NewLazyDLL("comctl32.dll") // version 6, because of the manifest
	procTaskDialog    = comctl32.NewProc("TaskDialogIndirect")
	procSetForeground = user32.NewProc("SetForegroundWindow")
)

const (
	idCancel  = 2
	idClose   = 8
	idConnect = 100

	taskDialogNavigate = wmUser + 101
	taskDialogClick    = wmUser + 102
	taskDialogMarquee  = wmUser + 107
)

// question asks whether the Mac shows the same number, and after a yes keeps
// showing the number until the Mac has answered too.
type question struct {
	name, number string
	answer       func(yes bool)

	pages runtime.Pinner
	next  *byte // the page after a yes

	mu     sync.Mutex
	hwnd   uintptr
	closed bool
}

var (
	oneAtATime sync.Mutex
	asked      *question // what the callback belongs to
)

// show returns when the question is gone.
func (q *question) show() {
	oneAtATime.Lock()
	defer oneAtATime.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	asked = q
	defer q.pages.Unpin()

	first := q.page("Does "+q.name+" show "+q.number+"?",
		"If the numbers match, choose Connect here and Allow on the Mac.", 0,
		button{idConnect, "Connect"}, button{idCancel, "Don’t Connect"})
	const marquee, closeButton = 0x400, 0x20
	q.next = q.page("Now choose Allow on "+q.name, "It should show "+q.number+" too.", marquee|closeButton<<32)
	if r, _, _ := procTaskDialog.Call(uintptr(unsafe.Pointer(first)), 0, 0, 0); r != 0 {
		log.Printf("showing the question: %#x", r)
		const yesNo, yes = 0x4, 6
		q.answer(messageBox("Does "+q.name+" show "+q.number+"?", yesNo) == yes)
	}
}

// close takes the question away, for when it has been settled.
func (q *question) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	if q.hwnd != 0 {
		q.dismiss()
	}
}

func (q *question) dismiss() {
	post(q.hwnd, taskDialogClick, idCancel, 0)
	post(q.hwnd, taskDialogClick, idClose, 0)
}

type button struct {
	id   uint32
	text string
}

// page lays out a TASKDIALOGCONFIG. Windows wants it packed, which Go structs
// cannot be. options has flags in its lower and common buttons in its upper half.
func (q *question) page(title, text string, options uint64, buttons ...button) *byte {
	pin := func(s string) uint64 {
		p := wide(s)
		q.pages.Pin(p)
		return uint64(uintptr(unsafe.Pointer(p)))
	}
	le := binary.LittleEndian
	var list []byte
	for _, b := range buttons {
		list = le.AppendUint32(list, b.id)
		list = le.AppendUint64(list, pin(b.text))
	}
	const useIcon, canCancel, wide160 = 0x2, 0x8, 160
	c := make([]byte, wide160)
	le.PutUint32(c[0:], wide160)
	le.PutUint64(c[12:], uint64(instance()))
	le.PutUint32(c[20:], useIcon|canCancel|uint32(options))
	le.PutUint32(c[24:], uint32(options>>32))
	le.PutUint64(c[28:], pin("Seam"))
	le.PutUint64(c[36:], uint64(theTray.icon.large))
	le.PutUint64(c[44:], pin(title))
	le.PutUint64(c[52:], pin(text))
	if len(list) > 0 {
		q.pages.Pin(&list[0])
		le.PutUint32(c[60:], uint32(len(buttons)))
		le.PutUint64(c[64:], uint64(uintptr(unsafe.Pointer(&list[0]))))
		le.PutUint32(c[72:], idCancel) // a stray Enter must not say yes
	}
	le.PutUint64(c[140:], uint64(taskDialogCallback))
	q.pages.Pin(&c[0])
	return &c[0]
}

var taskDialogCallback = syscall.NewCallback(func(hwnd uintptr, event uint32, wParam, _, _ uintptr) uintptr {
	const created, navigated, clicked = 0, 1, 2
	q := asked
	switch event {
	case created:
		q.mu.Lock()
		defer q.mu.Unlock()
		q.hwnd = hwnd
		const topmost, noSizeNoMove = ^uintptr(0), 0x3
		procSetWindowPos.Call(hwnd, topmost, 0, 0, 0, 0, noSizeNoMove)
		procSetForeground.Call(hwnd)
		if q.closed {
			q.dismiss()
		}
	case navigated:
		procSendMessage.Call(hwnd, taskDialogMarquee, 1, 0)
	case clicked:
		switch wParam {
		case idConnect:
			q.answer(true)
			procSendMessage.Call(hwnd, taskDialogNavigate, 0, uintptr(unsafe.Pointer(q.next)))
			return 1 // keep it open
		case idCancel:
			q.answer(false) // ignored if it has been answered
		}
	}
	return 0
})

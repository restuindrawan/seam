package main

import (
	"log"
	"sync"
	"sync/atomic"
	"unsafe"
)

var (
	procSendInput        = user32.NewProc("SendInput")
	procSystemParameters = user32.NewProc("SystemParametersInfoW")
	procGetKeyState      = user32.NewProc("GetKeyState")
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseMove        = 0x0001
	mouseLeftDown    = 0x0002
	mouseLeftUp      = 0x0004
	mouseRightDown   = 0x0008
	mouseRightUp     = 0x0010
	mouseMiddleDown  = 0x0020
	mouseMiddleUp    = 0x0040
	mouseXDown       = 0x0080
	mouseXUp         = 0x0100
	mouseWheel       = 0x0800
	mouseHWheel      = 0x1000
	mouseVirtualDesk = 0x4000
	mouseAbsolute    = 0x8000

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyScanCode = 0x0008
)

type mouseInput struct {
	dx, dy            int32
	data, flags, time uint32
	extra             uintptr
}

type keybdInput struct {
	vk, scan    uint16
	flags, time uint32
	extra       uintptr
}

// input mirrors INPUT, a tagged union whose largest member is the mouse.
type input struct {
	kind uint32
	mi   mouseInput
}

// SendInput rejects any other size, so a wrong layout must not compile.
var _ [40]byte = [unsafe.Sizeof(input{})]byte{}

type mouseKeys struct {
	size, flags                    uint32
	maxSpeed, timeToMax, ctrlSpeed uint32
	reserved1, reserved2           uint32
}

const (
	spiGetMouseKeys = 0x36
	spiSetMouseKeys = 0x37

	mouseKeysOn             = 0x01
	mouseKeysAvailable      = 0x02
	mouseKeysReplaceNumbers = 0x80
)

// injector performs what the Mac's keyboard and mouse do.
type injector struct {
	mu             sync.Mutex
	savedMouseKeys *mouseKeys
}

var refused atomic.Bool // the last input, to say so only once

func send(in *input) {
	err := in.perform()
	if blocked := err != nil && !theHelper.repeat(in); refused.Swap(blocked) != blocked && blocked {
		log.Printf("Windows is refusing input (%v). This happens on the lock screen and in permission prompts.", err)
	}
}

func (in *input) perform() error {
	if n, _, err := procSendInput.Call(1, uintptr(unsafe.Pointer(in)), unsafe.Sizeof(*in)); n == 0 {
		return err
	}
	return nil
}

func sendKey(k keybdInput) {
	in := input{kind: inputKeyboard}
	*(*keybdInput)(unsafe.Pointer(&in.mi)) = k
	send(&in)
}

func sendMouse(flags, data uint32, x, y int32) {
	send(&input{kind: inputMouse, mi: mouseInput{dx: x, dy: y, data: data, flags: flags}})
}

func (*injector) Move(x, y int32) {
	sendMouse(mouseMove|mouseAbsolute|mouseVirtualDesk, 0, x, y)
}

func (*injector) Button(b int32, down bool) {
	table := [...]struct{ down, up, data uint32 }{
		{mouseLeftDown, mouseLeftUp, 0},
		{mouseRightDown, mouseRightUp, 0},
		{mouseMiddleDown, mouseMiddleUp, 0},
		{mouseXDown, mouseXUp, 1},
		{mouseXDown, mouseXUp, 2},
	}
	if b < 0 || int(b) >= len(table) {
		return
	}
	e := table[b]
	if metric(23) != 0 { // left-handed setting: Windows swaps injected buttons too
		if b == 0 {
			e = table[1]
		} else if b == 1 {
			e = table[0]
		}
	}
	if down {
		sendMouse(e.down, e.data, 0, 0)
	} else {
		sendMouse(e.up, e.data, 0, 0)
	}
}

func (*injector) Wheel(dx, dy int32) {
	if dy != 0 {
		sendMouse(mouseWheel, uint32(dy), 0, 0)
	}
	if dx != 0 {
		sendMouse(mouseHWheel, uint32(dx), 0, 0)
	}
}

func (*injector) Key(scan int32, down bool) {
	k := keybdInput{scan: uint16(scan & 0xFF), flags: keyScanCode}
	if scan&0xFF00 == 0xE000 {
		k.flags |= keyExtended
	}
	if !down {
		k.flags |= keyUp
	}
	sendKey(k)
}

// Enter makes sure the pointer is visible. Windows hides it on a PC with no
// mouse plugged in unless the Mouse Keys accessibility setting is on.
func (j *injector) Enter() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if metric(19) != 0 || j.savedMouseKeys != nil {
		return
	}
	var mk mouseKeys
	mk.size = uint32(unsafe.Sizeof(mk))
	if r, _, _ := procSystemParameters.Call(spiGetMouseKeys, uintptr(mk.size), uintptr(unsafe.Pointer(&mk)), 0); r == 0 {
		return
	}
	saved := mk
	j.savedMouseKeys = &saved
	mk.flags = mouseKeysAvailable | mouseKeysOn
	// Take the keypad only in the Num Lock state it is not being used in.
	if numLock, _, _ := procGetKeyState.Call(0x90); numLock&1 == 0 {
		mk.flags |= mouseKeysReplaceNumbers
	}
	if mk.maxSpeed == 0 {
		mk.maxSpeed, mk.timeToMax = 40, 3000
	}
	procSystemParameters.Call(spiSetMouseKeys, uintptr(mk.size), uintptr(unsafe.Pointer(&mk)), 0)
}

// Restore puts the Mouse Keys setting back.
func (j *injector) Restore() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if mk := j.savedMouseKeys; mk != nil {
		procSystemParameters.Call(spiSetMouseKeys, uintptr(mk.size), uintptr(unsafe.Pointer(mk)), 0)
		j.savedMouseKeys = nil
	}
}

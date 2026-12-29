package core

import "fmt"

// Mac virtual key codes that need special handling.
const (
	keyRightCmd   = 54
	keyLeftCmd    = 55
	keyLeftShift  = 56
	keyCapsLock   = 57
	keyLeftOpt    = 58
	keyLeftCtrl   = 59
	keyRightShift = 60
	keyRightOpt   = 61
	keyRightCtrl  = 62
	keyArrowLeft  = 123
	keyArrowRight = 124
)

// Event flag bits, from IOLLEvent.h and CGEventTypes.h.
const (
	flagControl = 1 << 18
	flagOption  = 1 << 19
	flagCommand = 1 << 20
	hotkeyFlags = flagControl | flagOption | flagCommand
)

// modifierBit is the flag that says whether one particular modifier key is
// down. macOS reports modifiers as "flags changed", not as key down and up.
var modifierBit = map[int]uint64{
	keyLeftCtrl: 0x1, keyLeftShift: 0x2, keyRightShift: 0x4, keyLeftCmd: 0x8,
	keyRightCmd: 0x10, keyLeftOpt: 0x20, keyRightOpt: 0x40, keyRightCtrl: 0x2000,
}

// MacModifier reads a "flags changed" event. known is false for fn and globe.
func MacModifier(code int, flags uint64) (down, known bool) {
	bit, known := modifierBit[code]
	return flags&bit != 0, known
}

// MacModifierFlag returns the flags macOS sets while a modifier key is held.
func MacModifierFlag(code int) uint64 {
	bit := modifierBit[code]
	switch code {
	case keyLeftShift, keyRightShift:
		return bit | 1<<17
	case keyLeftCtrl, keyRightCtrl:
		return bit | flagControl
	case keyLeftOpt, keyRightOpt:
		return bit | flagOption
	case keyLeftCmd, keyRightCmd:
		return bit | flagCommand
	}
	return 0
}

// IsCapsLock reports whether a Mac key code is Caps Lock.
func IsCapsLock(code int) bool { return code == keyCapsLock }

// Direction is a switch asked for with the keyboard: ⌃⌥⌘ and an arrow on a Mac,
// Ctrl+Alt+Win and an arrow on a PC.
type Direction int

const (
	Nowhere Direction = iota
	ToMac
	ToPC
)

// MacDirection recognises the shortcut on a Mac keyboard.
func MacDirection(code int, flags uint64) Direction {
	if flags&hotkeyFlags != hotkeyFlags {
		return Nowhere
	}
	switch code {
	case keyArrowLeft:
		return ToMac
	case keyArrowRight:
		return ToPC
	}
	return Nowhere
}

// scanCodes maps Mac virtual key codes to PC set 1 scan codes. Both describe a
// physical key, so the keyboard layout chosen in Windows decides the character.
var scanCodes = map[int]int32{
	// Letters
	0: 0x1E, 11: 0x30, 8: 0x2E, 2: 0x20, 14: 0x12, 3: 0x21, 5: 0x22, 4: 0x23,
	34: 0x17, 38: 0x24, 40: 0x25, 37: 0x26, 46: 0x32, 45: 0x31, 31: 0x18,
	35: 0x19, 12: 0x10, 15: 0x13, 1: 0x1F, 17: 0x14, 32: 0x16, 9: 0x2F,
	13: 0x11, 7: 0x2D, 16: 0x15, 6: 0x2C,
	// Digits 1..0
	18: 0x02, 19: 0x03, 20: 0x04, 21: 0x05, 23: 0x06, 22: 0x07, 26: 0x08,
	28: 0x09, 25: 0x0A, 29: 0x0B,
	// Punctuation: - = [ ] \ ; ' ` , . / and the extra key on ISO keyboards
	27: 0x0C, 24: 0x0D, 33: 0x1A, 30: 0x1B, 42: 0x2B, 41: 0x27, 39: 0x28,
	50: 0x29, 43: 0x33, 47: 0x34, 44: 0x35, 10: 0x56,
	// Return, Tab, Space, Backspace, Escape
	36: 0x1C, 48: 0x0F, 49: 0x39, 51: 0x0E, 53: 0x01,
	// F1..F12
	122: 0x3B, 120: 0x3C, 99: 0x3D, 118: 0x3E, 96: 0x3F, 97: 0x40, 98: 0x41,
	100: 0x42, 101: 0x43, 109: 0x44, 103: 0x57, 111: 0x58,
	// F13 → Print Screen, F14 → Scroll Lock (same places on a PC keyboard)
	105: 0xE037, 107: 0x46,
	// Help → Insert, Delete, Home, End, Page Up, Page Down
	114: 0xE052, 117: 0xE053, 115: 0xE047, 119: 0xE04F, 116: 0xE049, 121: 0xE051,
	// Arrows: left, right, down, up
	keyArrowLeft: 0xE04B, keyArrowRight: 0xE04D, 125: 0xE050, 126: 0xE048,
	// Keypad 0..9 . * + - / Enter, Clear → Num Lock
	82: 0x52, 83: 0x4F, 84: 0x50, 85: 0x51, 86: 0x4B, 87: 0x4C, 88: 0x4D,
	89: 0x47, 91: 0x48, 92: 0x49, 65: 0x53, 67: 0x37, 69: 0x4E, 78: 0x4A,
	75: 0xE035, 76: 0xE01C, 71: 0x45,
	// Shift and Caps Lock; the other modifiers are configurable
	keyLeftShift: 0x2A, keyRightShift: 0x36, keyCapsLock: 0x3A,
}

// Left and right scan codes per PC modifier.
var pcModifier = map[string][2]int32{
	"ctrl": {0x1D, 0xE01D},
	"alt":  {0x38, 0xE038},
	"win":  {0xE05B, 0xE05C},
}

// Keymap translates between Mac key codes and PC scan codes. Scan codes are
// what travels between the computers, so only the Mac needs one.
type Keymap struct {
	toPC  map[int]int32
	toMac map[int32]int
}

// NewKeymap takes the PC modifier that each Mac modifier matches.
func NewKeymap(command, option, control string) (Keymap, error) {
	k := Keymap{toPC: map[int]int32{}, toMac: map[int32]int{}}
	add := func(mac int, pc int32) {
		k.toPC[mac] = pc
		if _, taken := k.toMac[pc]; !taken {
			k.toMac[pc] = mac
		}
	}
	for mac, pc := range scanCodes {
		add(mac, pc)
	}
	for _, e := range []struct {
		name, to    string
		left, right int
	}{
		{"Command", command, keyLeftCmd, keyRightCmd},
		{"Option", option, keyLeftOpt, keyRightOpt},
		{"Control", control, keyLeftCtrl, keyRightCtrl},
	} {
		pc, ok := pcModifier[e.to]
		if !ok {
			return Keymap{}, fmt.Errorf("%s cannot be %q; use ctrl, alt or win", e.name, e.to)
		}
		add(e.left, pc[0])
		add(e.right, pc[1])
	}
	// If two Mac keys share a PC key, another PC key is left over. Give it its
	// usual Mac counterpart rather than nothing.
	for pc, mac := range map[string][2]int{
		"ctrl": {keyLeftCtrl, keyRightCtrl}, "alt": {keyLeftOpt, keyRightOpt}, "win": {keyLeftCmd, keyRightCmd},
	} {
		for i, scan := range pcModifier[pc] {
			if _, ok := k.toMac[scan]; !ok {
				k.toMac[scan] = mac[i]
			}
		}
	}
	return k, nil
}

func (k Keymap) ToPC(mac int) (int32, bool) { pc, ok := k.toPC[mac]; return pc, ok }
func (k Keymap) ToMac(pc int32) (int, bool) { mac, ok := k.toMac[pc]; return mac, ok }

// Package link finds, pairs and connects the Mac and the PC.
package link

import "encoding/binary"

// Version is bumped whenever the meaning of a message changes.
const Version = 3

type Type byte

const (
	Hello  Type = iota + 1 // A = protocol version
	Ping                   // keep-alive
	Set                    // A = Setting, B = value; the Mac decides, the PC may ask
	Screen                 // A, B = desktop width, height

	// From the computer whose keyboard and mouse are used to the other one.
	Enter  // pointer arrived
	Leave  // pointer left; release everything held
	Move   // A, B = position, 0..65535 across the desktop
	Button // A = button (see core.Button*), B = 1 down, 0 up
	Wheel  // A, B = horizontal, vertical; 120 = one notch
	Key    // A = PC scan code (0xE0xx = extended), B = 1 down, 0 up

	clipStart // A = ClipKind, B = total bytes; replaces an unfinished one
	clipChunk // A = bytes in the data frame that follows

	pairInfo // A = bytes in the data frame that follows
	pairYes
	pairNo
)

// Msg is every message on the wire. A fixed size keeps framing trivial and
// stops packet lengths from revealing what kind of input is being sent. Only
// clipboard contents and names travel differently, as data frames after a
// clipChunk or pairInfo.
type Msg struct {
	Type Type
	A, B int32
}

const msgSize = 9

type Setting int32

const (
	SetHost         Setting = iota + 1 // 0 = the Mac's keyboard and mouse, 1 = the PC's
	SetPointerSpeed                    // percent
	SetScrollSpeed                     // percent
	SetClipboard                       // 1 = shared
)

type ClipKind int32

const (
	ClipText ClipKind = iota + 1 // UTF-8 with \n line endings
	ClipPNG
)

// MaxClip is the largest clipboard content that is shared, in bytes.
const MaxClip = 32 << 20

// Clip is something that was copied.
type Clip struct {
	Kind ClipKind
	Data []byte
}

func (m Msg) encode() []byte {
	b := make([]byte, msgSize)
	b[0] = byte(m.Type)
	binary.BigEndian.PutUint32(b[1:], uint32(m.A))
	binary.BigEndian.PutUint32(b[5:], uint32(m.B))
	return b
}

func decode(b []byte) Msg {
	return Msg{
		Type: Type(b[0]),
		A:    int32(binary.BigEndian.Uint32(b[1:])),
		B:    int32(binary.BigEndian.Uint32(b[5:])),
	}
}

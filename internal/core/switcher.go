// Package core decides which computer has the pointer and what each input
// event becomes. It knows nothing about macOS or Windows APIs.
//
// Layout: the Mac is on the left and the PC on the right, so pushing past the
// Mac's right edge enters the PC and pushing past the PC's left edge returns.
package core

import (
	"math"
	"sync"

	"seam/internal/link"
)

const (
	ButtonLeft = iota
	ButtonRight
	ButtonMiddle
	ButtonBack
	ButtonForward
)

type Point struct{ X, Y float64 }

type Rect struct{ X, Y, W, H float64 }

func (r Rect) contains(p Point) bool {
	return p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H
}

// Host controls the Mac's own pointer.
type Host interface {
	Capture()         // freeze and hide it
	Release(at Point) // move it here, show it and let it go
}

type Options struct {
	PointerSpeed, ScrollSpeed float64
	Command, Option, Control  string
}

// Switcher is safe for concurrent use. Input methods report whether the Mac
// should drop the event because it belongs to the PC.
type Switcher struct {
	host   Host
	opt    Options
	keymap map[int]int32

	mu       sync.Mutex
	displays []Rect
	send     func(link.Msg) // nil while no PC is connected
	pcW, pcH float64

	onPC bool
	pos  Point // pointer on the PC, in PC pixels
	exit Rect  // the Mac display the pointer left from

	macButtons, pcButtons map[int]bool
	// Keys are released where they were pressed, even if the pointer has
	// crossed since; otherwise one side is left with a stuck key.
	macKeys, pcKeys map[int]bool

	wheelX, wheelY float64 // fractions not sent yet
}

func New(host Host, opt Options) (*Switcher, error) {
	km, err := buildKeymap(opt.Command, opt.Option, opt.Control)
	if err != nil {
		return nil, err
	}
	return &Switcher{
		host: host, opt: opt, keymap: km,
		macButtons: map[int]bool{}, pcButtons: map[int]bool{},
		macKeys: map[int]bool{}, pcKeys: map[int]bool{},
	}, nil
}

func (s *Switcher) SetDisplays(d []Rect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.displays = d
}

// Attach connects a PC. It becomes reachable once its screen size is known.
func (s *Switcher) Attach(send func(link.Msg)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave()
	s.send, s.pcW, s.pcH = send, 0, 0
}

// Detach drops the PC and brings the pointer home if it was over there.
func (s *Switcher) Detach() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave()
	s.send = nil
}

func (s *Switcher) SetPCScreen(w, h int32) {
	if w < 1 || h < 1 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pcW, s.pcH = float64(w), float64(h)
	s.pos = s.clamp(s.pos)
}

// State reports whether a PC is connected and whether it has the pointer.
func (s *Switcher) State() (connected, onPC bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready(), s.onPC
}

func (s *Switcher) ready() bool { return s.send != nil && s.pcW > 0 }

// Move handles pointer motion: at is where the Mac has the pointer, dx and dy
// how far the mouse moved.
func (s *Switcher) Move(at Point, dx, dy float64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.onPC {
		if dx <= 0 || !s.ready() || len(s.macButtons) > 0 {
			return false
		}
		d, ok := s.atRightEdge(at)
		if ok {
			s.enter(d, at.Y)
		}
		return ok
	}
	next := Point{s.pos.X + dx*s.opt.PointerSpeed, s.pos.Y + dy*s.opt.PointerSpeed}
	if next.X < 0 && len(s.pcButtons) == 0 {
		s.leave()
		return true
	}
	s.pos = s.clamp(next)
	s.sendPos()
	return true
}

func (s *Switcher) atRightEdge(p Point) (Rect, bool) {
	for _, d := range s.displays {
		if !d.contains(p) || p.X < d.X+d.W-1 {
			continue
		}
		for _, o := range s.displays {
			if o.contains(Point{d.X + d.W + 1, p.Y}) {
				return Rect{}, false // another Mac display continues here
			}
		}
		return d, true
	}
	return Rect{}, false
}

func (s *Switcher) enter(from Rect, y float64) {
	s.onPC, s.exit = true, from
	s.wheelX, s.wheelY = 0, 0
	s.pos = s.clamp(Point{0, (y - from.Y) / from.H * s.pcH})
	s.host.Capture()
	s.send(link.Msg{Type: link.Enter})
	s.sendPos()
}

func (s *Switcher) leave() {
	if !s.onPC {
		return
	}
	s.onPC = false
	clear(s.pcButtons)
	s.send(link.Msg{Type: link.Leave})
	s.host.Release(Point{s.exit.X + s.exit.W - 2, s.exit.Y + s.pos.Y/s.pcH*s.exit.H})
}

func (s *Switcher) clamp(p Point) Point {
	return Point{max(0, min(p.X, s.pcW-1)), max(0, min(p.Y, s.pcH-1))}
}

// sendPos aims at the middle of the pixel so that rounding in Windows, which
// takes positions as fractions of 65536, lands on exactly that pixel.
func (s *Switcher) sendPos() {
	f := func(v, size float64) int32 { return int32((math.Floor(v) + 0.5) * 65536 / size) }
	s.send(link.Msg{Type: link.Move, A: f(s.pos.X, s.pcW), B: f(s.pos.Y, s.pcH)})
}

func (s *Switcher) Button(b int, down bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.onPC || (!down && s.macButtons[b]) {
		set(s.macButtons, b, down)
		return false
	}
	if b > ButtonForward {
		return true
	}
	if down || s.pcButtons[b] {
		s.send(link.Msg{Type: link.Button, A: int32(b), B: flag(down)})
	}
	set(s.pcButtons, b, down)
	return true
}

// Wheel takes Mac scroll distances: pixels from a trackpad or Magic Mouse,
// lines from a wheel with notches.
func (s *Switcher) Wheel(dx, dy float64, pixels bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.onPC {
		return false
	}
	// One Windows notch is 120 units, 3 lines, and about 100 pixels in browsers.
	unit := 40.0
	if pixels {
		unit = 1.2
	}
	s.wheelX -= dx * unit * s.opt.ScrollSpeed // Windows counts rightwards
	s.wheelY += dy * unit * s.opt.ScrollSpeed
	x, y := math.Trunc(s.wheelX), math.Trunc(s.wheelY)
	s.wheelX -= x
	s.wheelY -= y
	if x != 0 || y != 0 {
		s.send(link.Msg{Type: link.Wheel, A: int32(x), B: int32(y)})
	}
	return true
}

// Key handles ordinary keys, including the repeats of a key held down.
func (s *Switcher) Key(code int, down bool, flags uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	// ⌃⌥⌘→ and ⌃⌥⌘← switch without touching the edge.
	if down && flags&hotkeyFlags == hotkeyFlags && (code == keyArrowLeft || code == keyArrowRight) {
		if code == keyArrowLeft {
			s.leave()
		} else if !s.onPC && s.ready() && len(s.displays) > 0 {
			d := s.displays[0]
			s.enter(d, d.Y+d.H/2)
		}
		return true
	}

	if !s.onPC {
		if s.pcKeys[code] { // pressed on the PC, still held after returning
			set(s.pcKeys, code, down)
			return true
		}
		set(s.macKeys, code, down)
		return false
	}
	if s.macKeys[code] { // pressed on the Mac: let go there, but stop repeating
		set(s.macKeys, code, down)
		return down
	}
	s.pcKey(code, down)
	return true
}

// Modifier handles Shift, Control, Option, Command and Caps Lock changes.
func (s *Switcher) Modifier(code int, flags uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if code == keyCapsLock { // macOS reports one change per press
		if s.onPC {
			s.pcKey(code, true)
			s.pcKey(code, false)
		}
		return s.onPC
	}
	bit, known := modifierBit[code]
	if !known {
		return false // fn / globe
	}
	down := flags&bit != 0
	if !s.onPC || (!down && s.macKeys[code]) {
		delete(s.pcKeys, code)
		set(s.macKeys, code, down)
		return false
	}
	s.pcKey(code, down)
	return true
}

func (s *Switcher) pcKey(code int, down bool) {
	scan, ok := s.keymap[code]
	if !ok || (!down && !s.pcKeys[code]) {
		return
	}
	set(s.pcKeys, code, down)
	s.send(link.Msg{Type: link.Key, A: scan, B: flag(down)})
}

func set(m map[int]bool, k int, on bool) {
	if on {
		m[k] = true
	} else {
		delete(m, k)
	}
}

func flag(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

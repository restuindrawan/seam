// Package core decides which computer has the pointer and what each input
// event becomes. It knows nothing about macOS or Windows APIs.
//
// The Mac is on the left and the PC on the right. Whichever computer's keyboard
// and mouse are in use is "here" and runs a Switcher; the other one is "there".
// Pushing the pointer past the edge between them moves it across.
package core

import (
	"math"
	"slices"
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

// Bounds is the smallest rectangle around all displays.
func Bounds(displays []Rect) Rect {
	if len(displays) == 0 {
		return Rect{}
	}
	b := displays[0]
	for _, d := range displays[1:] {
		right, bottom := max(b.X+b.W, d.X+d.W), max(b.Y+b.H, d.Y+d.H)
		b.X, b.Y = min(b.X, d.X), min(b.Y, d.Y)
		b.W, b.H = right-b.X, bottom-b.Y
	}
	return b
}

// Host controls this computer's own pointer. The calls come from inside input
// handling, so they must return at once and not call back.
type Host interface {
	Capture()         // freeze and hide it
	Release(at Point) // move it here, show it and let it go
}

// Edge is the side of this computer where the other one begins.
type Edge int

const (
	Right Edge = iota // this is the Mac
	Left              // this is the PC
)

// strayLimit is how far a mouse that belongs to this computer has to move
// before it takes the pointer back. It ignores a nudged desk.
const strayLimit = 20

// Switcher is safe for concurrent use. Input methods report whether this
// computer should drop the event because it belongs to the other one. shared
// says whether the event came from a device that may control both.
type Switcher struct {
	host     Host
	edge     Edge
	onChange func()

	mu           sync.Mutex
	hosting      bool
	pointerSpeed float64
	scrollSpeed  float64
	wire         func(code int) (int32, bool)
	displays     []Rect
	send         func(link.Msg) // nil while not connected
	thereW       float64
	thereH       float64
	away         bool    // the pointer is there
	pos          Point   // where, in that computer's pixels
	exit         Rect    // the display it left from here
	stray        float64 // movement of an unshared mouse while away
	hereButtons  map[int]bool
	thereButtons map[int]bool
	hereKeys     map[int]bool // keys are released where they were pressed,
	thereKeys    map[int]bool // or one side is left with a stuck key
	wheelX       float64      // fractions not sent yet
	wheelY       float64
}

// New makes a Switcher that is not hosting yet. onChange is called, possibly
// often and from any goroutine, when State may have changed; it must not block.
func New(host Host, edge Edge, onChange func()) *Switcher {
	return &Switcher{
		host: host, edge: edge, onChange: onChange, pointerSpeed: 1, scrollSpeed: 1,
		wire:        func(code int) (int32, bool) { return int32(code), true },
		hereButtons: map[int]bool{}, thereButtons: map[int]bool{},
		hereKeys: map[int]bool{}, thereKeys: map[int]bool{},
	}
}

// SetHosting says whether this computer's keyboard and mouse are the ones used.
func (s *Switcher) SetHosting(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !on {
		s.leave()
	}
	s.hosting = on
}

func (s *Switcher) SetSpeed(pointer, scroll float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pointerSpeed, s.scrollSpeed = pointer, scroll
}

// SetKeys sets the translation from this computer's key codes to scan codes.
func (s *Switcher) SetKeys(wire func(code int) (int32, bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave() // a key must be released with the code it was pressed with
	s.wire = wire
}

func (s *Switcher) SetDisplays(d []Rect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.displays = d
	if s.away && !slices.Contains(d, s.exit) {
		if o, ok := s.outer(); ok {
			s.exit = o // the display it left is gone or has another size
		}
	}
}

// Attach connects the other computer. The pointer can go there once its screen
// size is known.
func (s *Switcher) Attach(send func(link.Msg)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave()
	s.send, s.thereW, s.thereH = send, 0, 0
}

// Detach drops the other computer and brings the pointer home.
func (s *Switcher) Detach() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave()
	s.send = nil
}

// Reset brings the pointer home and forgets what is held down. It is for
// moments when the system stops reporting input, such as a locked screen.
func (s *Switcher) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leave()
	s.letGo()
}

// LetGo releases everything that is held, but leaves the pointer where it is. It
// is for when some input was missed, possibly the release of a key.
func (s *Switcher) LetGo() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.letGo()
}

func (s *Switcher) letGo() {
	if s.away {
		for code := range s.thereKeys {
			if scan, ok := s.wire(code); ok {
				s.send(link.Msg{Type: link.Key, A: scan})
			}
		}
		for b := range s.thereButtons {
			s.send(link.Msg{Type: link.Button, A: int32(b)})
		}
	}
	clear(s.thereKeys)
	clear(s.thereButtons)
	clear(s.hereKeys)
	clear(s.hereButtons)
}

func (s *Switcher) SetThereScreen(w, h int32) {
	if w < 1 || h < 1 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.thereW, s.thereH = float64(w), float64(h)
	s.pos = s.clamp(s.pos)
}

// Away reports whether the other computer has the pointer.
func (s *Switcher) Away() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.away
}

func (s *Switcher) ready() bool { return s.hosting && s.send != nil && s.thereW > 0 }

// Move handles pointer motion. from is where the pointer was and at where it is
// going, which may be outside every display; dx and dy are the distance.
func (s *Switcher) Move(from, at Point, dx, dy float64, shared bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.away {
		if !shared || !s.ready() || len(s.hereButtons) > 0 || (s.edge == Right && dx <= 0) || (s.edge == Left && dx >= 0) {
			return false
		}
		d, ok := s.atEdge(s.settle(from, at))
		if ok {
			s.enter(d, min(max(at.Y, d.Y), d.Y+d.H-1))
		}
		return ok
	}
	if !shared {
		if s.stray += math.Abs(dx) + math.Abs(dy); s.stray > strayLimit {
			s.leave()
		}
		return true
	}
	next := Point{s.pos.X + dx*s.pointerSpeed, s.pos.Y + dy*s.pointerSpeed}
	back := next.X < 0
	if s.edge == Left {
		back = next.X > s.thereW-1
	}
	if back && len(s.thereButtons) == 0 {
		s.leave()
		return true
	}
	s.pos = s.clamp(next)
	s.sendPos()
	return true
}

// settle turns a position outside every display into the nearest one on the
// display the pointer is on now.
func (s *Switcher) settle(from, at Point) Point {
	var on Rect
	for _, d := range s.displays {
		if d.contains(at) {
			return at
		}
		if d.contains(from) {
			on = d
		}
	}
	return Point{max(on.X, min(at.X, on.X+on.W-1)), max(on.Y, min(at.Y, on.Y+on.H-1))}
}

// atEdge returns the display whose outer edge towards the other computer p is
// on. Where another display of this computer continues, there is no such edge.
func (s *Switcher) atEdge(p Point) (Rect, bool) {
	for _, d := range s.displays {
		if !d.contains(p) {
			continue
		}
		beyond := Point{d.X - 1, p.Y}
		if s.edge == Right {
			beyond.X = d.X + d.W + 1
			if p.X < d.X+d.W-1 {
				continue
			}
		} else if p.X >= d.X+1 {
			continue
		}
		for _, o := range s.displays {
			if o.contains(beyond) {
				return Rect{}, false
			}
		}
		return d, true
	}
	return Rect{}, false
}

// outer returns a display that the other computer is next to, at half its height.
func (s *Switcher) outer() (Rect, bool) {
	for _, d := range s.displays {
		x := d.X
		if s.edge == Right {
			x = d.X + d.W - 1
		}
		if _, ok := s.atEdge(Point{x, d.Y + d.H/2}); ok {
			return d, true
		}
	}
	return Rect{}, false
}

func (s *Switcher) enter(from Rect, y float64) {
	s.away, s.exit, s.stray = true, from, 0
	s.wheelX, s.wheelY = 0, 0
	s.pos = Point{0, (y - from.Y) / from.H * s.thereH}
	if s.edge == Left {
		s.pos.X = s.thereW - 1
	}
	s.pos = s.clamp(s.pos)
	s.host.Capture()
	s.send(link.Msg{Type: link.Enter})
	s.sendPos()
	s.onChange()
}

func (s *Switcher) leave() {
	if !s.away {
		return
	}
	s.away = false
	clear(s.thereButtons)
	s.send(link.Msg{Type: link.Leave})
	at := Point{s.exit.X + s.exit.W - 2, s.exit.Y + s.pos.Y/s.thereH*s.exit.H}
	if s.edge == Left {
		at.X = s.exit.X + 1
	}
	s.host.Release(at)
	s.onChange()
}

func (s *Switcher) clamp(p Point) Point {
	return Point{max(0, min(p.X, s.thereW-1)), max(0, min(p.Y, s.thereH-1))}
}

// sendPos aims at the middle of the pixel so that rounding on the other side,
// which gets positions as fractions of 65536, lands on exactly that pixel.
func (s *Switcher) sendPos() {
	f := func(v, size float64) int32 { return int32((math.Floor(v) + 0.5) * 65536 / size) }
	s.send(link.Msg{Type: link.Move, A: f(s.pos.X, s.thereW), B: f(s.pos.Y, s.thereH)})
}

func (s *Switcher) Button(b int, down, shared bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away && !shared {
		if down {
			s.leave()
		}
		return true
	}
	if !s.away || (!down && !s.thereButtons[b]) {
		set(s.hereButtons, b, down)
		return false
	}
	if b > ButtonForward {
		return true
	}
	s.send(link.Msg{Type: link.Button, A: int32(b), B: flag(down)})
	set(s.thereButtons, b, down)
	return true
}

// Wheel takes a scroll distance in Windows units: 120 is one notch, positive is
// right and up.
func (s *Switcher) Wheel(dx, dy float64, shared bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.away || !shared {
		return s.away
	}
	s.wheelX += dx * s.scrollSpeed
	s.wheelY += dy * s.scrollSpeed
	x, y := math.Trunc(s.wheelX), math.Trunc(s.wheelY)
	s.wheelX -= x
	s.wheelY -= y
	if x != 0 || y != 0 {
		s.send(link.Msg{Type: link.Wheel, A: int32(x), B: int32(y)})
	}
	return true
}

// Switch handles the keyboard shortcut and reports whether it was one.
func (s *Switcher) Switch(to Direction) bool {
	if to == Nowhere {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if (to == ToMac) == (s.edge == Right) {
		s.leave()
	} else if !s.away && s.ready() {
		if d, ok := s.outer(); ok {
			s.enter(d, d.Y+d.H/2)
		}
	}
	return true
}

// Key handles a key press, release or repeat.
func (s *Switcher) Key(code int, down, shared bool) bool {
	return s.key(code, down, shared, false)
}

// Modifier handles Shift and the like on a Mac. The Mac always gets to see
// their release: it does no harm, and missing one would.
func (s *Switcher) Modifier(code int, down, shared bool) bool {
	return s.key(code, down, shared, true)
}

func (s *Switcher) key(code int, down, shared, modifier bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !shared {
		return false // that keyboard types here, wherever the pointer is
	}
	if !s.away {
		if s.thereKeys[code] && !modifier { // pressed there, still held after returning
			set(s.thereKeys, code, down)
			return true
		}
		delete(s.thereKeys, code)
		set(s.hereKeys, code, down)
		return false
	}
	if s.hereKeys[code] { // pressed here: let go here, but stop repeating
		set(s.hereKeys, code, down)
		return down
	}
	if !down && !s.thereKeys[code] {
		return false // not pressed there, so if at all, then here
	}
	if scan, ok := s.wire(code); ok {
		set(s.thereKeys, code, down)
		s.send(link.Msg{Type: link.Key, A: scan, B: flag(down)})
	}
	return true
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

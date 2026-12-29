package core

import (
	"reflect"
	"testing"

	"seam/internal/link"
)

type fakeHost struct {
	captured int
	at       Point
}

func (h *fakeHost) Capture()        { h.captured++ }
func (h *fakeHost) Release(p Point) { h.captured--; h.at = p }

type rig struct {
	*Switcher
	host *fakeHost
	sent []link.Msg
}

// setup is the real arrangement: two 1720×1440 halves of one ultrawide.
func setup(t *testing.T) *rig {
	t.Helper()
	r := &rig{host: &fakeHost{}}
	s, err := New(r.host, Options{1, 1, "ctrl", "alt", "win"})
	if err != nil {
		t.Fatal(err)
	}
	r.Switcher = s
	s.SetDisplays([]Rect{{0, 0, 1720, 1440}})
	s.Attach(func(m link.Msg) { r.sent = append(r.sent, m) })
	s.SetPCScreen(1720, 1440)
	return r
}

func (r *rig) take() []link.Msg { s := r.sent; r.sent = nil; return s }

func (r *rig) cross(t *testing.T) {
	t.Helper()
	if !r.Move(Point{1719.9, 720}, 5, 0) {
		t.Fatal("pushing right at the edge should cross")
	}
	r.take()
}

func (r *rig) expect(t *testing.T, want ...link.Msg) {
	t.Helper()
	if got := r.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

func pixel(m link.Msg) (int, int) { return int(m.A) * 1720 / 65536, int(m.B) * 1440 / 65536 }

func TestCrossAndReturnKeepsHeight(t *testing.T) {
	r := setup(t)
	if r.Move(Point{1000, 300}, 5, 0) || r.Move(Point{1719.9, 300}, 0, 5) {
		t.Fatal("must not cross mid-screen or without pushing right")
	}
	if !r.Move(Point{1719.9, 300}, 5, 0) || r.host.captured != 1 {
		t.Fatal("should cross and capture")
	}
	got := r.take()
	if len(got) != 2 || got[0].Type != link.Enter || got[1].Type != link.Move {
		t.Fatalf("sent %v", got)
	}
	if x, y := pixel(got[1]); x != 0 || y != 300 {
		t.Fatalf("arrived at %d,%d; want 0,300", x, y)
	}
	r.Move(Point{}, 40, 100)
	if x, y := pixel(r.take()[0]); x != 40 || y != 400 {
		t.Fatalf("moved to %d,%d; want 40,400", x, y)
	}
	r.Move(Point{}, -60, 0)
	r.expect(t, link.Msg{Type: link.Leave})
	if r.host.captured != 0 || r.host.at != (Point{1718, 400}) {
		t.Fatalf("returned to %v, captured %d", r.host.at, r.host.captured)
	}
}

func TestPointerStaysInsidePCScreen(t *testing.T) {
	r := setup(t)
	r.cross(t)
	r.Move(Point{}, 99999, 99999)
	if x, y := pixel(r.take()[0]); x != 1719 || y != 1439 {
		t.Fatalf("got %d,%d", x, y)
	}
}

func TestNoCrossingWhileDragging(t *testing.T) {
	r := setup(t)
	r.Button(ButtonLeft, true)
	if r.Move(Point{1719.9, 10}, 5, 0) {
		t.Fatal("crossed during a Mac drag")
	}
	r.Button(ButtonLeft, false)
	r.cross(t)
	r.Button(ButtonLeft, true)
	r.Move(Point{}, -500, 0)
	if _, onPC := r.State(); !onPC {
		t.Fatal("returned during a PC drag")
	}
	r.Button(ButtonLeft, false)
	r.Move(Point{}, -1, 0)
	if _, onPC := r.State(); onPC {
		t.Fatal("should return once the button is up")
	}
}

func TestOnlyOuterEdgeCrosses(t *testing.T) {
	r := setup(t)
	r.SetDisplays([]Rect{{0, 0, 1720, 1440}, {1720, 0, 1000, 700}})
	if r.Move(Point{1719.9, 300}, 5, 0) {
		t.Fatal("crossed into the PC where another Mac display continues")
	}
	if !r.Move(Point{1719.9, 1000}, 5, 0) {
		t.Fatal("should cross below the smaller display")
	}
}

func TestDisconnectBringsPointerHome(t *testing.T) {
	r := setup(t)
	r.cross(t)
	r.Detach()
	if r.host.captured != 0 {
		t.Fatal("pointer still captured")
	}
	if r.Move(Point{1719.9, 10}, 5, 0) {
		t.Fatal("crossed with no PC")
	}
}

func TestShortcutKeysTranslate(t *testing.T) {
	r := setup(t)
	r.cross(t)
	r.Modifier(keyLeftCmd, flagCommand|0x8)
	r.Key(8, true, flagCommand|0x8) // C
	r.Key(8, false, flagCommand|0x8)
	r.Modifier(keyLeftCmd, 0)
	r.expect(t,
		link.Msg{Type: link.Key, A: 0x1D, B: 1}, link.Msg{Type: link.Key, A: 0x2E, B: 1},
		link.Msg{Type: link.Key, A: 0x2E, B: 0}, link.Msg{Type: link.Key, A: 0x1D, B: 0})
}

func TestKeyHeldWhileEnteringIsReleasedOnMac(t *testing.T) {
	r := setup(t)
	r.Modifier(keyLeftShift, 0x2)
	r.Key(0, true, 0)
	r.cross(t)
	if !r.Key(0, true, 0) {
		t.Error("repeat of a Mac key should stop")
	}
	if r.Key(0, false, 0) || r.Modifier(keyLeftShift, 0) {
		t.Error("Mac must see the releases")
	}
	r.expect(t)
	r.Key(0, true, 0) // a fresh press belongs to the PC
	r.expect(t, link.Msg{Type: link.Key, A: 0x1E, B: 1})
}

func TestKeyHeldWhileReturningDoesNotTypeOnMac(t *testing.T) {
	r := setup(t)
	r.cross(t)
	r.Key(0, true, 0)
	r.Move(Point{}, -5, 0)
	if !r.Key(0, true, 0) || !r.Key(0, false, 0) {
		t.Error("the held key leaked onto the Mac")
	}
	if r.Key(0, true, 0) {
		t.Error("a fresh press belongs to the Mac")
	}
}

func TestHotkeys(t *testing.T) {
	r := setup(t)
	r.Key(keyArrowRight, true, hotkeyFlags)
	if _, onPC := r.State(); !onPC {
		t.Fatal("⌃⌥⌘→ should go to the PC")
	}
	r.Button(ButtonLeft, true) // must work even mid-drag: it is the way out
	r.Key(keyArrowLeft, true, hotkeyFlags)
	if _, onPC := r.State(); onPC || r.host.captured != 0 {
		t.Fatal("⌃⌥⌘← should return")
	}
}

func TestWheel(t *testing.T) {
	r := setup(t)
	r.cross(t)
	r.Wheel(0, 3, false)
	r.expect(t, link.Msg{Type: link.Wheel, B: 120})
	r.Wheel(10, 0, true)
	r.expect(t, link.Msg{Type: link.Wheel, A: -12})
	for range 5 { // small amounts add up instead of being lost
		r.Wheel(0, 0.25, true)
	}
	r.expect(t, link.Msg{Type: link.Wheel, B: 1})
}

func TestCapsLockIsAFullPress(t *testing.T) {
	r := setup(t)
	r.cross(t)
	r.Modifier(keyCapsLock, 1<<16)
	r.expect(t, link.Msg{Type: link.Key, A: 0x3A, B: 1}, link.Msg{Type: link.Key, A: 0x3A, B: 0})
}

func TestScanCodesAreUnique(t *testing.T) {
	m, err := buildKeymap("ctrl", "alt", "win")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int32]int{}
	for k, v := range m {
		if o, dup := seen[v]; dup {
			t.Errorf("Mac keys %d and %d both send %#x", k, o, v)
		}
		seen[v] = k
	}
	if _, err := buildKeymap("cmd", "alt", "win"); err == nil {
		t.Error("bad modifier name accepted")
	}
}

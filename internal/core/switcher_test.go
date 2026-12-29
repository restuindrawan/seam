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
func setup(t *testing.T, edge Edge) *rig {
	t.Helper()
	r := &rig{host: &fakeHost{}}
	r.Switcher = New(r.host, edge, func() {})
	if edge == Right {
		k, err := NewKeymap("ctrl", "alt", "win")
		if err != nil {
			t.Fatal(err)
		}
		r.SetKeys(k.ToPC)
	}
	r.SetDisplays([]Rect{{0, 0, 1720, 1440}})
	r.SetHosting(true)
	r.Attach(func(m link.Msg) { r.sent = append(r.sent, m) })
	r.SetThereScreen(1720, 1440)
	return r
}

func (r *rig) take() []link.Msg { s := r.sent; r.sent = nil; return s }

// push moves the mouse the way the system reports it, from the edge outwards.
func (r *rig) push(y float64) bool {
	if r.edge == Right {
		return r.move(Point{1719.9, y}, 5, 0)
	}
	return r.Move(Point{0, y}, Point{-5, y}, -5, 0, true)
}

func (r *rig) move(at Point, dx, dy float64) bool { return r.Move(at, at, dx, dy, true) }

func (r *rig) cross(t *testing.T) {
	t.Helper()
	if !r.push(720) {
		t.Fatal("pushing at the edge should cross")
	}
	r.take()
}

func (r *rig) expect(t *testing.T, want ...link.Msg) {
	t.Helper()
	if got := r.take(); len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

func pixel(m link.Msg) (int, int) { return int(m.A) * 1720 / 65536, int(m.B) * 1440 / 65536 }

func TestCrossAndReturnKeepsHeight(t *testing.T) {
	for _, c := range []struct {
		name          string
		edge          Edge
		enterX, homeX int
		inward        float64
	}{{"Mac hosts", Right, 0, 1718, 1}, {"PC hosts", Left, 1719, 1, -1}} {
		t.Run(c.name, func(t *testing.T) {
			r := setup(t, c.edge)
			mid, edgeP := Point{800, 300}, Point{1719.9, 300}
			if c.edge == Left {
				edgeP.X = 0
			}
			if r.move(mid, 5*c.inward, 0) || r.move(edgeP, 0, 5) || r.move(edgeP, -5*c.inward, 0) {
				t.Fatal("must only cross when pushing outwards at the edge")
			}
			if !r.push(300) || r.host.captured != 1 || !r.Away() {
				t.Fatal("should cross and capture")
			}
			got := r.take()
			if len(got) != 2 || got[0].Type != link.Enter || got[1].Type != link.Move {
				t.Fatalf("sent %v", got)
			}
			if x, y := pixel(got[1]); x != c.enterX || y != 300 {
				t.Fatalf("arrived at %d,%d; want %d,300", x, y, c.enterX)
			}
			r.move(Point{}, 40*c.inward, 100)
			if x, y := pixel(r.take()[0]); x != c.enterX+int(40*c.inward) || y != 400 {
				t.Fatalf("moved to %d,%d", x, y)
			}
			r.move(Point{}, -60*c.inward, 0)
			r.expect(t, link.Msg{Type: link.Leave})
			if r.host.captured != 0 || r.host.at != (Point{float64(c.homeX), 400}) {
				t.Fatalf("returned to %v, captured %d", r.host.at, r.host.captured)
			}
		})
	}
}

func TestPointerStaysInsideTheOtherScreen(t *testing.T) {
	r := setup(t, Right)
	r.cross(t)
	r.move(Point{}, 99999, 99999)
	if x, y := pixel(r.take()[0]); x != 1719 || y != 1439 {
		t.Fatalf("got %d,%d", x, y)
	}
}

func TestNoCrossingWhileDragging(t *testing.T) {
	r := setup(t, Right)
	r.Button(ButtonLeft, true, true)
	if r.push(10) {
		t.Fatal("crossed during a drag here")
	}
	r.Button(ButtonLeft, false, true)
	r.cross(t)
	r.Button(ButtonLeft, true, true)
	r.move(Point{}, -500, 0)
	if !r.Away() {
		t.Fatal("returned during a drag there")
	}
	r.Button(ButtonLeft, false, true)
	r.move(Point{}, -1, 0)
	if r.Away() {
		t.Fatal("should return once the button is up")
	}
}

func TestOnlyOuterEdgeCrosses(t *testing.T) {
	r := setup(t, Right)
	r.SetDisplays([]Rect{{0, 0, 1720, 1440}, {1720, 0, 1000, 700}})
	if r.push(300) {
		t.Fatal("crossed where another display continues")
	}
	if !r.push(1000) {
		t.Fatal("should cross below the smaller display")
	}

	r = setup(t, Left)
	r.SetDisplays([]Rect{{0, 0, 1720, 1440}, {-1000, 0, 1000, 700}})
	if r.push(300) {
		t.Fatal("crossed where another display continues")
	}
	if !r.push(1000) || !func() bool { r.leave(); return r.Move(Point{-990, 5}, Point{-1020, 5}, -30, 0, true) }() {
		t.Fatal("should cross at both outer edges")
	}
}

func TestDisconnectBringsPointerHome(t *testing.T) {
	r := setup(t, Right)
	r.cross(t)
	r.Detach()
	if r.host.captured != 0 || r.push(10) {
		t.Fatal("pointer still captured, or crossed to nothing")
	}
}

func TestOnlyTheHostCrosses(t *testing.T) {
	r := setup(t, Right)
	r.cross(t)
	r.SetHosting(false)
	if r.host.captured != 0 || r.push(10) || r.Switch(ToPC) && r.Away() {
		t.Fatal("the other computer hosts now")
	}
}

func TestUnsharedDevicesStayHere(t *testing.T) {
	r := setup(t, Right)
	if r.Move(Point{1719.9, 9}, Point{1719.9, 9}, 5, 0, false) {
		t.Fatal("an unshared mouse crossed")
	}
	r.cross(t)
	if r.Key(0, true, false) || r.Key(0, false, false) {
		t.Fatal("an unshared keyboard must keep typing here")
	}
	r.expect(t)
	r.Move(Point{}, Point{}, 3, 3, false)
	if !r.Away() {
		t.Fatal("a nudge should not take the pointer back")
	}
	r.Move(Point{}, Point{}, 30, 0, false)
	if r.Away() {
		t.Fatal("using the unshared mouse should bring the pointer back")
	}
	r.cross(t)
	r.Button(ButtonLeft, true, false)
	if r.Away() {
		t.Fatal("clicking the unshared mouse should bring the pointer back")
	}
}

func TestShortcutKeysTranslate(t *testing.T) {
	r := setup(t, Right)
	r.cross(t)
	r.Modifier(keyLeftCmd, true, true)
	r.Key(8, true, true) // C
	r.Key(8, false, true)
	r.Modifier(keyLeftCmd, false, true)
	r.expect(t,
		link.Msg{Type: link.Key, A: 0x1D, B: 1}, link.Msg{Type: link.Key, A: 0x2E, B: 1},
		link.Msg{Type: link.Key, A: 0x2E, B: 0}, link.Msg{Type: link.Key, A: 0x1D, B: 0})
}

func TestKeyHeldWhileEnteringIsReleasedHere(t *testing.T) {
	r := setup(t, Right)
	r.Modifier(keyLeftShift, true, true)
	r.Key(0, true, true)
	r.cross(t)
	if !r.Key(0, true, true) {
		t.Error("the repeat should stop")
	}
	if r.Key(0, false, true) || r.Modifier(keyLeftShift, false, true) {
		t.Error("the releases belong here")
	}
	r.expect(t)
	r.Key(0, true, true) // a fresh press belongs there
	r.expect(t, link.Msg{Type: link.Key, A: 0x1E, B: 1})
}

func TestKeyHeldWhileReturningDoesNotTypeHere(t *testing.T) {
	r := setup(t, Right)
	r.cross(t)
	r.Key(0, true, true)
	r.move(Point{}, -5, 0)
	if !r.Key(0, true, true) || !r.Key(0, false, true) {
		t.Error("the held key leaked")
	}
	if r.Key(0, true, true) {
		t.Error("a fresh press belongs here")
	}
}

func TestSwitchWithKeyboard(t *testing.T) {
	for _, edge := range []Edge{Right, Left} {
		r := setup(t, edge)
		out, home := ToPC, ToMac
		if edge == Left {
			out, home = ToMac, ToPC
		}
		if r.Switch(Nowhere) || !r.Switch(home) || r.Away() || !r.Switch(out) || !r.Away() {
			t.Fatal("should go over")
		}
		r.Button(ButtonLeft, true, true) // must work even mid-drag: it is the way out
		if r.Switch(home); r.Away() || r.host.captured != 0 {
			t.Fatal("should return")
		}
	}
	if MacDirection(keyArrowRight, hotkeyFlags|0x9) != ToPC || MacDirection(keyArrowRight, flagCommand) != Nowhere {
		t.Fatal("shortcut not recognised")
	}
}

func TestWheelAddsUpFractions(t *testing.T) {
	r := setup(t, Right)
	r.cross(t)
	r.Wheel(-12, 120, true)
	r.expect(t, link.Msg{Type: link.Wheel, A: -12, B: 120})
	for range 5 {
		r.Wheel(0, 0.3, true)
	}
	r.expect(t, link.Msg{Type: link.Wheel, B: 1})
}

func TestResetForgetsHeldKeys(t *testing.T) {
	r := setup(t, Left)
	r.cross(t)
	r.Key(0x1D, true, true)
	r.Reset() // Ctrl+Alt+Del: the release is never reported
	if r.Away() || r.Key(0x1D, true, true) {
		t.Fatal("still away or key still held")
	}
}

func TestKeymapWorksBothWays(t *testing.T) {
	k, err := NewKeymap("ctrl", "alt", "win")
	if err != nil {
		t.Fatal(err)
	}
	for mac, pc := range k.toPC {
		if back, ok := k.ToMac(pc); !ok || back != mac {
			t.Errorf("Mac key %d becomes %#x, which becomes %d", mac, pc, back)
		}
	}
	// Two Mac keys on one PC key must still leave every PC key usable.
	k, _ = NewKeymap("ctrl", "alt", "ctrl")
	if m, _ := k.ToMac(0x1D); m != keyLeftCmd {
		t.Errorf("Ctrl became %d", m)
	}
	if m, ok := k.ToMac(0xE05B); !ok || m != keyLeftCmd {
		t.Errorf("Win became %d", m)
	}
	if _, err := NewKeymap("cmd", "alt", "win"); err == nil {
		t.Error("bad modifier name accepted")
	}
}

// Switching the monitor between full screen and split screen takes the Mac's
// screen away for a moment and brings it back with another size.
func TestReturnsToTheScreenThatIsThereNow(t *testing.T) {
	for _, c := range []struct {
		name  string
		edge  Edge
		now   []Rect
		homeX float64
	}{
		{"Mac, wider", Right, []Rect{{0, 0, 3440, 1440}}, 3438},
		{"Mac, narrower", Right, []Rect{{0, 0, 1000, 1440}}, 998},
		{"Mac, second screen beyond", Right, []Rect{{0, 0, 1000, 1440}, {1000, 0, 800, 1440}}, 1798},
		{"PC, moved", Left, []Rect{{-500, 0, 500, 1440}, {0, 0, 1000, 1440}}, -499},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := setup(t, c.edge)
			r.cross(t)
			r.SetDisplays(c.now)
			if !r.Away() {
				t.Fatal("must stay on the other computer")
			}
			r.Switch(map[Edge]Direction{Right: ToMac, Left: ToPC}[c.edge])
			if r.host.at != (Point{c.homeX, 720}) {
				t.Fatalf("returned to %v, want %v,720", r.host.at, c.homeX)
			}
		})
	}
}

// When the system stops asking Seam about input for a moment, it does not say
// what it kept to itself: possibly that a key was let go.
func TestLetGoReleasesThereAndStays(t *testing.T) {
	r := setup(t, Right)
	r.Button(ButtonRight, true, true) // its release goes missing
	r.LetGo()
	r.cross(t)
	r.Key(0, true, true) // A
	r.Button(ButtonLeft, true, true)
	r.take()
	r.LetGo()
	r.expect(t, link.Msg{Type: link.Key, A: 0x1E, B: 0}, link.Msg{Type: link.Button, A: ButtonLeft, B: 0})
	if !r.Away() || r.host.captured != 1 {
		t.Fatal("the pointer should stay where it is")
	}
	r.Key(0, false, true) // the real releases, late
	r.Button(ButtonLeft, false, true)
	r.expect(t)
}

func TestLateReleaseEndsWhereTheKeyWasPressed(t *testing.T) {
	r := setup(t, Right)
	r.Key(1, true, true) // S, held here while the shortcut switches
	r.Button(ButtonRight, true, true)
	r.Switch(ToPC)
	r.LetGo()
	r.take()
	if r.Key(1, false, true) || r.Button(ButtonRight, false, true) {
		t.Fatal("dropped the release, so it stays pressed here")
	}
	r.expect(t)
}

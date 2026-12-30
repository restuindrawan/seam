package engine

import (
	"fmt"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"seam/internal/config"
	"seam/internal/core"
	"seam/internal/link"
)

// fake is a computer that records what happens to it.
type fake struct {
	mu   sync.Mutex
	name string
	log  []string
}

func (f *fake) add(s string, a ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fmt.Sprintf(s, a...))
}
func (f *fake) has(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.log, s)
}
func (f *fake) Name() string        { return f.name }
func (*fake) Displays() []core.Rect { return []core.Rect{{W: 1720, H: 1440}} }
func (*fake) Devices() []Device {
	return []Device{{"a", "Mouse A", "mouse"}, {"b", "Mouse B", "mouse"}}
}
func (f *fake) Host(on bool)           { f.add("host %v", on) }
func (f *fake) Capture()               { f.add("capture") }
func (f *fake) Release(core.Point)     { f.add("release") }
func (f *fake) Enter()                 { f.add("enter") }
func (f *fake) Leave()                 { f.add("leave") }
func (f *fake) Move(x, y int32)        {}
func (f *fake) Button(b int32, d bool) { f.add("button %d %v", b, d) }
func (f *fake) Wheel(dx, dy int32)     { f.add("wheel %d %d", dx, dy) }
func (f *fake) Key(s int32, d bool)    { f.add("key %#x %v", s, d) }

type side struct {
	*Engine
	*fake
	mu    sync.Mutex
	saved config.Config
}

func (s *side) stored() config.Config { s.mu.Lock(); defer s.mu.Unlock(); return s.saved }

func newSide(t *testing.T, which config.Host, cfg config.Config) *side {
	t.Helper()
	s := &side{fake: &fake{name: "Test " + string(which)}, saved: cfg}
	s.Engine = New(which, cfg, s.fake, nil, func() {})
	s.Engine.store = func(c config.Config) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.saved = c
		return nil
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	return s
}

func settings(t *testing.T) config.Config {
	t.Helper()
	ln, err := net.Listen("tcp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return config.Config{
		ID: link.NewID(), Port: ln.Addr().(*net.TCPAddr).Port, Host: config.Mac,
		PointerSpeed: 1, ScrollSpeed: 1, ShareClipboard: true,
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 6*time.Second {
			t.Fatal("never happened: " + what)
		}
	}
}

// paired returns a Mac and a PC that found each other and were told yes.
func paired(t *testing.T) (mac, pc *side) {
	t.Helper()
	cfg := settings(t)
	mac = newSide(t, config.Mac, cfg)
	cfg.ID = link.NewID()
	pc = newSide(t, config.PC, cfg)
	eventually(t, "both show a number", func() bool { return mac.State().Prompt != nil && pc.State().Prompt != nil })
	m, p := mac.State().Prompt, pc.State().Prompt
	if m.Number != p.Number || m.Name != "Test pc" || p.Name != "Test mac" {
		t.Fatalf("Mac shows %+v, PC shows %+v", m, p)
	}
	mac.Answer("000 000x", true) // an answer to some other prompt changes nothing
	if mac.State().Prompt.Answered {
		t.Fatal("took an answer to a different number")
	}
	mac.Answer(m.Number, true)
	pc.Answer(p.Number, true)
	eventually(t, "connected", func() bool { return mac.State().Connected && pc.State().Connected })
	return mac, pc
}

func TestPairAndSwitchHosts(t *testing.T) {
	t.Parallel()
	mac, pc := paired(t)
	if len(mac.stored().Peers) != 1 || len(pc.stored().Peers) != 1 {
		t.Fatal("pairing was not saved")
	}
	if mac.Open() {
		t.Error("still open to new PCs although one is paired")
	}

	eventually(t, "PC knows the pointer is on the Mac", func() bool { return pc.has("leave") })
	if mac.has("leave") {
		t.Error("the Mac hosts, but thinks its pointer is elsewhere")
	}
	eventually(t, "Mac's pointer goes to the PC", func() bool { mac.Switcher().Switch(core.ToPC); return mac.Switcher().Away() })
	mac.Switcher().Key(0x1E, true, true)
	eventually(t, "PC gets the key", func() bool { return pc.has("enter") && pc.has("key 0x1e true") })
	pc.Switcher().Switch(core.ToMac)
	if pc.Switcher().Away() {
		t.Fatal("the PC is not the host")
	}

	pc.SetHost(config.PC) // asked for on the PC, decided by the Mac
	eventually(t, "both agree the PC hosts", func() bool {
		return mac.State().Host == config.PC && pc.State().Host == config.PC
	})
	eventually(t, "the held key is let go", func() bool { return pc.has("key 0x1e false") })
	if mac.Switcher().Away() || !mac.has("release") {
		t.Fatal("the Mac's pointer should be home")
	}
	eventually(t, "PC's pointer goes to the Mac", func() bool { pc.Switcher().Switch(core.ToMac); return pc.Switcher().Away() })
	eventually(t, "both know where the pointer is", func() bool {
		return mac.State().Pointer == config.Mac && pc.State().Pointer == config.Mac
	})
	pc.Switcher().Button(0, true, true)
	eventually(t, "Mac gets the click", func() bool { return mac.has("enter") && mac.has("button 0 true") })
	if mac.stored().Host != config.PC || pc.stored().Host != config.PC {
		t.Error("host was not saved")
	}

	mac.SetPointerSpeed(1.5)
	mac.SetClipboard(false)
	eventually(t, "PC follows the settings", func() bool { s := pc.State(); return s.PointerSpeed == 1.5 && !s.Clipboard })
}

func TestDeviceChoice(t *testing.T) {
	t.Parallel()
	mac := newSide(t, config.Mac, settings(t))
	mac.SetDevice("b", false)
	mac.SetDevice("b", false)
	if !mac.Shared("a") || mac.Shared("b") || !mac.Shared("unknown") || len(mac.stored().ExcludedDevices) != 1 {
		t.Fatalf("%+v", mac.State().Devices)
	}
	mac.SetDevice("b", true)
	if !mac.Shared("b") || len(mac.stored().ExcludedDevices) != 0 {
		t.Fatal("not shared again")
	}
}

func TestForgottenPCPairsAgain(t *testing.T) {
	t.Parallel()
	mac, pc := paired(t)
	mac.Forget(mac.State().Peers[0].ID)
	eventually(t, "a new number", func() bool { return mac.State().Prompt != nil && pc.State().Prompt != nil })
	if len(pc.stored().Peers) != 1 {
		t.Error("the PC dropped its key before a new pairing succeeded")
	}
	// Saying no must not bring the question straight back.
	mac.Answer(mac.State().Prompt.Number, false)
	eventually(t, "question goes away", func() bool { return mac.State().Prompt == nil && pc.State().Prompt == nil })
	time.Sleep(1500 * time.Millisecond)
	if mac.State().Prompt != nil || mac.Open() {
		t.Fatal("asked again right away")
	}
	mac.SetOpen(true)
	pc.Rescan(false)
	eventually(t, "asked again on request", func() bool { return mac.State().Prompt != nil && pc.State().Prompt != nil })
	mac.Answer(mac.State().Prompt.Number, true)
	pc.Answer(pc.State().Prompt.Number, true)
	eventually(t, "connected", func() bool { return mac.State().Connected && pc.State().Connected })
}

func TestReconnects(t *testing.T) {
	t.Parallel()
	mac, pc := paired(t)
	mac.Engine.mu.Lock()
	first := mac.conn
	first.Close()
	mac.Engine.mu.Unlock()
	eventually(t, "a new connection", func() bool {
		mac.Engine.mu.Lock()
		defer mac.Engine.mu.Unlock()
		return mac.conn != nil && mac.conn != first
	})
	eventually(t, "usable", func() bool { mac.Switcher().Switch(core.ToPC); return mac.Switcher().Away() })
	eventually(t, "arrives", func() bool { return pc.has("enter") })
}

func TestLookingForAnotherMac(t *testing.T) {
	t.Parallel()
	_, pc := paired(t)
	if pc.State().Open {
		t.Error("looking for a Mac although it has one")
	}
	pc.Rescan(true)
	eventually(t, "looking", func() bool { s := pc.State(); return s.Open && !s.Connected && s.Problem == ProblemClosed })
	if len(pc.stored().Peers) != 1 {
		t.Error("the PC dropped its Mac before it had another")
	}
	pc.Rescan(false)
	eventually(t, "back to its own Mac", func() bool { s := pc.State(); return !s.Open && s.Connected })

	pc.SetAddress(" 127.0.0.1 ")
	if a := pc.stored().MacAddress; a != "127.0.0.1" || pc.State().Address != a {
		t.Errorf("stored the address %q", a)
	}
	pc.SetAddress("")
	if pc.stored().MacAddress != "" {
		t.Error("the address is still there")
	}
}

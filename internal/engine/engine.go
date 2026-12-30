// Package engine is everything the Mac app and the Windows app have in common:
// pairing, connecting, settings, and moving input to the right computer.
package engine

import (
	"log"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"seam/internal/clip"
	"seam/internal/config"
	"seam/internal/core"
	"seam/internal/link"
)

// Platform is what the engine needs from the operating system.
type Platform interface {
	Name() string // of this computer, for people
	Displays() []core.Rect
	Devices() []Device

	core.Host
	// Host starts or stops watching this computer's keyboard and mouse. That
	// happens only while another computer is connected.
	Host(on bool)

	Injector
}

// Injector performs input that comes from the other computer.
type Injector interface {
	Enter()          // the pointer arrives
	Leave()          // it is on the other computer
	Move(x, y int32) // 0..65535 across all displays
	Button(b int32, down bool)
	Wheel(dx, dy int32) // 120 is one notch
	Key(scan int32, down bool)
}

// Device is a keyboard, mouse or trackpad.
type Device struct {
	ID   string `json:"id"` // stable across restarts and reconnects
	Name string `json:"name"`
	Kind string `json:"kind"` // keyboard, mouse, trackpad or combo
}

// Engine runs one side. Its methods may be called from any goroutine.
type Engine struct {
	side     config.Host
	plat     Platform
	board    clip.Board
	onChange func()
	sw       *core.Switcher
	store    func(config.Config) error
	excluded atomic.Pointer[map[string]bool]
	changed  chan struct{}

	mu        sync.Mutex
	cfg       config.Config
	conn      *link.Conn
	peer      config.Peer
	clips     *clip.Syncer
	prompt    *prompt
	pairUntil time.Time // Mac: new PCs may ask until then
	quietTill time.Time // Mac: and not before then
	skip      map[link.ID]bool
	freshTill time.Time // PC: look for a new Mac until then
	rescan    chan struct{}
	problem   Problem
	visiting  bool // the other computer's pointer is here
}

type prompt struct {
	name, number string
	decide       chan bool
	answered     bool
}

// Problem is something the person has to know about or act on.
type Problem string

const (
	NoProblem      Problem = ""
	ProblemVersion Problem = "version" // the other computer needs the same version
	ProblemClosed  Problem = "closed"  // PC: the Mac is not accepting new PCs
	ProblemNo      Problem = "no"      // PC: pairing was declined, Rescan tries again
)

// New prepares an engine; Start makes it work. onChange is called after State
// may have changed. board may be nil.
func New(side config.Host, cfg config.Config, plat Platform, board clip.Board, onChange func()) *Engine {
	e := &Engine{
		side: side, plat: plat, board: board, cfg: cfg, onChange: onChange, store: config.Save,
		changed: make(chan struct{}, 1), rescan: make(chan struct{}, 1), skip: map[link.ID]bool{},
	}
	edge := core.Right
	if side == config.PC {
		edge = core.Left
	}
	e.sw = core.New(plat, edge, e.touch)
	e.setExcluded(cfg.ExcludedDevices)
	return e
}

// Switcher receives this computer's input.
func (e *Engine) Switcher() *core.Switcher { return e.sw }

// Shared reports whether a device may control both computers. It is fast enough
// to call for every event.
func (e *Engine) Shared(device string) bool { return !(*e.excluded.Load())[device] }

func (e *Engine) setExcluded(ids []string) {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	e.excluded.Store(&m)
}

// Start listens on a Mac and looks for the Mac on a PC.
func (e *Engine) Start() error {
	e.sw.SetDisplays(e.plat.Displays())
	if e.board != nil {
		e.clips = clip.NewSyncer(e.board)
	}
	e.mu.Lock()
	e.apply()
	port := e.cfg.Port
	e.mu.Unlock()
	if e.clips != nil {
		go e.clips.Run()
	}
	if e.side == config.Mac {
		ln, err := net.Listen("tcp4", net.JoinHostPort("", itoa(port)))
		if err != nil {
			return err
		}
		go e.accept(ln)
		go func() { log.Printf("discovery stopped: %v", link.Announce(port, e.self(), e.Open)) }()
	} else {
		go e.dial()
	}
	go e.watchDisplays()
	go func() {
		for range e.changed {
			e.onChange()
		}
	}()
	e.touch()
	return nil
}

func (e *Engine) self() link.Self { return link.Self{ID: e.cfg.ID, Name: e.plat.Name()} }

// touch says that State may have changed. It never blocks.
func (e *Engine) touch() {
	select {
	case e.changed <- struct{}{}:
	default:
	}
}

func (e *Engine) watchDisplays() {
	last := e.plat.Displays()
	for range time.Tick(500 * time.Millisecond) {
		d := e.plat.Displays()
		if slices.Equal(d, last) || len(d) == 0 {
			continue
		}
		last = d
		e.sw.SetDisplays(d)
		e.mu.Lock()
		if e.conn != nil {
			e.conn.Send(screen(d))
		}
		e.mu.Unlock()
	}
}

func screen(d []core.Rect) link.Msg {
	b := core.Bounds(d)
	return link.Msg{Type: link.Screen, A: int32(b.W), B: int32(b.H)}
}

// run serves a connection until it ends. A newer one replaces the current one,
// which is right when a PC reconnects before the old link has timed out.
func (e *Engine) run(c *link.Conn, peer config.Peer) {
	e.mu.Lock()
	if e.conn != nil {
		e.conn.Close()
	}
	e.conn, e.peer, e.problem = c, peer, NoProblem
	e.sw.Attach(c.Send)
	c.OnClip = e.clips.Receive
	e.clips.Attach(c.SendClip)
	e.apply()
	if e.side == config.Mac {
		e.sendSettings()
	}
	e.mu.Unlock()
	c.Send(screen(e.plat.Displays()))
	log.Printf("connected to %s at %s", peer.Name, c.RemoteAddr())
	e.touch()
	if !e.hosting() {
		e.plat.Leave()
	}

	held := newGuest(e.plat)
	defer func() {
		held.release()
		e.setVisiting(false)
		e.mu.Lock()
		if e.conn == c {
			e.conn = nil
			e.sw.Detach()
			e.clips.Detach()
			e.apply()
			log.Printf("disconnected from %s", peer.Name)
		}
		e.mu.Unlock()
		e.touch()
	}()
	for {
		m, err := c.Receive()
		if err != nil {
			return
		}
		switch m.Type {
		case link.Screen:
			e.sw.SetThereScreen(m.A, m.B)
		case link.Set:
			hosted := e.hosting()
			e.receiveSetting(link.Setting(m.A), m.B)
			if e.hosting() {
				held.release()
				e.setVisiting(false)
			} else if hosted {
				e.plat.Leave()
			}
		default:
			if !e.hosting() {
				held.handle(m)
				if m.Type == link.Enter || m.Type == link.Leave {
					e.setVisiting(m.Type == link.Enter)
				}
			}
		}
	}
}

func (e *Engine) setVisiting(v bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.visiting = v
	e.touch()
}

func other(h config.Host) config.Host {
	if h == config.Mac {
		return config.PC
	}
	return config.Mac
}

func (e *Engine) hosting() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg.Host == e.side
}

// apply puts the settings into effect. Callers hold mu, as for the other
// lower-case methods below unless they say otherwise.
func (e *Engine) apply() {
	host := e.cfg.Host == e.side && e.conn != nil
	e.sw.SetSpeed(e.cfg.PointerSpeed, e.cfg.ScrollSpeed)
	if !host {
		e.sw.SetHosting(false) // brings the pointer home first
	}
	e.plat.Host(host)
	if host {
		e.sw.SetHosting(true)
	}
	e.clips.SetSharing(e.cfg.ShareClipboard)
}

func (e *Engine) save() {
	if err := e.store(e.cfg); err != nil {
		log.Printf("could not save the settings: %v", err)
	}
}

func (e *Engine) settings() map[link.Setting]int32 {
	return map[link.Setting]int32{
		link.SetHost:         flag(e.cfg.Host == config.PC),
		link.SetPointerSpeed: percent(e.cfg.PointerSpeed),
		link.SetScrollSpeed:  percent(e.cfg.ScrollSpeed),
		link.SetClipboard:    flag(e.cfg.ShareClipboard),
	}
}

func (e *Engine) sendSettings() {
	if e.conn != nil {
		for k, v := range e.settings() {
			e.conn.Send(link.Msg{Type: link.Set, A: int32(k), B: v})
		}
	}
}

// change sets one shared setting. The Mac decides: a PC only asks, and changes
// when the Mac answers. That way both always agree. Takes mu.
func (e *Engine) change(k link.Setting, v int32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.side == config.PC {
		if e.conn != nil {
			e.conn.Send(link.Msg{Type: link.Set, A: int32(k), B: v})
		}
		return
	}
	if e.set(k, v) {
		e.sendSettings()
	}
}

func (e *Engine) receiveSetting(k link.Setting, v int32) {
	if e.side == config.Mac {
		e.change(k, v)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.set(k, v)
}

func (e *Engine) set(k link.Setting, v int32) (changed bool) {
	if e.settings()[k] == v {
		return false
	}
	switch k {
	case link.SetHost:
		e.cfg.Host = config.Mac
		if v == 1 {
			e.cfg.Host = config.PC
		}
	case link.SetPointerSpeed:
		e.cfg.PointerSpeed = float64(max(10, min(v, 500))) / 100
	case link.SetScrollSpeed:
		e.cfg.ScrollSpeed = float64(max(-500, min(v, 500))) / 100
	case link.SetClipboard:
		e.cfg.ShareClipboard = v == 1
	default:
		return false
	}
	e.apply()
	e.save()
	e.touch()
	return true
}

// SetHost chooses whose keyboard and mouse are used.
func (e *Engine) SetHost(h config.Host) { e.change(link.SetHost, flag(h == config.PC)) }

func (e *Engine) SetPointerSpeed(v float64) { e.change(link.SetPointerSpeed, percent(v)) }
func (e *Engine) SetScrollSpeed(v float64)  { e.change(link.SetScrollSpeed, percent(v)) }
func (e *Engine) SetClipboard(on bool)      { e.change(link.SetClipboard, flag(on)) }

// SetDevice says whether a device of this computer may control both.
func (e *Engine) SetDevice(id string, on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := slices.DeleteFunc(slices.Clone(e.cfg.ExcludedDevices), func(s string) bool { return s == id })
	if !on {
		list = append(list, id)
	}
	e.cfg.ExcludedDevices = list
	e.setExcluded(list)
	e.save()
	e.touch()
}

// SetModifiers stores which PC key each Mac modifier matches.
func (e *Engine) SetModifiers(command, option, control string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Command, e.cfg.Option, e.cfg.Control = command, option, control
	e.save()
	e.touch()
}

// Forget removes a paired computer.
func (e *Engine) Forget(id link.ID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Peers = slices.DeleteFunc(slices.Clone(e.cfg.Peers), func(p config.Peer) bool { return p.ID == id })
	e.save()
	if e.conn != nil && e.peer.ID == id {
		e.conn.Close()
	}
	e.touch()
}

// State is a snapshot for the user interface.
type State struct {
	Side      config.Host `json:"side"`
	Name      string      `json:"name"`
	Connected bool        `json:"connected"`
	Peer      string      `json:"peer"`    // name of the other computer, once paired
	Host      config.Host `json:"host"`    // whose keyboard and mouse are used
	Pointer   config.Host `json:"pointer"` // where the pointer is
	Problem   Problem     `json:"problem"`

	Prompt  *Prompt    `json:"prompt"`
	Open    bool       `json:"open"` // Mac: new PCs may ask to pair. PC: looking for a new Mac
	Peers   []PeerInfo `json:"peers"`
	Address string     `json:"address"` // PC: where the Mac is, if someone said so

	Devices      []DeviceInfo `json:"devices"`
	Clipboard    bool         `json:"clipboard"`
	PointerSpeed float64      `json:"pointerSpeed"`
	ScrollSpeed  float64      `json:"scrollSpeed"`
	Command      string       `json:"command"`
	Option       string       `json:"option"`
	Control      string       `json:"control"`
}

// Prompt asks whether the other computer shows the same number.
type Prompt struct {
	Name     string `json:"name"`
	Number   string `json:"number"`
	Answered bool   `json:"answered"` // yes here, waiting for the other side
}

type PeerInfo struct {
	ID        link.ID `json:"id"`
	Name      string  `json:"name"`
	Connected bool    `json:"connected"`
}

type DeviceInfo struct {
	Device
	Shared bool `json:"shared"`
}

func (e *Engine) State() State {
	devices := e.plat.Devices()
	away, open := e.sw.Away(), e.Open()
	e.mu.Lock()
	defer e.mu.Unlock()
	s := State{
		Side: e.side, Name: e.plat.Name(), Connected: e.conn != nil, Host: e.cfg.Host, Pointer: e.cfg.Host,
		Problem: e.problem, Open: open, Clipboard: e.cfg.ShareClipboard,
		PointerSpeed: e.cfg.PointerSpeed, ScrollSpeed: e.cfg.ScrollSpeed,
		Command: e.cfg.Command, Option: e.cfg.Option, Control: e.cfg.Control,
		Peers: []PeerInfo{}, Address: e.cfg.MacAddress, Devices: []DeviceInfo{},
	}
	if away || e.cfg.Host != e.side && e.visiting {
		s.Pointer = other(e.cfg.Host)
	}
	for _, p := range e.cfg.Peers {
		s.Peers = append(s.Peers, PeerInfo{ID: p.ID, Name: p.Name, Connected: e.conn != nil && e.peer.ID == p.ID})
	}
	if e.conn != nil {
		s.Peer = e.peer.Name
	} else if n := len(e.cfg.Peers); n > 0 {
		s.Peer = e.cfg.Peers[n-1].Name
	}
	for _, d := range devices {
		s.Devices = append(s.Devices, DeviceInfo{Device: d, Shared: e.Shared(d.ID)})
	}
	if p := e.prompt; p != nil {
		s.Prompt = &Prompt{Name: p.name, Number: p.number, Answered: p.answered}
	}
	return s
}

// Config returns the current settings.
func (e *Engine) Config() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

func percent(v float64) int32 {
	if v < 0 {
		return -percent(-v)
	}
	return int32(v*100 + 0.5)
}

func flag(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

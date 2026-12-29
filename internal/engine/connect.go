package engine

import (
	"errors"
	"log"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"seam/internal/config"
	"seam/internal/link"
)

func itoa(n int) string { return strconv.Itoa(n) }

// ---- Mac

// openFor is how long new PCs may ask after "Connect a PC" is chosen.
const openFor = 5 * time.Minute

// Open reports whether a new PC may ask to pair: when asked for, or while there
// is no PC yet. Otherwise anyone on the network could keep bringing up prompts.
// On a PC it reports whether it is looking for a new Mac.
func (e *Engine) Open() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.side == config.PC {
		return e.prompt == nil && (len(e.cfg.Peers) == 0 || time.Now().Before(e.freshTill))
	}
	return e.prompt == nil &&
		(time.Now().Before(e.pairUntil) || len(e.cfg.Peers) == 0 && time.Now().After(e.quietTill))
}

// SetOpen starts or stops accepting new PCs.
func (e *Engine) SetOpen(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pairUntil = time.Time{}
	if on {
		e.pairUntil = time.Now().Add(openFor)
		time.AfterFunc(openFor, e.touch)
	}
	e.touch()
}

type gate struct{ *Engine }

func (g gate) Key(pc link.ID) ([]byte, bool) {
	p, ok := g.peerWith(pc)
	return p.Key, ok
}

func (e *Engine) peerWith(id link.ID) (config.Peer, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := slices.IndexFunc(e.cfg.Peers, func(p config.Peer) bool { return p.ID == id })
	if i < 0 {
		return config.Peer{}, false
	}
	return e.cfg.Peers[i], true
}

func (e *Engine) accept(ln net.Listener) {
	for {
		nc, err := ln.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			time.Sleep(time.Second)
			continue
		}
		go func() {
			c, id, pairing, err := link.Accept(nc, e.self(), gate{e})
			switch {
			case errors.Is(err, link.ErrOtherVersion):
				e.setProblem(link.ErrOtherVersion)
			case err != nil:
				log.Printf("%s: %v", nc.RemoteAddr(), err)
			case pairing != nil:
				e.pair(pairing, "")
			default:
				if p, ok := e.peerWith(id); ok {
					e.run(c, p)
				}
			}
		}()
	}
}

// ---- PC

func (e *Engine) dial() {
	for ; ; e.pause(time.Second) {
		e.mu.Lock()
		cfg, fresh := e.cfg, time.Now().Before(e.freshTill)
		e.mu.Unlock()
		if len(cfg.Peers) == 0 || fresh {
			e.findNew(cfg)
			continue
		}
		mac := cfg.Peers[len(cfg.Peers)-1]
		err := e.connect(mac, e.addressOf(mac, cfg))
		if errors.Is(err, link.ErrUnknown) {
			// Keep the old key until a new pairing succeeds: anyone on the
			// network could pretend to be a Mac that has forgotten us.
			e.mu.Lock()
			e.freshTill = time.Now().Add(openFor)
			e.mu.Unlock()
		}
		e.setProblem(err)
	}
}

// pause waits, but not when there is a reason to look again right away.
func (e *Engine) pause(d time.Duration) {
	select {
	case <-time.After(d):
	case <-e.rescan:
	}
}

func (e *Engine) addressOf(mac config.Peer, cfg config.Config) string {
	if cfg.MacAddress != "" {
		return net.JoinHostPort(cfg.MacAddress, itoa(cfg.Port))
	}
	for _, f := range link.Discover(cfg.Port, time.Second, func(f link.Found) bool { return f.ID == mac.ID }) {
		if f.ID == mac.ID {
			return f.Addr
		}
	}
	return mac.Address // some networks drop the search but allow connections
}

func (e *Engine) connect(mac config.Peer, addr string) error {
	nc, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return err
	}
	c, err := link.Connect(nc, e.cfg.ID, link.Peer{ID: mac.ID, Name: mac.Name, Key: mac.Key})
	if err != nil {
		return err
	}
	if mac.Address != addr {
		mac.Address = addr
		e.remember(mac)
	}
	e.run(c, mac)
	return nil
}

// findNew pairs with the first Mac that accepts new PCs.
func (e *Engine) findNew(cfg config.Config) {
	var macs []link.Found
	if cfg.MacAddress != "" {
		macs = []link.Found{{Addr: net.JoinHostPort(cfg.MacAddress, itoa(cfg.Port)), Open: true}}
	} else {
		macs = link.Discover(cfg.Port, time.Second, func(link.Found) bool { return false })
	}
	var last error
	for _, m := range macs {
		e.mu.Lock()
		skip := e.skip[m.ID]
		e.mu.Unlock()
		if skip {
			last = link.ErrDeclined
			continue
		}
		if !m.Open {
			last = link.ErrClosed
			continue
		}
		nc, err := net.DialTimeout("tcp", m.Addr, 3*time.Second)
		if err != nil {
			last = err
			continue
		}
		p, err := link.StartPairing(nc, e.self())
		if err != nil {
			last = err
			continue
		}
		if err := e.pair(p, m.Addr); err != nil {
			e.mu.Lock()
			e.skip[m.ID] = true // until the person looks again
			e.mu.Unlock()
		}
		return
	}
	e.setProblem(last)
}

// Rescan looks for a Mac again, including ones that were declined. With fresh
// it looks for a new one for a while even if this PC has a Mac already; without,
// that ends.
func (e *Engine) Rescan(fresh bool) {
	e.mu.Lock()
	clear(e.skip)
	e.freshTill = time.Time{}
	if fresh {
		e.freshTill = time.Now().Add(openFor)
		time.AfterFunc(openFor, e.touch)
		if e.conn != nil {
			e.conn.Close()
		}
	}
	e.mu.Unlock()
	select {
	case e.rescan <- struct{}{}:
	default:
	}
	e.touch()
}

// SetAddress says where the Mac is, for networks where it is not found. An empty
// address goes back to looking for it.
func (e *Engine) SetAddress(addr string) {
	e.mu.Lock()
	e.cfg.MacAddress = strings.TrimSpace(addr)
	e.save()
	e.mu.Unlock()
	e.Rescan(false)
}

// ---- Both

// pair shows the number and stores the other computer if both people agree.
func (e *Engine) pair(p *link.Pairing, addr string) error {
	pr := &prompt{name: p.Peer.Name, number: p.Number, decide: make(chan bool, 1)}
	e.mu.Lock()
	if e.prompt != nil { // two asked at the same moment
		e.mu.Unlock()
		no := make(chan bool, 1)
		no <- false
		return p.Finish(no)
	}
	e.prompt, e.problem = pr, NoProblem
	e.mu.Unlock()
	e.touch()

	err := p.Finish(pr.decide)
	e.mu.Lock()
	e.prompt = nil
	e.pairUntil = time.Time{}
	if err != nil {
		e.quietTill = time.Now().Add(20 * time.Second)
		time.AfterFunc(20*time.Second, e.touch)
	} else {
		e.freshTill = time.Time{}
	}
	e.mu.Unlock()
	if err == nil {
		e.remember(config.Peer{ID: p.Peer.ID, Name: p.Peer.Name, Key: p.Peer.Key, Address: addr})
		log.Printf("paired with %s", p.Peer.Name)
	} else {
		log.Printf("pairing with %s: %v", p.Peer.Name, err)
	}
	e.touch()
	return err
}

// Answer settles the prompt with that number. Naming the number means a click
// cannot land on a different prompt that just replaced it.
func (e *Engine) Answer(number string, yes bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.prompt; p != nil && p.number == number && !p.answered {
		p.answered = true
		p.decide <- yes
		e.touch()
	}
}

func (e *Engine) remember(p config.Peer) {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := slices.DeleteFunc(slices.Clone(e.cfg.Peers), func(o config.Peer) bool { return o.ID == p.ID })
	if e.side == config.PC {
		list = nil // a PC has one Mac
	}
	e.cfg.Peers = append(list, p)
	e.save()
	e.touch()
}

func (e *Engine) setProblem(err error) {
	p := NoProblem
	switch {
	case errors.Is(err, link.ErrOtherVersion):
		p = ProblemVersion
	case errors.Is(err, link.ErrClosed):
		p = ProblemClosed
	case errors.Is(err, link.ErrDeclined):
		p = ProblemNo
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.problem != p {
		e.problem = p
		log.Printf("problem: %v", err)
		e.touch()
	}
}

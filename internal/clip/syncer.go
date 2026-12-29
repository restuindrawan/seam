// Package clip keeps the clipboards of the two computers the same.
package clip

import (
	"crypto/sha256"
	"errors"
	"log"
	"sync"
	"time"

	"seam/internal/link"
)

// Board is this computer's clipboard. All methods run on one goroutine.
type Board interface {
	// Count changes whenever the contents change.
	Count() int64
	// Read reports ok = false when there is nothing to share, and an error when
	// it is worth trying again, such as another program using the clipboard.
	Read() (c link.Clip, ok bool, err error)
	Write(link.Clip) error
}

const (
	pollEvery = 50 * time.Millisecond // neither system announces changes simply
	maxTries  = 40                    // two seconds
)

// ErrEmpty is what Read returns for an empty clipboard. Mac apps clear it first
// and fill it afterwards, and only the clearing counts as a change.
var ErrEmpty = errors.New("the clipboard is empty")

// Syncer sends local copies to the other computer and applies its copies here.
// A nil Syncer is valid and does nothing: clipboard sharing is off.
type Syncer struct {
	board    Board
	incoming chan link.Clip

	mu   sync.Mutex
	send func(link.Clip) // nil while not connected
	off  bool

	// Used only by Run.
	seen    int64 // last change dealt with
	current int64 // change being looked at
	tries   int
	last    [32]byte // fingerprint of what both sides have
}

func NewSyncer(b Board) *Syncer {
	return &Syncer{board: b, incoming: make(chan link.Clip, 1)}
}

func (s *Syncer) Attach(send func(link.Clip)) {
	if s != nil {
		s.mu.Lock()
		s.send = send
		s.mu.Unlock()
	}
}

func (s *Syncer) Detach() { s.Attach(nil) }

// SetSharing turns sharing off and on. Unlike copies made while disconnected,
// what is copied while it is off is never sent.
func (s *Syncer) SetSharing(on bool) {
	if s != nil {
		s.mu.Lock()
		s.off = !on
		s.mu.Unlock()
	}
}

func (s *Syncer) sharing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.off
}

// Receive takes a copy made on the other computer. It never blocks: if an
// earlier one is still waiting to be applied, the newer one replaces it.
func (s *Syncer) Receive(c link.Clip) {
	if s == nil {
		return
	}
	select {
	case <-s.incoming:
	default:
	}
	select {
	case s.incoming <- c:
	default:
	}
}

// Run never returns. What was on the clipboard before it started stays private.
func (s *Syncer) Run() {
	s.seen = s.board.Count()
	s.current = s.seen
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		select {
		case c := <-s.incoming:
			if s.sharing() {
				s.apply(c)
			}
		case <-tick.C:
			s.poll()
		}
	}
}

func (s *Syncer) apply(c link.Clip) {
	var err error
	for range maxTries {
		if err = s.board.Write(c); err == nil {
			s.seen, s.last = s.board.Count(), fingerprint(c)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	log.Printf("could not put the other computer's copy on the clipboard: %v", err)
}

func (s *Syncer) poll() {
	s.mu.Lock()
	send := s.send
	s.mu.Unlock()
	n := s.board.Count()
	if !s.sharing() {
		s.seen, s.current = n, n
		return
	}
	if send == nil || n == s.seen {
		return // a copy made while disconnected is sent on reconnecting
	}
	if n != s.current {
		// Give the app until the next look to finish. Besides the contents, it
		// may still have to add the mark that says they are private.
		s.current, s.tries = n, 0
		return
	}
	c, ok, err := s.board.Read()
	if err != nil {
		if s.tries++; s.tries < maxTries {
			return
		}
		if !errors.Is(err, ErrEmpty) {
			log.Printf("could not read the clipboard: %v", err)
		}
	}
	s.seen = n
	if err != nil || !ok || len(c.Data) == 0 {
		return
	}
	if len(c.Data) > link.MaxClip {
		log.Printf("not sharing a copy of %d MB; the limit is %d MB", len(c.Data)>>20, link.MaxClip>>20)
		return
	}
	// Writing a copy can itself look like a new one; do not send it back.
	if f := fingerprint(c); f != s.last {
		s.last = f
		send(c)
	}
}

func fingerprint(c link.Clip) [32]byte {
	return sha256.Sum256(append([]byte{byte(c.Kind)}, c.Data...))
}

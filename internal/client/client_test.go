package client

import (
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"seam/internal/clip"
	"seam/internal/link"
)

type recorder struct {
	mu   sync.Mutex
	keys []int32
	ups  []int32
	btns []int32
}

func (*recorder) Screen() (int32, int32) { return 800, 600 }
func (*recorder) Enter()                 {}
func (*recorder) Move(x, y int32)        {}
func (*recorder) Wheel(dx, dy int32)     {}
func (r *recorder) Button(b int32, down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !down {
		r.btns = append(r.btns, b)
	}
}
func (r *recorder) Key(s int32, down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if down {
		r.keys = append(r.keys, s)
	} else {
		r.ups = append(r.ups, s)
	}
}

func TestLostConnectionReleasesEverything(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		nc, _ := ln.Accept()
		c, err := link.Accept(nc, "x")
		if err != nil {
			t.Error(err)
			return
		}
		if m, _ := c.Receive(); m != (link.Msg{Type: link.Screen, A: 800, B: 600}) {
			t.Errorf("first message %v", m)
		}
		c.Send(link.Msg{Type: link.Key, A: 0x1D, B: 1})
		c.Send(link.Msg{Type: link.Key, A: 0x2E, B: 1})
		c.Send(link.Msg{Type: link.Key, A: 0x2E, B: 0})
		c.Send(link.Msg{Type: link.Button, A: 0, B: 1})
		time.Sleep(100 * time.Millisecond)
		c.Close()
	}()
	r := &recorder{}
	if err := Run(ln.Addr().String(), "x", r, nil, func() {}); err == nil {
		t.Fatal("expected the connection to end")
	}
	if !reflect.DeepEqual(r.keys, []int32{0x1D, 0x2E}) ||
		!reflect.DeepEqual(r.ups, []int32{0x2E, 0x1D}) ||
		!reflect.DeepEqual(r.btns, []int32{0}) {
		t.Fatalf("down %v, up %v, buttons up %v", r.keys, r.ups, r.btns)
	}
}

type board struct {
	mu sync.Mutex
	n  int64
	c  link.Clip
}

func (b *board) Count() int64 { b.mu.Lock(); defer b.mu.Unlock(); return b.n }
func (b *board) Read() (link.Clip, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.c, true, nil
}
func (b *board) Write(c link.Clip) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n, b.c = b.n+1, c
	return nil
}

func TestClipboardBothWays(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	pc := &board{}
	cb := clip.NewSyncer(pc)
	go cb.Run()
	go Run(ln.Addr().String(), "x", &recorder{}, cb, func() {})

	nc, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	mac, err := link.Accept(nc, "x")
	if err != nil {
		t.Fatal(err)
	}
	defer mac.Close()
	fromPC := make(chan string, 1)
	mac.OnClip = func(c link.Clip) { fromPC <- string(c.Data) }
	go func() {
		for {
			if _, err := mac.Receive(); err != nil {
				return
			}
		}
	}()

	mac.SendClip(link.Clip{Kind: link.ClipText, Data: []byte("from the Mac")})
	for start := time.Now(); pc.Count() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 2*time.Second {
			t.Fatal("the Mac's copy never arrived")
		}
	}
	if c, _, _ := pc.Read(); string(c.Data) != "from the Mac" {
		t.Fatalf("got %q", c.Data)
	}
	pc.Write(link.Clip{Kind: link.ClipText, Data: []byte("from the PC")})
	select {
	case s := <-fromPC:
		if s != "from the PC" {
			t.Fatalf("got %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the PC's copy never arrived")
	}
}

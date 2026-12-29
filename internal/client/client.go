// Package client is the PC side: it receives input and hands it to an Injector.
package client

import (
	"net"
	"time"

	"seam/internal/clip"
	"seam/internal/link"
)

// Injector performs input on this computer.
type Injector interface {
	Screen() (w, h int32)
	Enter()
	Move(x, y int32) // 0..65535 across the desktop
	Button(b int32, down bool)
	Wheel(dx, dy int32)
	Key(scan int32, down bool)
}

// Run serves one connection until it ends. cb may be nil. It always releases whatever was
// held, so a dropped connection cannot leave a key or button stuck.
func Run(addr, code string, inj Injector, cb *clip.Syncer, connected func()) error {
	nc, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		return err
	}
	c, err := link.Connect(nc, code)
	if err != nil {
		return err
	}
	defer c.Close()
	c.OnClip = cb.Receive
	cb.Attach(c.SendClip)
	defer cb.Detach()
	connected()

	stop := make(chan struct{})
	defer close(stop)
	go reportScreen(c, inj, stop)

	keys, buttons := map[int32]bool{}, map[int32]bool{}
	release := func() {
		for k := range keys {
			inj.Key(k, false)
		}
		for b := range buttons {
			inj.Button(b, false)
		}
		clear(keys)
		clear(buttons)
	}
	defer release()

	for {
		m, err := c.Receive()
		if err != nil {
			return err
		}
		down := m.B != 0
		switch m.Type {
		case link.Enter:
			inj.Enter()
		case link.Leave:
			release()
		case link.Move:
			inj.Move(m.A, m.B)
		case link.Wheel:
			inj.Wheel(m.A, m.B)
		case link.Button:
			hold(buttons, m.A, down)
			inj.Button(m.A, down)
		case link.Key:
			hold(keys, m.A, down)
			inj.Key(m.A, down)
		}
	}
}

func hold(m map[int32]bool, k int32, down bool) {
	if down {
		m[k] = true
	} else {
		delete(m, k)
	}
}

// reportScreen tells the Mac the desktop size, and again whenever it changes.
func reportScreen(c *link.Conn, inj Injector, stop <-chan struct{}) {
	var lastW, lastH int32
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if w, h := inj.Screen(); w != lastW || h != lastH {
			lastW, lastH = w, h
			c.Send(link.Msg{Type: link.Screen, A: w, B: h})
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

package engine

import "seam/internal/link"

// guest performs input from the other computer and remembers what is held, so
// that a lost connection cannot leave a key or button stuck.
type guest struct {
	in            Injector
	keys, buttons map[int32]bool
}

func newGuest(in Injector) *guest {
	return &guest{in: in, keys: map[int32]bool{}, buttons: map[int32]bool{}}
}

func (g *guest) handle(m link.Msg) {
	down := m.B != 0
	switch m.Type {
	case link.Enter:
		g.in.Enter()
	case link.Leave:
		g.release()
		g.in.Leave()
	case link.Move:
		g.in.Move(max(0, min(m.A, 65535)), max(0, min(m.B, 65535)))
	case link.Wheel:
		g.in.Wheel(m.A, m.B)
	case link.Button:
		hold(g.buttons, m.A, down)
		g.in.Button(m.A, down)
	case link.Key:
		hold(g.keys, m.A, down)
		g.in.Key(m.A, down)
	}
}

func (g *guest) release() {
	for k := range g.keys {
		g.in.Key(k, false)
	}
	for b := range g.buttons {
		g.in.Button(b, false)
	}
	clear(g.keys)
	clear(g.buttons)
}

func hold(m map[int32]bool, k int32, down bool) {
	if down {
		m[k] = true
	} else {
		delete(m, k)
	}
}

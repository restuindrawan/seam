// Seam for Mac: shares this Mac's keyboard and mouse with the PC on its right.
package main

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework Carbon
#include "mac.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"net"
	"runtime"
	"sync"
	"time"

	"seam/internal/clip"
	"seam/internal/config"
	"seam/internal/core"
	"seam/internal/link"
)

// AppKit only works on the main thread.
func init() { runtime.LockOSThread() }

var sw *core.Switcher

type mac struct{}

func (mac) Capture()              { C.mac_capture() }
func (mac) Release(at core.Point) { C.mac_release(C.double(at.X), C.double(at.Y)) }

//export goEvent
func goEvent(e *C.seam_event) C.int {
	var drop bool
	down := e.down != 0
	switch e.kind {
	case C.KIND_MOVE:
		drop = sw.Move(core.Point{X: float64(e.x), Y: float64(e.y)}, float64(e.dx), float64(e.dy))
	case C.KIND_BUTTON:
		drop = sw.Button(int(e.code), down)
	case C.KIND_WHEEL:
		drop = sw.Wheel(float64(e.dx), float64(e.dy), e.pixels != 0)
	case C.KIND_KEY:
		drop = sw.Key(int(e.code), down, uint64(e.flags))
	case C.KIND_MODIFIER:
		drop = sw.Modifier(int(e.code), uint64(e.flags))
	}
	if drop {
		return 1
	}
	return 0
}

func main() {
	cfg, err := config.Load(config.Config{
		PointerSpeed: 1, ScrollSpeed: 1, Command: "ctrl", Option: "alt", Control: "win",
		ShareClipboard: true,
	})
	if err != nil {
		log.Fatalf("reading settings: %v", err)
	}
	if cfg.Code == "" {
		cfg.Code = link.NewCode()
		if err := config.Save(cfg); err != nil {
			log.Fatalf("saving settings: %v", err)
		}
	}
	if cfg.Code, err = link.ParseCode(cfg.Code); err != nil {
		log.Fatalf("settings: %v", err)
	}
	sw, err = core.New(mac{}, core.Options{
		PointerSpeed: cfg.PointerSpeed, ScrollSpeed: cfg.ScrollSpeed,
		Command: cfg.Command, Option: cfg.Option, Control: cfg.Control,
	})
	if err != nil {
		log.Fatalf("settings: %v", err)
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", cfg.Port))
	if err != nil {
		log.Fatalf("Seam may already be running: %v", err)
	}
	log.Printf("pairing code %s, port %d", cfg.Code, cfg.Port)

	if cfg.ShareClipboard {
		cb = clip.NewSyncer(pasteboard{})
		go cb.Run()
	}
	go serve(ln, cfg.Code)
	go func() { log.Printf("automatic discovery stopped: %v", link.Announce(cfg.Port)) }()
	go watch()
	C.mac_run_app(C.CString(cfg.Code))
}

var (
	pcMu sync.Mutex
	pc   *link.Conn
	cb   *clip.Syncer // nil when clipboard sharing is off
)

func serve(ln net.Listener, code string) {
	for {
		nc, err := ln.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			time.Sleep(time.Second)
			continue
		}
		go serveOne(nc, code)
	}
}

// serveOne runs one PC connection. A newer PC replaces the current one, which
// is what should happen when a PC reconnects before the old link timed out.
func serveOne(nc net.Conn, code string) {
	c, err := link.Accept(nc, code)
	if err != nil {
		if errors.Is(err, link.ErrBadCode) {
			log.Printf("%s tried a wrong pairing code", nc.RemoteAddr())
		}
		return
	}
	pcMu.Lock()
	if pc != nil {
		pc.Close()
	}
	pc = c
	sw.Attach(c.Send)
	c.OnClip = cb.Receive
	cb.Attach(c.SendClip)
	pcMu.Unlock()
	log.Printf("PC connected from %s", c.RemoteAddr())

	for {
		m, err := c.Receive()
		if err != nil {
			break
		}
		pcMu.Lock()
		if pc == c && m.Type == link.Screen {
			sw.SetPCScreen(m.A, m.B)
		}
		pcMu.Unlock()
	}

	pcMu.Lock()
	defer pcMu.Unlock()
	if pc == c {
		pc = nil
		sw.Detach()
		cb.Detach()
		log.Print("PC disconnected")
	}
}

// watch starts input capture once macOS allows it and keeps the menu current.
func watch() {
	tapping := false
	C.mac_trusted(1)
	for ; ; time.Sleep(250 * time.Millisecond) {
		if !tapping && C.mac_trusted(0) != 0 {
			tapping = C.mac_start_tap() != 0
		}
		sw.SetDisplays(displays())

		text, symbol := "Waiting for the PC", "rectangle.split.2x1"
		connected, onPC := sw.State()
		switch {
		case !tapping:
			text, symbol = "Needs Accessibility permission", "exclamationmark.triangle"
		case onPC && C.mac_secure_input() != 0:
			// macOS hides typing from every app while a password field is
			// active, so keys would land on the Mac instead of the PC.
			text, symbol = "A Mac password field is keeping the keyboard", "exclamationmark.triangle"
		case onPC:
			text, symbol = "Controlling the PC", "rectangle.righthalf.filled"
		case connected:
			text, symbol = "PC connected", "rectangle.lefthalf.filled"
		}
		setStatus(text, symbol)
		C.mac_set_clip_blocked(C.int(flag(clipBlocked.Load())))
	}
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

func displays() []core.Rect {
	var b [16 * 4]C.double
	n := int(C.mac_displays(&b[0], 16))
	out := make([]core.Rect, n)
	for i := range out {
		r := b[i*4:]
		out[i] = core.Rect{X: float64(r[0]), Y: float64(r[1]), W: float64(r[2]), H: float64(r[3])}
	}
	return out
}

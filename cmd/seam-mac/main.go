// Command seam-mac is the part of Seam for Mac that is written in Go. It is
// built as a library; the Swift code in /app starts it and shows its state.
package main

/*
#include <stdlib.h>
#include "mac.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"seam/internal/config"
	"seam/internal/core"
	"seam/internal/engine"
	"seam/internal/link"
)

func main() {} // never runs in a library

var (
	eng     *engine.Engine
	me      *mac
	tapping atomic.Bool
	secure  atomic.Bool
)

// SeamStart begins listening. changed is called, from any thread, whenever
// SeamStateJSON would return something new. It returns an error message to free, or
// NULL.
//
//export SeamStart
func SeamStart(changed C.seam_changed) *C.char {
	if home, err := os.UserHomeDir(); err == nil {
		if f, err := os.Create(filepath.Join(home, "Library", "Logs", "Seam.log")); err == nil {
			log.SetOutput(f)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return C.CString(fmt.Sprintf("Seam could not read its settings: %v", err))
	}
	me = newMac()
	me.setModifiers(cfg.Command, cfg.Option, cfg.Control)
	eng = engine.New(config.Mac, cfg, me, pasteboard{}, func() { C.seam_call(changed) })
	eng.Switcher().SetKeys(me.keys.Load().ToPC)
	if err := eng.Start(); err != nil {
		return C.CString(fmt.Sprintf("Seam may already be running. (%v)", err))
	}
	go watch(func() { C.seam_call(changed) })
	return nil
}

// watch notices what macOS does not announce: permission being granted, a
// password field taking the keyboard, displays and devices coming and going.
func watch(changed func()) {
	blocked := false
	for i := 0; ; i++ {
		again := false
		if ok := C.mac_trusted(0) != 0; ok != tapping.Load() {
			if ok && C.mac_start_tap() == 0 {
				ok = false
			}
			if !ok {
				eng.Switcher().Reset() // nothing reaches the PC any more
			}
			again = tapping.Swap(ok) != ok
		}
		if tapping.Load() {
			C.mac_check()
		}
		if s := C.mac_secure_input() != 0 && eng.Switcher().Away(); secure.Swap(s) != s {
			again = true
		}
		if b := clipBlocked.Load(); b != blocked {
			blocked, again = b, true
		}
		if i%4 == 0 && me.refresh() {
			again = true
		}
		if again {
			changed()
		}
		time.Sleep(500 * time.Millisecond)
	}
}

type state struct {
	engine.State
	Permission  bool `json:"permission"`  // may use the keyboard and mouse
	SecureInput bool `json:"secureInput"` // a password field keeps the keyboard here
	ClipBlocked bool `json:"clipBlocked"` // may not read the clipboard
}

// SeamStateJSON returns the current state as JSON, to free.
//
//export SeamStateJSON
func SeamStateJSON() *C.char {
	b, err := json.Marshal(state{eng.State(), tapping.Load(), secure.Load(), clipBlocked.Load()})
	if err != nil {
		log.Printf("state: %v", err)
	}
	return C.CString(string(b))
}

// SeamSet changes one thing. Unknown keys are ignored.
//
//export SeamSet
func SeamSet(ckey, cvalue *C.char) {
	key, value := C.GoString(ckey), C.GoString(cvalue)
	on := value == "true"
	number := func(f func(float64)) {
		if v, err := strconv.ParseFloat(value, 64); err == nil {
			f(v)
		}
	}
	switch key {
	case "host":
		eng.SetHost(config.Host(value))
	case "pointerSpeed":
		number(eng.SetPointerSpeed)
	case "scrollSpeed":
		number(eng.SetScrollSpeed)
	case "clipboard":
		eng.SetClipboard(on)
	case "shareDevice":
		eng.SetDevice(value, true)
	case "keepDevice":
		eng.SetDevice(value, false)
	case "modifiers": // command, option, control
		if m := strings.Split(value, ","); len(m) == 3 {
			if _, err := core.NewKeymap(m[0], m[1], m[2]); err == nil {
				eng.SetModifiers(m[0], m[1], m[2])
				me.setModifiers(m[0], m[1], m[2])
				eng.Switcher().SetKeys(me.keys.Load().ToPC)
			}
		}
	case "accept":
		eng.Answer(value, true)
	case "decline":
		eng.Answer(value, false)
	case "open":
		eng.SetOpen(on)
	case "forget":
		var id link.ID
		if id.UnmarshalText([]byte(value)) == nil {
			eng.Forget(id)
		}
	case "askPermission":
		C.mac_trusted(1)
	}
}

var saidLoose atomic.Int64 // when, to say it once and not for every movement

// goLoose notes that the Mac's pointer was moving along with the PC's.
//
//export goLoose
func goLoose() {
	if t := time.Now().Unix(); t-saidLoose.Swap(t) > 10 {
		log.Print("macOS let go of the pointer while it was on the PC; holding it again")
	}
}

// goMissed runs when macOS has kept input from Seam for a moment.
//
//export goMissed
func goMissed() {
	log.Print("macOS stopped reporting input for a moment")
	eng.Switcher().LetGo()
}

// goEvent handles one input event and reports whether the Mac should drop it.
//
//export goEvent
func goEvent(e *C.seam_event) C.int {
	sw := eng.Switcher()
	down := e.down != 0
	code, flags := int(e.code), uint64(e.flags)
	shared := eng.Shared(me.deviceOf(uint64(e.sender)))
	var drop bool
	switch e.kind {
	case C.KIND_MOVE:
		at := core.Point{X: float64(e.x), Y: float64(e.y)}
		drop = sw.Move(at, at, float64(e.dx), float64(e.dy), shared)
	case C.KIND_BUTTON:
		drop = sw.Button(code, down, shared)
	case C.KIND_WHEEL:
		// One Windows notch is 120 units, 3 lines, and about 100 pixels in
		// browsers. Windows counts rightwards, macOS leftwards.
		unit := 40.0
		if e.pixels != 0 {
			unit = 1.2
		}
		drop = sw.Wheel(-float64(e.dx)*unit, float64(e.dy)*unit, shared)
	case C.KIND_KEY:
		drop = down && sw.Switch(core.MacDirection(code, flags)) || sw.Key(code, down, shared)
	case C.KIND_MODIFIER:
		if core.IsCapsLock(code) { // macOS reports one change per press
			drop = sw.Key(code, true, shared)
			sw.Key(code, false, shared)
		} else if held, known := core.MacModifier(code, flags); known {
			drop = sw.Modifier(code, held, shared)
		}
	}
	return C.int(flag(drop))
}

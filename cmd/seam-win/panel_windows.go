package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"

	"seam/internal/config"
	"seam/internal/engine"
)

const downloads = "https://github.com/restuindrawan/seam/releases"

// panel is Seam's window, seen from Seam. The window is a process of its own:
// drawing it takes a browser engine, and whatever goes wrong there must not stop
// the keyboard and mouse. It also gives all the memory back when it is closed.
type panel struct {
	process *os.Process // nil while there is no window
	states  chan []byte // the latest state on its way to the window
	front   int         // goes up when the window should come to the front
	shown   bool
	crashes int
	broken  bool // it cannot be shown: the menu and a plain question take over
}

// panelState is what the window shows.
type panelState struct {
	engine.State
	Version string `json:"version"`
	Startup bool   `json:"startup"`
	Admin   bool   `json:"admin"`
	Front   int    `json:"front"`
}

// choice is what someone did in the window.
type choice struct {
	Do    string `json:"do"`
	Value string `json:"value"`
}

// open shows the window, or brings it to the front.
func (t *tray) open() {
	p := &t.panel
	if p.broken {
		return
	}
	p.front++
	if p.process == nil {
		if err := t.startPanel(); err != nil {
			t.panelGone(err)
			return
		}
	}
	procAllowSetActive.Call(uintptr(p.process.Pid))
	t.tellPanel()
}

func (t *tray) startPanel() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "-window")
	cmd.Stderr = log.Writer()
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	done, err := asPerson(cmd)
	defer done()
	if err != nil {
		log.Printf("the window runs as administrator too: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	states := make(chan []byte, 1)
	t.panel.process, t.panel.states, t.panel.shown = cmd.Process, states, false
	go func() { // so that a window that hangs does not make Seam wait
		for s := range states {
			if _, err := in.Write(append(s, '\n')); err != nil {
				return
			}
		}
	}()
	go func() {
		for lines := bufio.NewScanner(out); lines.Scan(); {
			var c choice
			if json.Unmarshal(lines.Bytes(), &c) == nil {
				t.later(func() { t.chosen(c) })
			}
		}
		err := cmd.Wait()
		t.later(func() { t.panelGone(err) })
	}()
	return nil
}

func (t *tray) tellPanel() {
	p := &t.panel
	if p.process == nil {
		return
	}
	s, err := json.Marshal(panelState{t.eng.State(), version, t.startsAtSignIn(), t.task.exists != t.switching, p.front})
	if err != nil {
		log.Printf("window: %v", err)
		return
	}
	select {
	case <-p.states: // never seen, and now out of date
	default:
	}
	p.states <- s
}

// panelGone is for when the window has been closed, or could not be shown.
func (t *tray) panelGone(err error) {
	p := &t.panel
	if p.states != nil {
		close(p.states)
	}
	p.process, p.states = nil, nil
	prompt := t.eng.State().Prompt
	if err == nil {
		if prompt != nil {
			t.eng.Answer(prompt.Number, false) // ignored if it has been answered
		}
		return
	}
	log.Printf("the window ended: %v", err)
	p.crashes++
	if p.shown && p.crashes < 3 {
		if prompt != nil {
			t.open()
		}
		return
	}
	p.broken = true
	if prompt != nil {
		t.ask(prompt)
	} else {
		t.notify("Seam’s window cannot be shown", "Click the icon next to the clock for the settings.")
	}
}

func (t *tray) chosen(c choice) {
	on := c.Value == "true"
	switch c.Do {
	case "ready":
		t.panel.shown = true
	case "yes", "no":
		t.eng.Answer(c.Value, c.Do == "yes")
	case "host":
		t.eng.SetHost(config.Host(c.Value))
	case "pointerSpeed", "scrollSpeed":
		v, err := strconv.ParseFloat(c.Value, 64)
		if err != nil {
			return
		}
		if c.Do == "pointerSpeed" {
			t.eng.SetPointerSpeed(v)
		} else {
			t.eng.SetScrollSpeed(v)
		}
	case "clipboard":
		t.eng.SetClipboard(on)
	case "share", "keep":
		t.eng.SetDevice(c.Value, c.Do == "share")
	case "startup":
		t.setStartup(on)
	case "admin":
		t.setAdmin(on)
	case "another":
		t.eng.Rescan(true)
	case "search", "stop":
		t.eng.Rescan(false)
	case "address":
		t.eng.SetAddress(c.Value)
	case "forget":
		for _, p := range t.eng.State().Peers {
			t.eng.Forget(p.ID)
		}
	case "download":
		shellOpen(downloads)
	case "log":
		shellOpen(logPath())
	case "quit":
		procDestroyWindow.Call(t.hwnd)
		return
	}
	// The window already shows the choice as made. If it was not, for example
	// because the Mac just went away, this corrects it.
	time.AfterFunc(500*time.Millisecond, func() { post(t.hwnd, msgChanged, 0, 0) })
}

func shellOpen(what string) {
	if isAdmin() {
		dir, err := win.GetWindowsDirectory()
		c := exec.Command(filepath.Join(dir, "explorer.exe"), what)
		done, e := asPerson(c)
		defer done()
		if err = errors.Join(err, e); err == nil {
			err = c.Start()
		}
		if err != nil {
			log.Printf("open %s: %v", what, err)
		}
		return
	}
	const normal = 1
	procShellExecute.Call(0, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide(what))), 0, 0, normal)
}

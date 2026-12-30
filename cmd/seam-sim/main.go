// seam-sim plays the other computer: it pairs and connects like the real thing
// but prints input instead of performing it, and moves the pointer across on
// request. It is for trying one side of Seam without the other.
package main

import (
	"bufio"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"seam/internal/config"
	"seam/internal/core"
	"seam/internal/engine"
	"seam/internal/link"
)

type sim struct{ name string }

func (s sim) Name() string           { return s.name }
func (sim) Displays() []core.Rect    { return []core.Rect{{W: 1720, H: 1440}} }
func (sim) Devices() []engine.Device { return nil }
func (sim) Host(on bool)             { log.Printf("host %v", on) }
func (sim) Capture()                 { log.Print("capture") }
func (sim) Release(at core.Point)    { log.Printf("release %.0f,%.0f", at.X, at.Y) }
func (sim) Enter()                   { log.Print("enter") }
func (sim) Leave()                   { log.Print("leave") }
func (sim) Move(x, y int32)          { log.Printf("move %d,%d", x*1720/65536, y*1440/65536) }
func (sim) Button(b int32, d bool)   { log.Printf("button %d down=%v", b, d) }
func (sim) Wheel(dx, dy int32)       { log.Printf("wheel %d,%d", dx, dy) }
func (sim) Key(s int32, d bool)      { log.Printf("key %#x down=%v", s, d) }

// board prints what is copied. "copy TEXT" on the input puts something on it.
type board struct {
	n    int64
	text string
}

func (b *board) Count() int64 { return b.n }
func (b *board) Read() (link.Clip, bool, error) {
	return link.Clip{Kind: link.ClipText, Data: []byte(b.text)}, true, nil
}
func (b *board) Write(c link.Clip) error {
	log.Printf("clipboard kind %d, %d bytes", c.Kind, len(c.Data))
	return nil
}

func main() {
	as := flag.String("as", "pc", "mac or pc")
	name := flag.String("name", "Simulated computer", "name to show")
	dir := flag.String("dir", "", "folder for settings (required, never the real one)")
	port := flag.Int("port", link.DefaultPort, "port")
	addr := flag.String("mac", "", "address of the Mac; found automatically if empty")
	yes := flag.Bool("yes", false, "accept pairing without asking")
	flag.Parse()
	log.SetFlags(log.Lmicroseconds)
	if *dir == "" {
		log.Fatal("-dir is required")
	}
	config.Path = func() (string, error) { return filepath.Join(*dir, "config.json"), nil }
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	cfg.Port, cfg.MacAddress = *port, *addr

	var e *engine.Engine
	b := &board{}
	last := ""
	e = engine.New(config.Host(*as), cfg, sim{*name}, b, func() {
		s := e.State()
		if p := s.Prompt; p != nil && p.Number != last {
			last = p.Number
			log.Printf("pair with %s? %s", p.Name, p.Number)
			if *yes {
				e.Answer(p.Number, true)
			}
		}
		log.Printf("state connected=%v pointer=%v host=%s problem=%q open=%v clipboard=%v", s.Connected, s.Pointer, s.Host, s.Problem, s.Open, s.Clipboard)
	})
	if err := e.Start(); err != nil {
		log.Fatal(err)
	}
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		cmd, arg, _ := strings.Cut(in.Text(), " ")
		f := strings.Fields(arg)
		num := func(i int) int {
			if i >= len(f) {
				return 0
			}
			n, _ := strconv.Atoi(f[i])
			return n
		}
		switch cmd {
		case "yes", "no":
			e.Answer(last, cmd == "yes")
		case "host":
			e.SetHost(config.Host(arg))
		case "go": // the keyboard shortcut
			e.Switcher().Switch(map[string]core.Direction{"mac": core.ToMac, "pc": core.ToPC}[arg])
		case "move":
			e.Switcher().Move(core.Point{}, core.Point{}, float64(num(0)), float64(num(1)), true)
		case "button":
			e.Switcher().Button(num(0), num(1) == 1, true)
		case "wheel":
			e.Switcher().Wheel(float64(num(0)), float64(num(1)), true)
		case "key":
			e.Switcher().Key(num(0), num(1) == 1, true)
		case "copy":
			b.text = arg
			b.n++
		case "quit":
			return
		}
	}
	select {}
}

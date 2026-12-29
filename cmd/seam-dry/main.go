// seam-dry stands in for the PC: it connects like the Windows program but
// prints input instead of performing it. Useful for testing the Mac side.
package main

import (
	"flag"
	"log"
	"time"

	"seam/internal/client"
	"seam/internal/clip"
	"seam/internal/link"
)

type printer struct{ w, h int32 }

func (p printer) Screen() (int32, int32) { return p.w, p.h }
func (printer) Enter()                   { log.Print("enter") }
func (p printer) Move(x, y int32)        { log.Printf("move %d,%d", x*p.w/65536, y*p.h/65536) }
func (printer) Button(b int32, d bool)   { log.Printf("button %d down=%v", b, d) }
func (printer) Wheel(dx, dy int32)       { log.Printf("wheel %d,%d", dx, dy) }
func (printer) Key(s int32, d bool)      { log.Printf("key %#x down=%v", s, d) }

// board reports what the Mac copies without showing it.
type board struct{}

func (board) Count() int64                   { return 0 }
func (board) Read() (link.Clip, bool, error) { return link.Clip{}, false, nil }
func (board) Write(c link.Clip) error {
	log.Printf("clipboard kind %d, %d bytes", c.Kind, len(c.Data))
	return nil
}

func main() {
	mac := flag.String("mac", "127.0.0.1:47800", "address of the Mac")
	code := flag.String("code", "", "pairing code")
	run := flag.Duration("for", 0, "stop after this long (0 = never)")
	flag.Parse()
	log.SetFlags(log.Lmicroseconds)
	if *run > 0 {
		time.AfterFunc(*run, func() { log.Fatal("time is up") })
	}
	cb := clip.NewSyncer(board{})
	go cb.Run()
	log.Fatal(client.Run(*mac, *code, printer{1720, 1440}, cb, func() { log.Print("connected") }))
}

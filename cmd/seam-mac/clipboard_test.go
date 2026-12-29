package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"

	"seam/internal/clip"
	"seam/internal/link"
)

// Tests use private pasteboards, never the one the person is using.
func private(t *testing.T) pasteboard {
	return pasteboard{fmt.Sprintf("seam-test-%d-%s", os.Getpid(), t.Name())}
}

// put fills a pasteboard from outside Seam, as another app would.
func put(t *testing.T, p pasteboard, script string) {
	t.Helper()
	js := fmt.Sprintf(`ObjC.import("AppKit"); var b = $.NSPasteboard.pasteboardWithName(%q); b.clearContents; %s`, p.name, script)
	if out, err := exec.Command("osascript", "-l", "JavaScript", "-e", js).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestMacText(t *testing.T) {
	p := private(t)
	before := p.Count()
	want := link.Clip{Kind: link.ClipText, Data: []byte("héllo\n🙂 日本")}
	if err := p.Write(want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := p.Read()
	if !ok || err != nil || got.Kind != want.Kind || !bytes.Equal(got.Data, want.Data) {
		t.Fatalf("%q %v %v", got.Data, ok, err)
	}
	if p.Count() == before {
		t.Fatal("count did not change")
	}
}

func TestMacImage(t *testing.T) {
	p := private(t)
	img := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	img.SetNRGBA(1, 2, color.NRGBA{255, 0, 0, 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	if err := p.Write(link.Clip{Kind: link.ClipPNG, Data: b.Bytes()}); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := p.Read(); !ok || got.Kind != link.ClipPNG || !bytes.Equal(got.Data, b.Bytes()) {
		t.Fatal("PNG changed on the way")
	}
	// Many Mac apps offer only TIFF.
	put(t, p, `var d = $.NSData.alloc.initWithBase64EncodedStringOptions("`+base64.StdEncoding.EncodeToString(b.Bytes())+`", 0);
		b.setDataForType($.NSBitmapImageRep.imageRepWithData(d).TIFFRepresentation, "public.tiff")`)
	got, ok, _ := p.Read()
	if !ok || got.Kind != link.ClipPNG {
		t.Fatal("TIFF not shared")
	}
	if c, err := png.DecodeConfig(bytes.NewReader(got.Data)); err != nil || c.Width != 4 || c.Height != 3 {
		t.Fatal(c, err)
	}
	if p.Write(link.Clip{Kind: link.ClipPNG, Data: []byte("junk")}) == nil {
		t.Fatal("junk accepted as an image")
	}
}

func TestMacPrivateCopiesStayHere(t *testing.T) {
	p := private(t)
	for _, extra := range []string{"org.nspasteboard.ConcealedType", "org.nspasteboard.TransientType", "public.file-url"} {
		put(t, p, `b.setStringForType("secret", "public.utf8-plain-text"); b.setStringForType("file:///tmp/x", "`+extra+`")`)
		if _, ok, _ := p.Read(); ok {
			t.Errorf("shared a copy marked %s", extra)
		}
	}
	put(t, p, `b.setStringForType("fine", "public.utf8-plain-text")`)
	if c, ok, _ := p.Read(); !ok || string(c.Data) != "fine" {
		t.Error("ordinary text was not shared")
	}
}

// Apps clear the clipboard, then fill it, then may mark it private. Seam must
// neither miss a slow copy nor share a password before it is marked.
func TestMacSlowCopies(t *testing.T) {
	p := private(t)
	s := clip.NewSyncer(p)
	got := make(chan string, 8)
	s.Attach(func(c link.Clip) { got <- string(c.Data) })
	go s.Run()
	time.Sleep(100 * time.Millisecond)

	expect := func(want string) {
		t.Helper()
		select {
		case s := <-got:
			if s != want {
				t.Fatalf("shared %q, want %q", s, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%q was never shared", want)
		}
	}
	put(t, p, `delay(0.4); b.setStringForType("slow", "public.utf8-plain-text")`)
	expect("slow")
	put(t, p, `b.setStringForType("password", "public.utf8-plain-text"); delay(0.02);
		b.setStringForType("", "org.nspasteboard.ConcealedType")`)
	time.Sleep(200 * time.Millisecond) // long enough to have been shared
	put(t, p, `b.setStringForType("after", "public.utf8-plain-text")`)
	expect("after") // and not the password
}

func TestMacClipboardFromManyThreads(t *testing.T) {
	p := private(t)
	var wg sync.WaitGroup
	stop := time.Now().Add(500 * time.Millisecond)
	for i := range 8 {
		wg.Go(func() {
			for time.Now().Before(stop) {
				if i%2 == 0 {
					p.Write(link.Clip{Kind: link.ClipText, Data: []byte("x")})
				}
				p.Count()
				p.Read()
			}
		})
	}
	wg.Wait()
}

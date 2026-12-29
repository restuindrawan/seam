package clip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"sync"
	"testing"
	"time"

	"seam/internal/link"
)

func TestText(t *testing.T) {
	win := EncodeUTF16([]byte("a\nb\r\nc é 🙂 日本\x00"))
	if !bytes.HasPrefix(win, []byte{'a', 0, '\r', 0, '\n', 0, 'b', 0, '\r', 0, '\n', 0}) || !bytes.HasSuffix(win, []byte{0, 0}) {
		t.Fatalf("% x", win)
	}
	if got := string(DecodeUTF16(append(win, 'j', 0, 'u', 0))); got != "a\nb\nc é 🙂 日本" {
		t.Fatalf("%q", got)
	}
}

func picture(t *testing.T, w, h int, alpha uint8) (*image.NRGBA, []byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 40), uint8(y * 60), uint8(x*7 + y), alpha})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return img, b.Bytes()
}

func samePixels(t *testing.T, b []byte, want *image.NRGBA) {
	t.Helper()
	got, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if got.Bounds() != want.Bounds() {
		t.Fatalf("size %v, want %v", got.Bounds(), want.Bounds())
	}
	for y := range want.Rect.Dy() {
		for x := range want.Rect.Dx() {
			if g := color.NRGBAModel.Convert(got.At(x, y)); g != want.At(x, y) {
				t.Fatalf("pixel %d,%d is %v, want %v", x, y, g, want.At(x, y))
			}
		}
	}
}

func TestImageRoundTrip(t *testing.T) {
	for w := 1; w <= 5; w++ { // every row padding
		img, p := picture(t, w, 4, 255)
		dib, err := PNGToDIB(p)
		if err != nil {
			t.Fatal(err)
		}
		back, err := DIBToPNG(dib)
		if err != nil {
			t.Fatal(err)
		}
		samePixels(t, back, img)
	}
}

func TestTransparentBecomesWhite(t *testing.T) {
	_, p := picture(t, 2, 1, 0)
	dib, _ := PNGToDIB(p)
	if !bytes.Equal(dib[dibHeader:dibHeader+6], bytes.Repeat([]byte{255}, 6)) {
		t.Fatalf("% x", dib[dibHeader:])
	}
}

// dib32 builds the variants other programs put on the clipboard.
func dib32(img *image.NRGBA, head int, masks, topDown bool, alpha uint8) []byte {
	le := binary.LittleEndian
	w, h := img.Rect.Dx(), img.Rect.Dy()
	b := make([]byte, head)
	le.PutUint32(b, uint32(head))
	le.PutUint32(b[4:], uint32(w))
	le.PutUint32(b[8:], uint32(h))
	if topDown {
		le.PutUint32(b[8:], uint32(-h))
	}
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], 32)
	if masks {
		le.PutUint32(b[16:], biBitfields)
		m := le.AppendUint32(le.AppendUint32(le.AppendUint32(nil, 0xFF0000), 0xFF00), 0xFF)
		if head == dibHeader {
			b = append(b, m...)
		} else {
			copy(b[dibHeader:], m)
			le.PutUint32(b[dibHeader+12:], 0xFF000000)
		}
	}
	for i := range h {
		y := h - 1 - i
		if topDown {
			y = i
		}
		for x := range w {
			c := img.NRGBAAt(x, y)
			b = append(b, c.B, c.G, c.R, alpha)
		}
	}
	return b
}

func TestDIBVariants(t *testing.T) {
	img, _ := picture(t, 3, 4, 255)
	for name, b := range map[string][]byte{
		"plain":             dib32(img, 40, false, false, 255),
		"unused alpha":      dib32(img, 40, false, false, 0),
		"top down":          dib32(img, 40, false, true, 255),
		"masks after":       dib32(img, 40, true, false, 0),
		"V5 header":         dib32(img, 124, true, false, 255),
		"rounded-up memory": append(dib32(img, 40, false, false, 255), make([]byte, 13)...),
	} {
		t.Run(name, func(t *testing.T) {
			p, err := DIBToPNG(b)
			if err != nil {
				t.Fatal(err)
			}
			samePixels(t, p, img)
		})
	}
}

func FuzzDIBToPNG(f *testing.F) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 4))
	f.Add(dib32(img, 40, true, false, 0))
	f.Add(dib32(img, 124, true, true, 9))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) { DIBToPNG(b); TrimPNG(b) }) // must not panic
}

func TestTrimPNG(t *testing.T) {
	_, p := picture(t, 3, 3, 255)
	if got, err := TrimPNG(append(bytes.Clone(p), 0, 0, 0, 0, 0)); err != nil || !bytes.Equal(got, p) {
		t.Fatal(err)
	}
	if _, err := TrimPNG(p[:len(p)-1]); err == nil {
		t.Fatal("cut-off image accepted")
	}
}

type memory struct {
	mu    sync.Mutex
	n     int64
	c     link.Clip
	busy  int
	late  bool // the change counter moves again after a write, as on Windows
	wrote int
}

func (m *memory) copy(s string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n++
	m.c = link.Clip{Kind: link.ClipText, Data: []byte(s)}
}
func (m *memory) text() string { m.mu.Lock(); defer m.mu.Unlock(); return string(m.c.Data) }
func (m *memory) Count() int64 { m.mu.Lock(); defer m.mu.Unlock(); return m.n }
func (m *memory) Read() (link.Clip, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy > 0 {
		m.busy--
		return link.Clip{}, false, errors.New("busy")
	}
	return m.c, true, nil
}
func (m *memory) Write(c link.Clip) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy > 0 {
		m.busy--
		return errors.New("busy")
	}
	m.n++
	m.c = c
	m.wrote++
	if m.late {
		time.AfterFunc(20*time.Millisecond, func() { m.mu.Lock(); m.n++; m.mu.Unlock() })
	}
	return nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never happened: " + what)
}

func TestSync(t *testing.T) {
	mac, pc := &memory{}, &memory{late: true}
	mac.copy("from before Seam started")
	a, b := NewSyncer(mac), NewSyncer(pc)
	go a.Run()
	go b.Run()
	time.Sleep(50 * time.Millisecond)
	a.Attach(b.Receive)
	b.Attach(a.Receive)
	time.Sleep(3 * pollEvery)
	if pc.text() != "" {
		t.Fatal("shared something copied before Seam started")
	}

	mac.copy("one")
	eventually(t, "Mac → PC", func() bool { return pc.text() == "one" })
	pc.busy = 3
	pc.copy("two")
	eventually(t, "PC → Mac, after retrying", func() bool { return mac.text() == "two" })

	time.Sleep(4 * pollEvery) // copies must not bounce back and forth
	if mac.wrote != 1 || pc.wrote != 1 {
		t.Fatalf("writes: mac %d, pc %d", mac.wrote, pc.wrote)
	}

	a.Detach()
	mac.copy("while disconnected")
	time.Sleep(2 * pollEvery)
	a.Attach(b.Receive)
	eventually(t, "sent on reconnecting", func() bool { return pc.text() == "while disconnected" })

	a.SetSharing(false)
	mac.copy("secret")
	time.Sleep(3 * pollEvery)
	a.SetSharing(true)
	time.Sleep(3 * pollEvery)
	if pc.text() == "secret" {
		t.Fatal("sent something copied while sharing was off")
	}
}

func TestSwitchedOff(t *testing.T) {
	var s *Syncer
	s.Attach(func(link.Clip) {})
	s.Receive(link.Clip{})
	s.Detach()
}

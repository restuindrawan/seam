package link

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net"
	"testing"
	"time"
)

func TestCode(t *testing.T) {
	c := NewCode()
	if got, err := ParseCode(" " + c[:4] + c[5:] + "\n"); err != nil || got != c {
		t.Fatalf("%q → %q, %v", c, got, err)
	}
	if got, _ := ParseCode("oil0-0000-0000-0000"); got != "0110-0000-0000-0000" {
		t.Fatalf("lookalikes: %q", got)
	}
	for _, bad := range []string{"", "ABC", "????-????-????-????"} {
		if _, err := ParseCode(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func tcpPair(t *testing.T) (a, b net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	b, err = net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	a, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func connect(t *testing.T, macCode, pcCode string) (mac, pc *Conn, macErr, pcErr error) {
	a, b := tcpPair(t)
	done := make(chan struct{})
	go func() { mac, macErr = Accept(a, macCode); close(done) }()
	pc, pcErr = Connect(b, pcCode)
	<-done
	return
}

func TestMessagesArriveInOrder(t *testing.T) {
	mac, pc, e1, e2 := connect(t, "x", "x")
	if e1 != nil || e2 != nil {
		t.Fatal(e1, e2)
	}
	defer mac.Close()
	defer pc.Close()
	for i := range int32(500) {
		mac.Send(Msg{Key, i, -i})
	}
	for i := range int32(500) {
		if m, err := pc.Receive(); err != nil || m != (Msg{Key, i, -i}) {
			t.Fatalf("message %d: %v %v", i, m, err)
		}
	}
	pc.Send(Msg{Screen, 1720, 1440})
	if m, err := mac.Receive(); err != nil || m != (Msg{Screen, 1720, 1440}) {
		t.Fatal(m, err)
	}
}

func TestWrongCodeIsRefusedOnBothSides(t *testing.T) {
	_, _, macErr, pcErr := connect(t, "right", "wrong")
	if !errors.Is(macErr, ErrBadCode) || !errors.Is(pcErr, ErrBadCode) {
		t.Fatalf("mac: %v, pc: %v", macErr, pcErr)
	}
}

func TestQueuedMovesCollapse(t *testing.T) {
	c := &Conn{wake: make(chan struct{}, 1)} // no writer: everything stays queued
	for i := range int32(100) {
		c.Send(Msg{Move, i, i})
	}
	c.Send(Msg{Button, 0, 1})
	c.Send(Msg{Move, 7, 7})
	if len(c.queue) != 3 || c.queue[0].A != 99 || c.queue[1].Type != Button {
		t.Fatalf("queue %v", c.queue)
	}
}

func TestSilentPeerIsDropped(t *testing.T) {
	t.Parallel()
	mac, pc, _, _ := connect(t, "x", "x")
	pc.mu.Lock() // the PC freezes: its socket stays open but nothing is sent
	defer pc.mu.Unlock()
	start := time.Now()
	_, err := mac.Receive()
	if took := time.Since(start); err == nil || took > silenceLimit+2*time.Second {
		t.Fatalf("err %v after %v", err, took)
	}
}

type recording struct {
	net.Conn
	wire *bytes.Buffer
}

func (r recording) Write(p []byte) (int, error) {
	r.wire.Write(p)
	return r.Conn.Write(p)
}

func TestKeystrokesAreNotReadableOnTheWire(t *testing.T) {
	a, b := tcpPair(t)
	var wire bytes.Buffer
	go Connect(b, "x")
	mac, err := Accept(recording{a, &wire}, "x")
	if err != nil {
		t.Fatal(err)
	}
	mac.Close()
	<-mac.done
	time.Sleep(50 * time.Millisecond) // let the writer goroutine finish
	wire.Reset()
	key := Msg{Key, 0x1E, 1}
	mac.write(key)
	mac.write(key)
	f := msgSize + 16
	if wire.Len() != 2*f {
		t.Fatalf("captured %d bytes", wire.Len())
	}
	if bytes.Contains(wire.Bytes(), key.encode()) {
		t.Fatal("plaintext on the wire")
	}
	if bytes.Equal(wire.Bytes()[:f], wire.Bytes()[f:]) {
		t.Fatal("equal messages look equal on the wire")
	}
}

func TestDiscovery(t *testing.T) {
	probe, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	port := probe.LocalAddr().(*net.UDPAddr).Port
	probe.Close()
	go Announce(port)
	time.Sleep(50 * time.Millisecond)
	addr, err := Discover(port, 2*time.Second)
	if err != nil {
		t.Skipf("no broadcast on this network: %v", err)
	}
	t.Log("found", addr)
}

func TestClipboardArrivesWhole(t *testing.T) {
	mac, pc, _, _ := connect(t, "x", "x")
	defer mac.Close()
	defer pc.Close()
	got := make(chan Clip, 4)
	mac.OnClip = func(c Clip) { got <- c }
	go mac.Receive()
	for _, size := range []int{1, chunkSize, chunkSize + 1, 3 << 20} {
		data := make([]byte, size)
		rand.Read(data)
		pc.SendClip(Clip{ClipPNG, data})
		if c := <-got; c.Kind != ClipPNG || !bytes.Equal(c.Data, data) {
			t.Fatalf("%d bytes arrived as %d", size, len(c.Data))
		}
	}
}

func TestInputGoesBeforeClipboard(t *testing.T) {
	c := &Conn{wake: make(chan struct{}, 1)}
	c.SendClip(Clip{ClipText, make([]byte, 3*chunkSize)})
	c.next() // the start
	c.next() // the first piece
	c.Send(Msg{Key, 1, 1})
	if m, _, _ := c.next(); m.Type != Key {
		t.Fatalf("got %v before the key", m)
	}
	c.SendClip(Clip{ClipText, []byte("newer")}) // abandons the unfinished one
	if m, _, _ := c.next(); m != (Msg{clipStart, int32(ClipText), 5}) {
		t.Fatalf("got %v", m)
	}
	if _, data, _ := c.next(); string(data) != "newer" {
		t.Fatalf("got %q", data)
	}
	if _, _, ok := c.next(); ok {
		t.Fatal("leftovers")
	}
}

func TestBadClipboardFramesAreRefused(t *testing.T) {
	for _, bad := range []Msg{
		{clipStart, 1, 0}, {clipStart, 1, -1}, {clipStart, 1, MaxClip + 1},
		{clipChunk, 10, 0}, {clipChunk, -1, 0},
	} {
		mac, pc, _, _ := connect(t, "x", "x")
		pc.Send(bad)
		if _, err := mac.Receive(); err == nil {
			t.Errorf("%v accepted", bad)
		}
		pc.Close()
	}
}

// A key sent in the middle of a 32 MB copy must not wait for the copy.
func TestInputDelayDuringBigCopy(t *testing.T) {
	mac, pc, _, _ := connect(t, "x", "x")
	defer mac.Close()
	defer pc.Close()
	done := make(chan struct{})
	pc.OnClip = func(Clip) { close(done) }
	keys := make(chan time.Time, 100)
	go func() {
		for {
			if _, err := pc.Receive(); err != nil {
				return
			}
			keys <- time.Now()
		}
	}()
	mac.SendClip(Clip{ClipPNG, make([]byte, MaxClip)})
	var worst time.Duration
	during := 0
	for {
		select {
		case <-done:
			t.Logf("%d keys sent during the copy, slowest %v", during, worst)
			if during == 0 || worst > 50*time.Millisecond {
				t.Fail()
			}
			return
		default:
		}
		start := time.Now()
		mac.Send(Msg{Key, 1, 1})
		worst = max(worst, (<-keys).Sub(start))
		during++
		time.Sleep(2 * time.Millisecond)
	}
}

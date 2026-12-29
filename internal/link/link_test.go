package link

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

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

type gate struct {
	keys map[ID][]byte
	open bool
}

func (g gate) Key(id ID) ([]byte, bool) { k, ok := g.keys[id]; return k, ok }
func (g gate) Open() bool               { return g.open }

var (
	theMac = Self{ID{1}, "Mac"}
	thePC  = Self{ID{2}, "PC\x00\n<b>"}
)

// connect joins a Mac and a PC that hold the given stored keys.
func connect(t *testing.T, macKey, pcKey string) (mac, pc *Conn, macErr, pcErr error) {
	a, b := tcpPair(t)
	done := make(chan struct{})
	go func() {
		mac, _, _, macErr = Accept(a, theMac, gate{keys: map[ID][]byte{thePC.ID: []byte(macKey)}})
		close(done)
	}()
	pc, pcErr = Connect(b, thePC.ID, Peer{Key: []byte(pcKey)})
	<-done
	return
}

// startPairing returns the pairing as each computer sees it.
func startPairing(t *testing.T) (mac, pc *Pairing) {
	t.Helper()
	a, b := tcpPair(t)
	done := make(chan error, 1)
	go func() {
		var err error
		_, _, mac, err = Accept(a, theMac, gate{open: true})
		done <- err
	}()
	pc, err := StartPairing(b, thePC)
	if err := errors.Join(err, <-done); err != nil {
		t.Fatal(err)
	}
	return mac, pc
}

func answer1(v bool) <-chan bool { c := make(chan bool, 1); c <- v; return c }

func finish(mac, pc *Pairing, macSays, pcSays <-chan bool) (macErr, pcErr error) {
	done := make(chan error, 1)
	go func() { done <- mac.Finish(macSays) }()
	pcErr = pc.Finish(pcSays)
	return <-done, pcErr
}

func TestPairThenConnect(t *testing.T) {
	mac, pc := startPairing(t)
	if mac.Number != pc.Number || len(mac.Number) != 7 {
		t.Fatalf("numbers %q and %q", mac.Number, pc.Number)
	}
	if mac.Peer.Name != "PC<b>" || pc.Peer.Name != "Mac" || mac.Peer.ID != thePC.ID || pc.Peer.ID != theMac.ID {
		t.Fatalf("Mac sees %+v, PC sees %+v", mac.Peer, pc.Peer)
	}
	if !bytes.Equal(mac.Peer.Key, pc.Peer.Key) || len(mac.Peer.Key) != 32 {
		t.Fatal("stored keys differ")
	}
	if e1, e2 := finish(mac, pc, answer1(true), answer1(true)); e1 != nil || e2 != nil {
		t.Fatal(e1, e2)
	}
	a, b, e1, e2 := connect(t, string(mac.Peer.Key), string(pc.Peer.Key))
	if e1 != nil || e2 != nil {
		t.Fatal(e1, e2)
	}
	a.Close()
	b.Close()
}

func TestPairingNeedsBothAnswers(t *testing.T) {
	for _, c := range []struct{ mac, pc bool }{{true, false}, {false, true}} {
		mac, pc := startPairing(t)
		var macSays, pcSays <-chan bool = answer1(c.mac), answer1(c.pc)
		// The side that says no does it while the other has not answered yet.
		if c.mac {
			macSays = nil
		} else {
			pcSays = nil
		}
		if e1, e2 := finish(mac, pc, macSays, pcSays); !errors.Is(e1, ErrDeclined) || !errors.Is(e2, ErrDeclined) {
			t.Errorf("%+v: Mac %v, PC %v", c, e1, e2)
		}
	}
	mac, pc := startPairing(t)
	pc.c.nc.Close()
	if err := mac.Finish(answer1(true)); err == nil {
		t.Error("paired with a PC that went away")
	}
}

// Someone between the two computers has to run one pairing with each. The
// numbers must then differ, whatever they relay.
func TestManInTheMiddleChangesTheNumber(t *testing.T) {
	evil := Self{ID{9}, "PC"}
	same := 0
	for range 50 {
		a1, b1 := tcpPair(t) // victim Mac and attacker
		a2, b2 := tcpPair(t) // attacker and victim PC
		var mac *Pairing
		done := make(chan struct{}, 2)
		go func() { _, _, mac, _ = Accept(a1, theMac, gate{open: true}); done <- struct{}{} }()
		go func() { Accept(a2, evil, gate{open: true}); done <- struct{}{} }()
		pc, err := StartPairing(b2, thePC)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := StartPairing(b1, evil); err != nil {
			t.Fatal(err)
		}
		<-done
		<-done
		if mac.Number == pc.Number {
			same++
		}
	}
	if same > 0 {
		t.Fatalf("%d of 50 numbers matched", same)
	}
}

func TestPCCannotChangeItsKeyAfterSeeingTheMacs(t *testing.T) {
	a, b := tcpPair(t)
	go func() {
		b.Write(join([]byte(magic), []byte{kindPair}, thePC.ID[:], make([]byte, 32)))
		readN(b, len(magic)+1+32+nonceLen)
		b.Write(append(newKey().PublicKey().Bytes(), make([]byte, nonceLen)...))
	}()
	if _, _, _, err := Accept(a, theMac, gate{open: true}); err == nil {
		t.Fatal("accepted a key that does not match the commitment")
	}
}

func TestRefusals(t *testing.T) {
	try := func(g gate, dial func(net.Conn) error) error {
		a, b := tcpPair(t)
		go Accept(a, theMac, g)
		return dial(b)
	}
	known := func(nc net.Conn) error { _, err := Connect(nc, thePC.ID, Peer{Key: []byte("x")}); return err }
	fresh := func(nc net.Conn) error { _, err := StartPairing(nc, thePC); return err }
	if err := try(gate{open: true}, known); !errors.Is(err, ErrUnknown) {
		t.Errorf("forgotten PC: %v", err)
	}
	if err := try(gate{}, fresh); !errors.Is(err, ErrClosed) {
		t.Errorf("closed Mac: %v", err)
	}
	a, b := tcpPair(t)
	go a.Write(append([]byte("SEAM1"), make([]byte, 32)...)) // Seam 0.1
	if err := known(b); !errors.Is(err, ErrOtherVersion) {
		t.Errorf("old Mac: %v", err)
	}
	if n := CleanName("\x00 \n"); n != "Unnamed computer" {
		t.Errorf("empty name became %q", n)
	}
	if n := CleanName(strings.Repeat("é", 500)); len([]rune(n)) != maxName {
		t.Errorf("long name kept %d characters", len([]rune(n)))
	}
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

func TestWrongKeyIsRefusedOnBothSides(t *testing.T) {
	_, _, macErr, pcErr := connect(t, "right", "wrong")
	if !errors.Is(macErr, errBadKey) || !errors.Is(pcErr, errBadKey) {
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
	go Connect(b, thePC.ID, Peer{Key: []byte("x")})
	mac, _, _, err := Accept(recording{a, &wire}, theMac, gate{keys: map[ID][]byte{thePC.ID: []byte("x")}})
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
	go Announce(port, theMac, func() bool { return true })
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	found := Discover(port, 2*time.Second, func(f Found) bool { return f.ID == theMac.ID })
	if len(found) != 1 || found[0].Name != "Mac" || !found[0].Open || found[0].ID != theMac.ID {
		t.Fatalf("found %+v", found)
	}
	if time.Since(start) > time.Second {
		t.Fatal("did not stop at the Mac it was looking for")
	}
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

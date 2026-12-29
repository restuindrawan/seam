package link

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	magic         = "SEAM1"
	handshakeTime = 5 * time.Second
	pingEvery     = time.Second
	// How long the other side may be silent before it counts as gone. While the
	// pointer is on the PC this is also how long a dead link can hold it there.
	silenceLimit = 4 * time.Second
	maxQueue     = 1024

	// Clipboard data goes out in small pieces between input messages, and the
	// socket buffers little, so a big copy does not hold up the pointer.
	chunkSize  = 16 << 10
	sendBuffer = 64 << 10
)

// ErrBadCode means the two machines have different pairing codes.
var ErrBadCode = errors.New("pairing code does not match")

// Conn is an authenticated, encrypted connection. Send never blocks.
type Conn struct {
	nc        net.Conn
	in, out   cipher.AEAD
	inN, outN uint64

	// OnClip is called with everything the other side copies. Set it before
	// the first Receive; it must not block.
	OnClip   func(Clip)
	incoming *Clip
	missing  int // bytes of incoming still to come

	mu     sync.Mutex
	queue  []Msg
	clip   *Clip  // waiting to be sent
	rest   []byte // of the clip being sent
	wake   chan struct{}
	done   chan struct{}
	closed bool
}

// Accept runs the Mac's half of the handshake.
func Accept(nc net.Conn, code string) (*Conn, error) { return handshake(nc, code, true) }

// Connect runs the PC's half of the handshake.
func Connect(nc net.Conn, code string) (*Conn, error) { return handshake(nc, code, false) }

// Both sides swap one-time X25519 keys and mix the pairing code into the
// derived keys. A wrong code yields different keys, so the first message fails
// to decrypt. Recorded traffic stays unreadable even if the code leaks later.
func handshake(nc net.Conn, code string, server bool) (c *Conn, err error) {
	defer func() {
		if err != nil {
			nc.Close()
		}
	}()
	if tc, ok := nc.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
		tc.SetWriteBuffer(sendBuffer)
	}
	nc.SetDeadline(time.Now().Add(handshakeTime))

	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	mine := priv.PublicKey().Bytes()
	if _, err = nc.Write(append([]byte(magic), mine...)); err != nil {
		return nil, err
	}
	buf := make([]byte, len(magic)+32)
	if _, err = io.ReadFull(nc, buf); err != nil {
		return nil, err
	}
	if string(buf[:len(magic)]) != magic {
		return nil, errors.New("the other side is not running Seam")
	}
	theirs := buf[len(magic):]
	pub, err := ecdh.X25519().NewPublicKey(theirs)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, err
	}

	macPub, pcPub := mine, theirs
	if !server {
		macPub, pcPub = theirs, mine
	}
	salt := sha256.Sum256(append(append([]byte{}, macPub...), pcPub...))
	keys, err := hkdf.Key(sha256.New, append(shared, code...), salt[:], "seam v1", 64)
	if err != nil {
		return nil, err
	}
	toPC, toMac := aead(keys[:32]), aead(keys[32:])

	c = &Conn{nc: nc, in: toMac, out: toPC, wake: make(chan struct{}, 1), done: make(chan struct{})}
	if !server {
		c.in, c.out = toPC, toMac
	}
	if err = c.write(Msg{Type: Hello, A: Version}); err != nil {
		return nil, err
	}
	hello, err := c.read()
	if err != nil {
		return nil, err
	}
	if hello.Type != Hello || hello.A != Version {
		return nil, fmt.Errorf("version mismatch: this side speaks %d, the other %d; update both", Version, hello.A)
	}
	nc.SetDeadline(time.Time{})
	go c.writeLoop()
	return c, nil
}

func aead(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return g
}

func nonce(n uint64) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], n)
	return b
}

func (c *Conn) write(m Msg) error { return c.writeFrame(m.encode()) }

func (c *Conn) writeFrame(plain []byte) error {
	frame := c.out.Seal(nil, nonce(c.outN), plain, nil)
	c.outN++
	_, err := c.nc.Write(frame)
	return err
}

func (c *Conn) read() (Msg, error) {
	plain, err := c.readFrame(msgSize)
	if err != nil {
		return Msg{}, err
	}
	return decode(plain), nil
}

func (c *Conn) readFrame(size int) ([]byte, error) {
	buf := make([]byte, size+16)
	if _, err := io.ReadFull(c.nc, buf); err != nil {
		return nil, err
	}
	plain, err := c.in.Open(buf[:0], nonce(c.inN), buf, nil)
	if err != nil {
		return nil, ErrBadCode
	}
	c.inN++
	return plain, nil
}

// Send queues a message. Pointer positions waiting to go out are replaced by
// newer ones, so a slow moment on Wi-Fi never turns into a trail of old moves.
func (c *Conn) Send(m Msg) {
	c.mu.Lock()
	n := len(c.queue)
	switch {
	case c.closed:
	case n > 0 && m.Type == Move && c.queue[n-1].Type == Move:
		c.queue[n-1] = m
	case n >= maxQueue:
		go c.Close()
	default:
		c.queue = append(c.queue, m)
	}
	c.mu.Unlock()
	c.wakeWriter()
}

// SendClip shares something that was copied, replacing any earlier one that has
// not been sent completely.
func (c *Conn) SendClip(clip Clip) {
	if len(clip.Data) == 0 || len(clip.Data) > MaxClip {
		return
	}
	c.mu.Lock()
	c.clip = &clip
	c.mu.Unlock()
	c.wakeWriter()
}

func (c *Conn) wakeWriter() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// next picks what to write: input first, then a piece of the clipboard.
func (c *Conn) next() (m Msg, data []byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case len(c.queue) > 0:
		m = c.queue[0]
		c.queue = c.queue[1:]
	case c.clip != nil:
		m = Msg{Type: clipStart, A: int32(c.clip.Kind), B: int32(len(c.clip.Data))}
		c.rest, c.clip = c.clip.Data, nil
	case len(c.rest) > 0:
		data = c.rest[:min(chunkSize, len(c.rest))]
		c.rest = c.rest[len(data):]
		m = Msg{Type: clipChunk, A: int32(len(data))}
	default:
		return m, nil, false
	}
	return m, data, true
}

func (c *Conn) writeLoop() {
	defer c.Close()
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ping.C:
			c.Send(Msg{Type: Ping})
		case <-c.wake:
		}
		for {
			m, data, ok := c.next()
			if !ok {
				break
			}
			c.nc.SetWriteDeadline(time.Now().Add(silenceLimit))
			if c.write(m) != nil {
				return
			}
			if data != nil && c.writeFrame(data) != nil {
				return
			}
		}
	}
}

// Receive returns the next message, or an error once the connection is closed or
// the other side has gone silent. It deals with keep-alives and the clipboard.
func (c *Conn) Receive() (Msg, error) {
	for {
		c.nc.SetReadDeadline(time.Now().Add(silenceLimit))
		m, err := c.read()
		if err == nil {
			switch m.Type {
			case Ping:
				continue
			case clipStart, clipChunk:
				if err = c.receiveClip(m); err == nil {
					continue
				}
			}
		}
		if err != nil {
			c.Close()
			return Msg{}, err
		}
		return m, nil
	}
}

func (c *Conn) receiveClip(m Msg) error {
	n := int(m.B)
	if m.Type == clipStart {
		if n < 1 || n > MaxClip {
			return errors.New("the other side sent an invalid clipboard size")
		}
		c.incoming, c.missing = &Clip{Kind: ClipKind(m.A)}, n
		return nil
	}
	n = int(m.A)
	if n < 1 || n > chunkSize || n > c.missing {
		return errors.New("the other side sent invalid clipboard data")
	}
	data, err := c.readFrame(n)
	if err != nil {
		return err
	}
	c.incoming.Data = append(c.incoming.Data, data...)
	c.missing -= n
	if c.missing == 0 {
		if c.OnClip != nil {
			c.OnClip(*c.incoming)
		}
		c.incoming = nil
	}
	return nil
}

func (c *Conn) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.done)
		c.nc.Close()
	}
}

func (c *Conn) RemoteAddr() string { return c.nc.RemoteAddr().String() }

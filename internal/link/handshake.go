package link

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
	"unicode"
)

// A connection starts with the magic and one letter from the PC:
//
//	K  the two have met: PC id, one-time key. The Mac answers with a status and
//	   its own one-time key. Both mix in the key they stored when pairing.
//	P  they have not: PC id and a commitment to the PC's one-time key, see
//	   StartPairing.
const (
	magic = "SEAM3"

	kindKnown = 'K'
	kindPair  = 'P'

	statusOK      = 'O'
	statusUnknown = 'U' // the Mac has no key for this PC
	statusClosed  = 'C' // the Mac is not accepting new PCs right now

	handshakeTime = 5 * time.Second
	pairingTime   = 2 * time.Minute
	nonceLen      = 32
	maxName       = 48
)

var (
	// ErrUnknown means the Mac has forgotten this PC.
	ErrUnknown = errors.New("the Mac does not know this PC")
	// ErrClosed means the Mac is not accepting new PCs.
	ErrClosed = errors.New("the Mac is not accepting new PCs right now")
	// ErrOtherVersion means the two run incompatible versions of Seam.
	ErrOtherVersion = errors.New("the other computer runs a different version of Seam")
	// ErrDeclined means someone said no on either computer.
	ErrDeclined = errors.New("pairing was declined")
	// ErrTimeout means nobody answered.
	ErrTimeout = errors.New("pairing took too long")

	errBadKey = errors.New("the keys of the two computers do not match")
)

// ID identifies an installation of Seam. It is random and not secret.
type ID [16]byte

func NewID() (id ID) {
	rand.Read(id[:])
	return id
}

func (id ID) String() string { return hex.EncodeToString(id[:]) }

func (id ID) MarshalText() ([]byte, error) { return []byte(id.String()), nil }

func (id *ID) UnmarshalText(s []byte) error {
	if hex.DecodedLen(len(s)) != len(id) {
		return errors.New("invalid id")
	}
	_, err := hex.Decode(id[:], s)
	return err
}

// Self is what this computer tells others about itself.
type Self struct {
	ID   ID
	Name string
}

// Peer is a computer this one is paired with.
type Peer struct {
	ID   ID
	Name string
	Key  []byte
}

// CleanName makes a name from the network safe to show.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(strings.TrimSpace(s)); len(r) > maxName {
		return string(r[:maxName])
	} else if len(r) > 0 {
		return string(r)
	}
	return "Unnamed computer"
}

func prepare(nc net.Conn) {
	if tc, ok := nc.(*net.TCPConn); ok {
		tc.SetNoDelay(true)
		tc.SetWriteBuffer(sendBuffer)
	}
	nc.SetDeadline(time.Now().Add(handshakeTime))
}

func newKey() *ecdh.PrivateKey {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err) // the system has no randomness
	}
	return k
}

func agree(mine *ecdh.PrivateKey, theirs []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(theirs)
	if err != nil {
		return nil, err
	}
	return mine.ECDH(pub)
}

func derive(secret, salt []byte, info string, n int) []byte {
	b, err := hkdf.Key(sha256.New, secret, salt, info, n)
	if err != nil {
		panic(err)
	}
	return b
}

func hash(parts ...[]byte) []byte {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func readN(r io.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

// readStatus reads the Mac's magic and status.
func readStatus(nc net.Conn) error {
	b, err := readN(nc, len(magic)+1)
	if err != nil {
		if len(b) > 0 && b[0] != 0 && !bytes.HasPrefix([]byte(magic), bytes.TrimRight(b, "\x00")) {
			return ErrOtherVersion
		}
		return err
	}
	if string(b[:len(magic)]) != magic {
		return ErrOtherVersion
	}
	switch b[len(magic)] {
	case statusOK:
		return nil
	case statusUnknown:
		return ErrUnknown
	case statusClosed:
		return ErrClosed
	}
	return ErrOtherVersion
}

func status(s byte) []byte { return append([]byte(magic), s) }

// newConn makes the encrypted channel. keys is 32 bytes for each direction.
func newConn(nc net.Conn, keys []byte, mac bool) *Conn {
	toPC, toMac := aead(keys[:32]), aead(keys[32:])
	c := &Conn{nc: nc, in: toMac, out: toPC, wake: make(chan struct{}, 1), done: make(chan struct{})}
	if !mac {
		c.in, c.out = toPC, toMac
	}
	return c
}

// start proves to each side that the other has the same keys, then opens the
// connection for use.
func (c *Conn) start() error {
	if err := c.write(Msg{Type: Hello, A: Version}); err != nil {
		return err
	}
	m, err := c.read()
	if err != nil {
		return err
	}
	if m.Type != Hello || m.A != Version {
		return ErrOtherVersion
	}
	c.nc.SetDeadline(time.Time{})
	go c.writeLoop()
	return nil
}

// Connect connects this PC to a Mac it is paired with. A fresh one-time key
// goes into every connection, so recorded traffic stays unreadable even if the
// stored key leaks later.
func Connect(nc net.Conn, self ID, mac Peer) (c *Conn, err error) {
	defer closeOn(&err, nc)
	prepare(nc)
	key := newKey()
	pub := key.PublicKey().Bytes()
	if _, err = nc.Write(join([]byte(magic), []byte{kindKnown}, self[:], pub)); err != nil {
		return nil, err
	}
	if err = readStatus(nc); err != nil {
		return nil, err
	}
	macPub, err := readN(nc, 32)
	if err != nil {
		return nil, err
	}
	return connected(nc, key, macPub, mac.Key, hash(self[:], macPub, pub), false)
}

func connected(nc net.Conn, mine *ecdh.PrivateKey, theirs, stored, salt []byte, mac bool) (*Conn, error) {
	shared, err := agree(mine, theirs)
	if err != nil {
		return nil, err
	}
	c := newConn(nc, derive(append(shared, stored...), salt, "seam session", 64), mac)
	return c, c.start()
}

// Gate decides who may connect to this Mac.
type Gate interface {
	Key(pc ID) (key []byte, ok bool)
	// Open reports whether a new PC may ask to pair.
	Open() bool
}

// Accept answers a PC. It returns either a working connection and the PC's id,
// or a pairing waiting for people to confirm it.
func Accept(nc net.Conn, self Self, gate Gate) (c *Conn, pc ID, p *Pairing, err error) {
	defer closeOn(&err, nc)
	prepare(nc)
	b, err := readN(nc, len(magic)+1+len(pc)+32)
	if err != nil {
		return nil, pc, nil, err
	}
	if string(b[:len(magic)]) != magic {
		nc.Write(status(statusUnknown))
		return nil, pc, nil, ErrOtherVersion
	}
	b = b[len(magic):]
	kind := b[0]
	copy(pc[:], b[1:])
	rest := b[1+len(pc):]

	switch kind {
	case kindKnown:
		stored, ok := gate.Key(pc)
		if !ok {
			nc.Write(status(statusUnknown))
			return nil, pc, nil, ErrUnknown
		}
		key := newKey()
		pub := key.PublicKey().Bytes()
		if _, err = nc.Write(append(status(statusOK), pub...)); err != nil {
			return nil, pc, nil, err
		}
		c, err = connected(nc, key, rest, stored, hash(pc[:], pub, rest), true)
		return c, pc, nil, err
	case kindPair:
		if !gate.Open() {
			nc.Write(status(statusClosed))
			return nil, pc, nil, ErrClosed
		}
		p, err = answerPairing(nc, self, pc, rest)
		return nil, pc, p, err
	}
	return nil, pc, nil, ErrOtherVersion
}

// Pairing is two computers that have agreed on keys but do not yet know that
// nobody sits between them. People settle that by comparing Number.
//
// The PC first commits to its one-time key, then the Mac shows its own, then
// the PC reveals. Someone in the middle has to choose keys before learning what
// number they lead to, so they get one guess in a million, once per attempt,
// instead of being able to search for keys that give the same number.
type Pairing struct {
	Peer   Peer
	Number string // six digits, the same on both computers

	c *Conn
}

// StartPairing asks a Mac to pair with this PC.
func StartPairing(nc net.Conn, self Self) (p *Pairing, err error) {
	defer closeOn(&err, nc)
	prepare(nc)
	key, nonce := newKey(), make([]byte, nonceLen)
	rand.Read(nonce)
	pub := key.PublicKey().Bytes()
	commit := commitment(pub, nonce)
	if _, err = nc.Write(join([]byte(magic), []byte{kindPair}, self.ID[:], commit)); err != nil {
		return nil, err
	}
	if err = readStatus(nc); err != nil {
		return nil, err
	}
	mac, err := readN(nc, 32+nonceLen)
	if err != nil {
		return nil, err
	}
	if _, err = nc.Write(append(pub, nonce...)); err != nil {
		return nil, err
	}
	return newPairing(nc, self, key, mac[:32], hash(self.ID[:], commit, mac, pub, nonce), false)
}

func answerPairing(nc net.Conn, self Self, pc ID, commit []byte) (*Pairing, error) {
	key, nonce := newKey(), make([]byte, nonceLen)
	rand.Read(nonce)
	mine := append(key.PublicKey().Bytes(), nonce...)
	if _, err := nc.Write(append(status(statusOK), mine...)); err != nil {
		return nil, err
	}
	b, err := readN(nc, 32+nonceLen)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(commitment(b[:32], b[32:]), commit) {
		return nil, errors.New("the PC changed its key while pairing")
	}
	return newPairing(nc, self, key, b[:32], hash(pc[:], commit, mine, b), true)
}

func commitment(pub, nonce []byte) []byte { return hash([]byte("seam commitment"), pub, nonce) }

func newPairing(nc net.Conn, self Self, mine *ecdh.PrivateKey, theirs, transcript []byte, mac bool) (*Pairing, error) {
	shared, err := agree(mine, theirs)
	if err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint64(derive(shared, transcript, "seam number", 8)) % 1_000_000
	p := &Pairing{
		Number: fmt.Sprintf("%03d %03d", n/1000, n%1000),
		c:      newConn(nc, derive(shared, transcript, "seam pairing", 64), mac),
	}
	info, _ := json.Marshal(self)
	if err := p.c.write(Msg{Type: pairInfo, A: int32(len(info))}); err != nil {
		return nil, err
	}
	if err := p.c.writeFrame(info); err != nil {
		return nil, err
	}
	m, err := p.c.read()
	if err != nil {
		return nil, err
	}
	if m.Type != pairInfo || m.A < 1 || m.A > 1024 {
		return nil, ErrOtherVersion
	}
	if info, err = p.c.readFrame(int(m.A)); err != nil {
		return nil, err
	}
	var other Self
	if err := json.Unmarshal(info, &other); err != nil {
		return nil, err
	}
	p.Peer = Peer{ID: other.ID, Name: CleanName(other.Name), Key: derive(shared, transcript, "seam stored key", 32)}
	nc.SetDeadline(time.Now().Add(pairingTime))
	return p, nil
}

// Finish waits for the answers on both computers. decide delivers the one given
// here. It returns nil only if both said yes; only then may Peer be stored.
func (p *Pairing) Finish(decide <-chan bool) error {
	defer p.c.nc.Close()
	remote := make(chan error, 1)
	go func() {
		m, err := p.c.read()
		if ne := net.Error(nil); errors.As(err, &ne) && ne.Timeout() {
			err = ErrTimeout
		} else if err == nil && m.Type != pairYes {
			err = ErrDeclined
		}
		remote <- err
	}()
	for yes := 0; yes < 2; yes++ {
		select {
		case ok := <-decide:
			if !ok {
				p.c.write(Msg{Type: pairNo})
				return ErrDeclined
			}
			if err := p.c.write(Msg{Type: pairYes}); err != nil {
				return err
			}
			decide = nil
		case err := <-remote:
			if err != nil {
				return err
			}
			remote = nil
		}
	}
	return nil
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func closeOn(err *error, nc net.Conn) {
	if *err != nil {
		nc.Close()
	}
}

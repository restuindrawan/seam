package link

import (
	"net"
	"net/netip"
	"strings"
	"time"
)

// DefaultPort is used for TCP (the connection) and UDP (finding the Mac).
const DefaultPort = 47800

const (
	question = "SEAM?3"
	answer   = "SEAM!3" // then 1 if a new PC may pair, the Mac's id, its name
)

// Announce answers PCs that are looking for a Mac. The computer's name is not a
// secret on a local network; macOS announces it as well.
func Announce(port int, self Self, open func() bool) error {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return err
	}
	defer pc.Close()
	buf := make([]byte, 64)
	for {
		n, from, err := pc.ReadFromUDPAddrPort(buf)
		if err != nil {
			return err
		}
		if string(buf[:n]) != question {
			continue
		}
		b := append([]byte(answer), 0)
		if open() {
			b[len(answer)] = 1
		}
		b = append(append(b, self.ID[:]...), CleanName(self.Name)...)
		pc.WriteToUDPAddrPort(b, from)
	}
}

// Found is a Mac on the local network.
type Found struct {
	ID   ID
	Name string
	Open bool // accepts new PCs
	Addr string
}

// Discover asks the local network for Macs. It returns when done says a Mac is
// the one, or with everything found when the time is up.
func Discover(port int, wait time.Duration, done func(Found) bool) []Found {
	pc, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil
	}
	defer pc.Close()
	for _, ip := range broadcasts() {
		pc.WriteToUDP([]byte(question), &net.UDPAddr{IP: ip, Port: port})
	}
	pc.SetReadDeadline(time.Now().Add(wait))
	var found []Found
	seen := map[ID]bool{}
	buf := make([]byte, 512)
	for {
		n, from, err := pc.ReadFromUDPAddrPort(buf)
		if err != nil {
			return found
		}
		b, ok := strings.CutPrefix(string(buf[:n]), answer)
		if !ok || len(b) < 1+len(ID{}) {
			continue
		}
		f := Found{Open: b[0] == 1, Addr: netip.AddrPortFrom(from.Addr().Unmap(), uint16(port)).String()}
		copy(f.ID[:], b[1:])
		f.Name = CleanName(b[1+len(f.ID):])
		if seen[f.ID] {
			continue // the same Mac on a second network
		}
		seen[f.ID] = true
		found = append(found, f)
		if done(f) {
			return found
		}
	}
}

// The general broadcast address only leaves through one adapter, which on a PC
// with VPN or virtual adapters is often the wrong one, so ask on each network.
func broadcasts() []net.IP {
	list := []net.IP{net.IPv4bcast}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := n.IP.To4()
		if ip == nil || len(n.Mask) != 4 {
			continue
		}
		b := make(net.IP, 4)
		for i := range b {
			b[i] = ip[i] | ^n.Mask[i]
		}
		if ip.IsLoopback() {
			b = ip // lets both run on one computer, for testing
		}
		list = append(list, b)
	}
	return list
}

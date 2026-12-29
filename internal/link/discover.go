package link

import (
	"errors"
	"net"
	"strconv"
	"time"
)

// DefaultPort is used for TCP (the connection) and UDP (finding the Mac).
const DefaultPort = 47800

const (
	question = "SEAM?1"
	answer   = "SEAM!1"
)

// Announce answers PCs that are looking for the Mac. It reveals nothing except
// that Seam runs here; the pairing code still guards the connection.
func Announce(port int) error {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil {
		return err
	}
	defer pc.Close()
	buf := make([]byte, 64)
	for {
		n, from, err := pc.ReadFromUDP(buf)
		if err != nil {
			return err
		}
		if string(buf[:n]) == question {
			pc.WriteToUDP([]byte(answer), from)
		}
	}
}

// Discover asks the local network for the Mac and returns its host:port.
func Discover(port int, wait time.Duration) (string, error) {
	pc, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return "", err
	}
	defer pc.Close()
	for _, ip := range broadcasts() {
		pc.WriteToUDP([]byte(question), &net.UDPAddr{IP: ip, Port: port})
	}
	pc.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 64)
	for {
		n, from, err := pc.ReadFromUDP(buf)
		if err != nil {
			return "", errors.New("no Mac running Seam answered on this network")
		}
		if string(buf[:n]) == answer {
			return net.JoinHostPort(from.IP.String(), strconv.Itoa(port)), nil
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
		if !ok || n.IP.IsLoopback() {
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
		list = append(list, b)
	}
	return list
}

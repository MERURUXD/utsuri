package download

import (
	"errors"
	"net"
	"os"

	"github.com/anacrolix/missinggo/inproc"
)

// Sandboxed test runners can forbid even localhost binds. Keep both real
// uTP stacks and substitute just the datagram transport in that case.
func listenLocal(network, addr string) (net.PacketConn, error) {
	pc, err := net.ListenPacket(network, addr)
	if !errors.Is(err, os.ErrPermission) {
		return pc, err
	}
	pc, err = inproc.ListenPacket("inproc", "")
	if err != nil {
		return nil, err
	}
	return localPackets{pc}, nil
}

type localPackets struct{ net.PacketConn }

func udp(a net.Addr) net.Addr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: a.(inproc.Addr).Port}
}

func (p localPackets) LocalAddr() net.Addr { return udp(p.PacketConn.LocalAddr()) }

func (p localPackets) ReadFrom(b []byte) (int, net.Addr, error) {
	n, a, err := p.PacketConn.ReadFrom(b)
	if err != nil {
		return n, nil, err
	}
	return n, udp(a), nil
}

func (p localPackets) WriteTo(b []byte, a net.Addr) (int, error) {
	return p.PacketConn.WriteTo(b, inproc.Addr{Port: a.(*net.UDPAddr).Port})
}

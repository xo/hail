package dnstest

import (
	"context"
	"net"
	"strconv"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
)

// reserved refuses UDP on each port that TCP chose, as Windows does when the
// free ports of TCP are in a range that it reserves for UDP.
type reserved struct {
	applet.Sockets
	chosen map[string]bool
}

// Listen opens a listener, and notes the port when the system chose it.
func (r reserved) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	l, err := r.Sockets.Listen(ctx, network, address)
	if err == nil {
		if _, port, _ := net.SplitHostPort(address); port == "0" {
			_, port, _ = net.SplitHostPort(l.Addr().String())
			r.chosen[port] = true
		}
	}
	return l, err
}

// ListenPacket opens a socket of datagrams on a port that TCP did not choose.
func (r reserved) ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error) {
	if _, port, _ := net.SplitHostPort(address); r.chosen[port] {
		return nil, syscall.EACCES
	}
	return r.Sockets.ListenPacket(ctx, network, address)
}

func TestStartReservedPorts(t *testing.T) {
	sock := reserved{Sockets: applet.SystemHost().Sockets, chosen: make(map[string]bool)}
	s, err := Start(t.Context(), sock, 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.Port == 0 || sock.chosen[strconv.Itoa(s.Port)] {
		t.Errorf("the server is on port %d, which TCP chose", s.Port)
	}
}

//go:build linux && !wasip2

package applet

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPathTo opens a socket of UDP to the loopback address addr that sends to
// port.
func openPathTo(t *testing.T, addr string, port int) *PingSocket {
	t.Helper()
	s, err := systemPinger{}.OpenPath(t.Context(), PingOptions{Dst: netip.MustParseAddr(addr), Size: 128000}, port)
	if err != nil {
		if addr == "::1" {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// receive returns the next answer of s.
func receive(t *testing.T, s *PingSocket) PingAnswer {
	t.Helper()
	a, ok, err := s.Receive(t.Context(), 5*time.Second)
	if err != nil || !ok {
		t.Fatalf("no answer: %v", err)
	}
	return a
}

// listenUDP opens a socket of UDP on a free port of the address
// 127.0.0.last, and returns it with its port. The package net of TinyGo does
// not give the address of a sender.
func listenUDP(t *testing.T, last byte) (fd, port int) {
	t.Helper()
	fd, err := openSocket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	if err := unix.Bind(fd, &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, last}}); err != nil {
		t.Fatal(err)
	}
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 5}); err != nil {
		t.Fatal(err)
	}
	sa, err := unix.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	return fd, sa.(*unix.SockaddrInet4).Port
}

// TestPathLoopback sends packets to a port of this host that a program has,
// and to the next port, which is free most of the time.
func TestPathLoopback(t *testing.T) {
	c, port := listenUDP(t, 1)
	if port == 65535 {
		t.Skip("the port has no next one")
	}
	s := openPathTo(t, "127.0.0.1", port)
	if err := s.Send(0, 3, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 100)
	n, from, err := unix.Recvfrom(c, b, 0)
	if err != nil || string(b[:n]) != "hello" {
		t.Fatalf("the program got %q, %v", b[:max(n, 0)], err)
	}
	// A packet from a port that nothing went to is not an answer.
	other, _ := listenUDP(t, 2)
	if err := unix.Sendto(other, []byte("no"), 0, from); err != nil {
		t.Fatal(err)
	}
	if err := unix.Sendto(c, []byte("yes"), 0, from); err != nil {
		t.Fatal(err)
	}
	if a := receive(t, s); a.Kind != PingReply || a.Seq != 0 || string(a.Data) != "yes" || a.RTT < 0 || a.TTL < 1 {
		t.Errorf("answer = %+v", a)
	}
	if err := s.Send(1, 3, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	a := receive(t, s)
	if a.Kind != PingUnreachable || a.Type != 3 || a.Code != 3 || a.Seq != 1 || a.From != netip.MustParseAddr("127.0.0.1") || a.RTT < 0 || a.TTL < 1 {
		t.Errorf("answer = %+v", a)
	}
	if err := s.Send(uint16(65536-port), 3, nil); !errors.Is(err, unix.EINVAL) {
		t.Errorf("the port 65536 gives %v", err)
	}
}

// TestPathTooLarge sends a packet that no link takes.
func TestPathTooLarge(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "::1"} {
		t.Run(addr, func(t *testing.T) {
			s := openPathTo(t, addr, 44444)
			if err := s.Send(0, 1, make([]byte, 65535-20)); addr == "127.0.0.1" && !errors.Is(err, unix.EMSGSIZE) {
				t.Fatalf("err = %v, want EMSGSIZE", err)
			}
			if addr == "127.0.0.1" {
				// The kernel refuses it before it looks at the link.
				return
			}
			if err := s.Send(0, 1, make([]byte, 128000-48)); !errors.Is(err, unix.EMSGSIZE) {
				t.Fatalf("err = %v, want EMSGSIZE", err)
			}
			for {
				a := receive(t, s)
				if a.From.IsValid() {
					continue
				}
				if a.Kind != PingUnreachable || a.Info < 1280 || a.Info > 65536 {
					t.Errorf("answer = %+v", a)
				}
				return
			}
		})
	}
}

// TestLocalMTU reads what the kernel says about a packet that is too large.
func TestLocalMTU(t *testing.T) {
	good := make([]byte, extendedErr)
	binary.NativeEndian.PutUint32(good, uint32(unix.EMSGSIZE))
	good[4] = originLocal
	binary.NativeEndian.PutUint32(good[8:], 1500)
	if a, ok := localMTU(good); !ok || a.Info != 1500 || a.Kind != PingUnreachable || a.From.IsValid() {
		t.Errorf("localMTU = %+v, %v", a, ok)
	}
	icmp, refused := slices.Clone(good), slices.Clone(good)
	icmp[4] = originICMP
	binary.NativeEndian.PutUint32(refused, uint32(unix.ECONNREFUSED))
	for _, b := range [][]byte{nil, good[:15], icmp, refused} {
		if a, ok := localMTU(b); ok {
			t.Errorf("localMTU(%v) = %+v", b, a)
		}
	}
}

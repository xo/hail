package applet

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"
	"time"
)

// ipv4 returns the packet of IPv4 of the message msg.
func ipv4(from, to netip.Addr, ttl byte, msg []byte) []byte {
	h := make([]byte, ipv4Header, ipv4Header+len(msg))
	h[0], h[8], h[9] = 0x45, ttl, protoICMP
	binary.BigEndian.PutUint16(h[2:], uint16(ipv4Header+len(msg)))
	f, t := from.As4(), to.As4()
	copy(h[12:], f[:])
	copy(h[16:], t[:])
	return append(h, msg...)
}

// ipv6 returns the packet of IPv6 of the message msg.
func ipv6(from, to netip.Addr, hops byte, msg []byte) []byte {
	h := make([]byte, ipv6Header, ipv6Header+len(msg))
	h[0], h[6], h[7] = 0x60, protoICMPv6, hops
	binary.BigEndian.PutUint16(h[4:], uint16(len(msg)))
	f, t := from.As16(), to.As16()
	copy(h[8:], f[:])
	copy(h[24:], t[:])
	return append(h, msg...)
}

// about returns a message of the type kind and the code code with the word
// info, about the packet b.
func about(kind, code byte, info uint32, b []byte) []byte {
	m := []byte{kind, code, 0, 0}
	m = binary.BigEndian.AppendUint32(m, info)
	return append(m, b...)
}

var (
	host4   = netip.MustParseAddr("192.0.2.1")
	far4    = netip.MustParseAddr("198.51.100.7")
	router4 = netip.MustParseAddr("203.0.113.9")
	host6   = netip.MustParseAddr("2001:db8::1")
	far6    = netip.MustParseAddr("2001:db8:1::7")
)

// TestEchoRequest checks the bytes of a request, and its sum.
func TestEchoRequest(t *testing.T) {
	got := echoRequest(nil, false, 0x1234, 0x0001, []byte("abc"))
	want := []byte{8, 0, 0, 0, 0x12, 0x34, 0, 1, 'a', 'b', 'c'}
	if checksum(got) != 0 {
		t.Errorf("the sum of %x is not right", got)
	}
	got[2], got[3] = 0, 0
	if !bytes.Equal(got, want) {
		t.Errorf("request = %x, want %x", got, want)
	}
	got = echoRequest(got, true, 7, 0xffff, nil)
	if want := []byte{128, 0, 0, 0, 0, 7, 0xff, 0xff}; !bytes.Equal(got, want) {
		t.Errorf("request of IPv6 = %x, want %x", got, want)
	}
}

// TestChecksum checks the example of RFC 1071.
func TestChecksum(t *testing.T) {
	if got := checksum([]byte{0x00, 0x01, 0xf2, 0x03, 0xf4, 0xf5, 0xf6, 0xf7}); got != 0x220d {
		t.Errorf("checksum = %#x, want 0x220d", got)
	}
}

// TestReadICMP checks each kind of answer, and the messages that are no
// answer.
func TestReadICMP(t *testing.T) {
	const id = 0x4242
	req4 := ipv4(host4, far4, 1, echoRequest(nil, false, id, 5, make([]byte, 56)))
	req6 := ipv6(host6, far6, 1, echoRequest(nil, true, id, 6, make([]byte, 56)))
	reply4 := echoRequest(nil, false, id, 5, []byte("data"))
	reply4[0] = icmp4Reply
	reply6 := echoRequest(nil, true, id, 6, []byte("data"))
	reply6[0] = icmp6Reply
	other := ipv4(host4, far4, 1, echoRequest(nil, false, 1, 5, nil))
	nextHop := router4.As4()
	tests := []struct {
		name string
		msg  []byte
		v6   bool
		want PingAnswer
		ok   bool
	}{
		{"reply", reply4, false, PingAnswer{Kind: PingReply, Seq: 5}, true},
		{"reply of IPv6", reply6, true, PingAnswer{Kind: PingReply, Seq: 6, Type: 129}, true},
		{"exceeded", about(11, 0, 0, req4), false, PingAnswer{Kind: PingExceeded, Seq: 5, Type: 11}, true},
		{"only the header", about(11, 0, 0, req4[:28]), false, PingAnswer{Kind: PingExceeded, Seq: 5, Type: 11}, true},
		{"unreachable", about(3, 1, 0, req4), false, PingAnswer{Kind: PingUnreachable, Seq: 5, Type: 3, Code: 1}, true},
		{"too large", about(3, 4, 1400, req4), false, PingAnswer{Kind: PingUnreachable, Seq: 5, Type: 3, Code: 4, Info: 1400}, true},
		{"redirect", about(5, 1, binary.BigEndian.Uint32(nextHop[:]), req4), false, PingAnswer{Kind: PingOther, Seq: 5, Type: 5, Code: 1, NextHop: router4}, true},
		{"wrong field", about(12, 0, 20<<24, req4), false, PingAnswer{Kind: PingOther, Seq: 5, Type: 12, Info: 20}, true},
		{"exceeded of IPv6", about(3, 0, 0, req6), true, PingAnswer{Kind: PingExceeded, Seq: 6, Type: 3}, true},
		{"too large of IPv6", about(2, 0, 1280, req6), true, PingAnswer{Kind: PingUnreachable, Seq: 6, Type: 2, Info: 1280}, true},
		{"unreachable of IPv6", about(1, 4, 0, req6), true, PingAnswer{Kind: PingUnreachable, Seq: 6, Type: 1, Code: 4}, true},

		{"the request itself", echoRequest(nil, false, id, 5, nil), false, PingAnswer{}, false},
		{"another program", about(11, 0, 0, other), false, PingAnswer{}, false},
		{"cut header", about(11, 0, 0, req4[:27]), false, PingAnswer{}, false},
		{"cut header of IPv6", about(3, 0, 0, req6[:47]), true, PingAnswer{}, false},
		{"empty", nil, false, PingAnswer{}, false},
		{"router advertisement", about(134, 0, 0, nil), true, PingAnswer{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := readICMP(tt.msg, tt.v6, id)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if !ok {
				return
			}
			if got.Kind == PingReply && string(got.Data) != "data" {
				t.Errorf("data = %q", got.Data)
			}
			if got.Kind != tt.want.Kind || got.Seq != tt.want.Seq || got.Type != tt.want.Type || got.Code != tt.want.Code ||
				got.Info != tt.want.Info || got.NextHop != tt.want.NextHop {
				t.Errorf("answer = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestCutIPv4 checks a header with options, and headers that are wrong.
func TestCutIPv4(t *testing.T) {
	b := ipv4(host4, far4, 63, []byte("12345678"))
	msg, from, ttl, ok := cutIPv4(b)
	if !ok || string(msg) != "12345678" || from != host4 || ttl != 63 {
		t.Errorf("cutIPv4 = %q, %v, %d, %v", msg, from, ttl, ok)
	}
	opts := append(append([]byte(nil), b[:ipv4Header]...), 1, 1, 1, 0, 'x')
	opts[0] = 0x46
	if msg, _, _, ok := cutIPv4(opts); !ok || string(msg) != "x" {
		t.Errorf("with options, cutIPv4 = %q, %v", msg, ok)
	}
	for _, bad := range [][]byte{nil, b[:19], {0x4f}, append([]byte{0x41}, b[1:]...), append([]byte{0x4f}, b[1:]...), append([]byte{0x65}, b[1:]...)} {
		if _, _, _, ok := cutIPv4(bad); ok {
			t.Errorf("cutIPv4 takes %x", bad)
		}
	}
}

// TestSentTimes checks the time of an answer, with the time of the kernel
// and without it.
func TestSentTimes(t *testing.T) {
	at := time.Now()
	s := sentTimes{3: at}
	now := at.Add(10 * time.Millisecond)
	for _, tt := range []struct {
		name   string
		seq    uint16
		kernel time.Time
		want   time.Duration
	}{
		{"own clock", 3, time.Time{}, 10 * time.Millisecond},
		{"clock of the kernel", 3, at.Add(4 * time.Millisecond), 4 * time.Millisecond},
		{"the clock went back", 3, at.Add(-time.Hour), 10 * time.Millisecond},
		{"the clock went on", 3, at.Add(time.Hour), 10 * time.Millisecond},
		{"unknown request", 4, time.Time{}, -1},
	} {
		if got := s.rtt(tt.seq, now, tt.kernel); got != tt.want {
			t.Errorf("%s: rtt = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// FuzzReadICMP reads random messages, which must not make the reader panic.
func FuzzReadICMP(f *testing.F) {
	f.Add(about(11, 0, 0, ipv4(host4, far4, 1, echoRequest(nil, false, 1, 5, nil))), false)
	f.Add(about(3, 0, 0, ipv6(host6, far6, 1, echoRequest(nil, true, 1, 5, nil))), true)
	f.Fuzz(func(t *testing.T, b []byte, v6 bool) {
		if a, ok := readICMP(b, v6, 1); ok && a.Kind == 0 {
			t.Errorf("an answer with no kind: %+v", a)
		}
		_, _, _, _ = cutIPv4(b)
	})
}

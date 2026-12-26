package applet

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// openLoopback opens a socket of ICMP to the loopback address of IPv4 or
// IPv6. It skips the test where the system gives this user none.
func openLoopback(t *testing.T, addr string) *PingSocket {
	t.Helper()
	s, err := SystemHost().Pinger.OpenPing(t.Context(), PingOptions{Dst: netip.MustParseAddr(addr), Size: 56})
	var se *os.SyscallError
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		t.Skipf("no socket of ICMP on %s", runtime.GOOS)
	case errors.As(err, &se) && (se.Syscall == "socket" || se.Syscall == "connect"):
		t.Skipf("the system gives no socket of ICMP to %s: %v", addr, err)
	case err != nil:
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// TestPingLoopback sends requests to this host and reads the replies.
func TestPingLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "::1"} {
		t.Run(addr, func(t *testing.T) {
			s := openLoopback(t, addr)
			if s.Local != netip.MustParseAddr(addr) {
				t.Errorf("local address = %v, want %s", s.Local, addr)
			}
			for seq := uint16(1); seq <= 3; seq++ {
				if err := s.Send(seq, 0, []byte("hello")); err != nil {
					t.Fatal(err)
				}
				a, ok, err := s.Receive(t.Context(), 5*time.Second)
				if err != nil || !ok {
					t.Fatalf("no answer to %d: %v", seq, err)
				}
				if a.Kind != PingReply || a.Seq != seq || a.From.WithZone("") != netip.MustParseAddr(addr) || string(a.Data) != "hello" {
					t.Errorf("answer = %+v", a)
				}
				if a.RTT < 0 || a.RTT > 5*time.Second {
					t.Errorf("RTT = %v", a.RTT)
				}
				if a.TTL < 1 && !(runtime.GOOS == "windows" && addr == "::1") {
					t.Errorf("TTL = %d", a.TTL)
				}
			}
		})
	}
}

// TestPingWait checks the ends of a wait: its time, the end of the context
// before it, and the end of the context during it.
func TestPingWait(t *testing.T) {
	s := openLoopback(t, "127.0.0.1")
	start := time.Now()
	if _, ok, err := s.Receive(t.Context(), 20*time.Millisecond); ok || err != nil {
		t.Errorf("Receive = %v, %v, want no answer", ok, err)
	}
	if d := time.Since(start); d < 20*time.Millisecond || d > 5*time.Second {
		t.Errorf("Receive waited %v", d)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, ok, err := s.Receive(ctx, -1); ok || !errors.Is(err, context.Canceled) {
		t.Errorf("Receive = %v, %v, want the end of the context", ok, err)
	}
	if _, _, err := s.Receive(ctx, -1); !errors.Is(err, context.Canceled) {
		t.Errorf("Receive = %v, want the end of the context", err)
	}
	// The socket still works after both.
	if err := s.Send(9, 0, nil); err != nil {
		t.Fatal(err)
	}
	if a, ok, err := s.Receive(t.Context(), 5*time.Second); err != nil || !ok || a.Seq != 9 {
		t.Errorf("Receive = %+v, %v, %v", a, ok, err)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("the second Close: %v", err)
	}
}

// TestPingBadSource checks the error of an address that is not of this
// host.
func TestPingBadSource(t *testing.T) {
	_, err := SystemHost().Pinger.OpenPing(t.Context(), PingOptions{
		Dst: netip.MustParseAddr("127.0.0.1"), Source: netip.MustParseAddr("192.0.2.1"),
	})
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("no socket of ICMP")
	}
	var se *os.SyscallError
	if !errors.As(err, &se) || se.Syscall != "bind" {
		t.Errorf("err = %v, want an error of bind", err)
	}
}

// TestSafeName checks the names that come from the network.
func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"router.example": "router.example",
		"a\x1b[2Jb":      `a\033[2Jb`,
		"a b":            `a\040b`,
		"é":              `\303\251`,
		"":               "",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
}

// manyTexts is a resolver with long records TXT.
type manyTexts struct{ Resolver }

func (manyTexts) LookupTXT(_ context.Context, name string) ([]string, error) {
	texts := slices.Repeat([]string{"a b\x1b" + strings.Repeat("x", 5000)}, 100)
	return texts, nil
}

// TestLookupTXT checks the limits of the records TXT, which come from the
// network, and the error of a host that reads none.
func TestLookupTXT(t *testing.T) {
	inv := &Invocation{Host: Host{Resolver: manyTexts{}}}
	texts, err := inv.LookupTXT(t.Context(), "a.example.")
	if err != nil || len(texts) != maxTXT || texts[0] != `a b\033`+strings.Repeat("x", maxTXTSize-4) {
		t.Errorf("LookupTXT gives %d texts and %v, the first with %d bytes", len(texts), err, len(texts[0]))
	}
	inv.Host.Resolver = noSockets{}
	if _, err := inv.LookupTXT(t.Context(), "a.example."); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

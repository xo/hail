//go:build !wasip1 && !wasip2 && !js

package applet

import (
	"testing"
	"time"
)

// TestSocketWriteToClosedPeer checks that a write to a peer that is gone
// gives an error. Under TinyGo it ended the process with SIGPIPE before.
func TestSocketWriteToClosedPeer(t *testing.T) {
	sockets := SystemHost().Sockets
	l, err := sockets.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	dialed := Go(func() {
		c, err := sockets.Dial(t.Context(), "tcp4", "", l.Addr().String(), 5*time.Second)
		if err != nil {
			t.Error(err)
			// The accept below must not wait for ever.
			_ = l.Close()
			return
		}
		_ = c.Close()
	})
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	dialed.Wait()
	// The first write can succeed, because the peer answers it with a
	// reset.
	for range 100 {
		if _, err = c.Write([]byte("data")); err != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("no write gave an error")
}

// TestNetworkWriteToClosedPeer checks the same for a socket of the part
// Network, which logger uses.
func TestNetworkWriteToClosedPeer(t *testing.T) {
	host := SystemHost()
	name := t.TempDir() + "/s"
	l, err := host.Sockets.Listen(t.Context(), "unix", name)
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	c, err := host.Net.Dial(t.Context(), "unix", name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = peer.Close()
	for range 100 {
		if _, err = c.Write([]byte("data")); err != nil {
			return
		}
	}
	t.Error("no write gave an error")
}

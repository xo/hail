//go:build !tinygo && !js && !wasip1

package applet

import (
	"net"
	"strings"
	"testing"
	"time"
)

// TestDialRefusedUDP checks that a socket of datagrams reports a port that no
// program reads, on every system, and does not wait for an answer.
func TestDialRefusedUDP(t *testing.T) {
	l, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.LocalAddr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := systemSockets{}.Dial(t.Context(), "udp4", "", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	_, err = c.Read(make([]byte, 16))
	if err == nil || !strings.EqualFold(ErrorText(err), "connection refused") {
		t.Errorf("Read = %v, want a refused connection", err)
	}
}

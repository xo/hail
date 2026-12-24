// Package sshpipe holds what the applets ssh and sshd share to forward
// connections: the messages of RFC 4254 that open a forwarded channel, and
// the copy between a channel and a connection.
package sshpipe

import (
	"io"
	"net"
	"strconv"

	"github.com/xo/hail/applet"
	"golang.org/x/crypto/ssh"
)

// The names of the channels and the requests of a forwarding.
const (
	DirectTCP       = "direct-tcpip"
	ForwardedTCP    = "forwarded-tcpip"
	ForwardTCP      = "tcpip-forward"
	CancelTCP       = "cancel-tcpip-forward"
	DirectUnix      = "direct-streamlocal@openssh.com"
	ForwardedUnix   = "forwarded-streamlocal@openssh.com"
	ForwardUnix     = "streamlocal-forward@openssh.com"
	CancelUnix      = "cancel-streamlocal-forward@openssh.com"
	Agent           = "auth-agent@openssh.com"
	AgentRequest    = "auth-agent-req@openssh.com"
	KeepAlive       = "keepalive@openssh.com"
	NoMoreSessions  = "no-more-sessions@openssh.com"
	EndOfWrite      = "eow@openssh.com"
	copyBufferBytes = 32 * 1024
)

// OpenTCP is the message that opens a channel of the kind DirectTCP or
// ForwardedTCP.
type OpenTCP struct {
	Host       string
	Port       uint32
	OriginHost string
	OriginPort uint32
}

// ListenTCP is the message of the requests ForwardTCP and CancelTCP.
type ListenTCP struct {
	Host string
	Port uint32
}

// ListenedTCP is the answer to ForwardTCP with the port 0.
type ListenedTCP struct {
	Port uint32
}

// OpenUnix is the message that opens a channel of the kind DirectUnix.
type OpenUnix struct {
	Path string
	// Reserved0 and Reserved1 are not used.
	Reserved0 string
	Reserved1 uint32
}

// OpenedUnix is the message that opens a channel of the kind ForwardedUnix.
type OpenedUnix struct {
	Path     string
	Reserved string
}

// ListenUnix is the message of the requests ForwardUnix and CancelUnix.
type ListenUnix struct {
	Path string
}

// Origin returns the host and the port of the address a, for the origin of
// a channel.
func Origin(a net.Addr) (string, uint32) {
	if a == nil {
		return "127.0.0.1", 0
	}
	host, port, err := net.SplitHostPort(a.String())
	if err != nil {
		return "127.0.0.1", 0
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return host, 0
	}
	return host, uint32(n)
}

// closeWriter is a stream that can end its output and go on reading.
type closeWriter interface {
	CloseWrite() error
}

// Join copies a to b and b to a until both directions end, and then closes
// both. The end of the input of one side ends the output of the other. An
// error of a write ends both directions, because no reader is left.
func Join(a, b io.ReadWriteCloser) {
	one := func(dst, src io.ReadWriteCloser) {
		buf := make([]byte, copyBufferBytes)
		_, err := io.CopyBuffer(struct{ io.Writer }{dst}, struct{ io.Reader }{src}, buf)
		if cw, ok := dst.(closeWriter); err == nil && ok && cw.CloseWrite() == nil {
			return
		}
		_ = a.Close()
		_ = b.Close()
	}
	t := applet.Go(func() { one(a, b) })
	one(b, a)
	_ = t.Wait()
	_ = a.Close()
	_ = b.Close()
}

// Refuse refuses each request of reqs until the channel closes, for a
// channel that takes no request.
func Refuse(reqs <-chan *ssh.Request) *applet.Task {
	return applet.Go(func() { ssh.DiscardRequests(reqs) })
}

//go:build !tinygo && !js && !wasip1

package dnstest

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Canned is a part Sockets in memory. Each packet or message that a client
// sends gets the answers of Answer. When there are no more answers, a read
// ends with a timeout at once.
type Canned struct {
	Answer func(q []byte) [][]byte
	// Dials holds the network and the address of each connection.
	Dials []string
}

// Dial returns a connection to the answers.
func (c *Canned) Dial(_ context.Context, network, _, address string, _ time.Duration) (net.Conn, error) {
	c.Dials = append(c.Dials, network+" "+address)
	return &cannedConn{c: c, stream: strings.HasPrefix(network, "tcp")}, nil
}

// Listen fails.
func (c *Canned) Listen(context.Context, string, string) (net.Listener, error) {
	return nil, errors.ErrUnsupported
}

// ListenPacket fails.
func (c *Canned) ListenPacket(context.Context, string, string) (net.PacketConn, error) {
	return nil, errors.ErrUnsupported
}

// cannedConn is a connection of [Canned].
type cannedConn struct {
	net.Conn
	c      *Canned
	stream bool
	buf    bytes.Buffer
	in     [][]byte
}

func (c *cannedConn) Write(b []byte) (int, error) {
	if c.stream {
		if len(b) < 2 {
			return 0, io.ErrShortWrite
		}
		for _, a := range c.c.Answer(b[2:]) {
			c.buf.Write(binary.BigEndian.AppendUint16(nil, uint16(len(a))))
			c.buf.Write(a)
		}
		return len(b), nil
	}
	c.in = append(c.in, c.c.Answer(b)...)
	return len(b), nil
}

func (c *cannedConn) Read(b []byte) (int, error) {
	switch {
	case c.stream && c.buf.Len() > 0:
		return c.buf.Read(b)
	case !c.stream && len(c.in) > 0:
		n := copy(b, c.in[0])
		c.in = c.in[1:]
		return n, nil
	}
	return 0, os.ErrDeadlineExceeded
}

func (c *cannedConn) Close() error                     { return nil }
func (c *cannedConn) SetDeadline(time.Time) error      { return nil }
func (c *cannedConn) SetReadDeadline(time.Time) error  { return nil }
func (c *cannedConn) SetWriteDeadline(time.Time) error { return nil }

// Run runs the applet cmd on the sockets sock with an empty file system, and
// returns its output, its messages and its status.
func Run(ctx context.Context, cmd *applet.Command, sock applet.Sockets, stdin string, args ...string) (stdout, stderr string, status int) {
	var o, e bytes.Buffer
	host := applet.SystemHost()
	host.Sockets, host.Resolver, host.NameServers = sock, resolver{}, nil
	res := cmd.Run(ctx, &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(stdin), Stdout: &o, Stderr: &e,
		FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"TZ=UTC"}, Host: host, Applet: cmd.Name,
	})
	return o.String(), e.String(), res.Status
}

// Fuzz runs cmd with the arguments that args gives for a number, against a
// server that sends the bytes of the fuzzer behind the header of a right
// answer (D55). The output must hold no control character, and stay in
// proportion to the answer.
func Fuzz(f *testing.F, cmd *applet.Command, lines []string) {
	s, err := New()
	if err != nil {
		f.Fatal(err)
	}
	for i := range lines {
		for _, name := range []string{"ede.odd.test.", "names.odd.test.", "example.test.", "soa.types.test."} {
			q := query(name)
			for _, a := range s.Answer(q) {
				f.Add(uint8(i), a[2:])
			}
		}
	}
	f.Fuzz(func(t *testing.T, i uint8, data []byte) {
		if len(data) > 4096 {
			return
		}
		args, err := applet.ShellWords(lines[int(i)%len(lines)])
		if err != nil {
			t.Fatal(err)
		}
		runs := 0
		sock := &Canned{Answer: func(q []byte) [][]byte {
			// A run that never ends fails here, and not at the limit of the
			// memory.
			if runs++; runs > 500 {
				t.Fatal("more than 500 queries")
			}
			return [][]byte{append(bytes.Clone(q[:2]), data...)}
		}}
		stdout, stderr, _ := Run(t.Context(), cmd, sock, "", args...)
		for _, s := range []string{stdout, stderr} {
			if i := strings.IndexFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && (r < ' ' || r > '~') }); i >= 0 {
				t.Fatalf("the output holds %q: %q", s[i], s)
			}
			if len(s) > 4<<20 {
				t.Fatalf("%d bytes of output for %d bytes", len(s), len(data))
			}
		}
	})
}

// query returns a query for the type A at name, which is absolute.
func query(name string) []byte {
	b := []byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for l := range strings.SplitSeq(strings.TrimSuffix(name, "."), ".") {
		b = append(append(b, byte(len(l))), l...)
	}
	return append(b, 0, 0, 1, 0, 1)
}

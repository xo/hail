//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// Transport is a way to send a message.
type Transport int

// The transports.
const (
	UDP Transport = iota
	TCP
	TLS
	HTTPS
	HTTP
)

// String returns the name of the transport as dig writes it.
func (t Transport) String() string {
	return [...]string{"UDP", "TCP", "TLS", "HTTPS", "HTTP"}[t]
}

// ErrTimeout is the error of an answer that did not come in time.
var ErrTimeout = errors.New("timed out")

// maxMessage is the length of the longest message.
const maxMessage = 65535

// RandomID returns an ID for a message, from the secure source of the system.
func RandomID() uint16 {
	return binary.BigEndian.Uint16(Random(2))
}

// Random returns n bytes from the secure source of the system.
func Random(n int) []byte {
	b := make([]byte, n)
	// Read never returns an error.
	_, _ = rand.Read(b)
	return b
}

// Client opens connections to servers through the host.
type Client struct {
	Inv *applet.Invocation
	// Source is the address and the port to send from. Each can be zero.
	Source netip.AddrPort
	// Verify asks for a check of the certificate of the server.
	Verify bool
	// Roots holds the authorities in PEM, or nil for those of the system.
	Roots []byte
	// Hostname is the name that the certificate must hold, or "" for the
	// address of the server.
	Hostname string
	// Path is the path of the URL of HTTP, and Get asks for GET in place of
	// POST.
	Path string
	Get  bool
}

// Conn is a connection to one server.
type Conn struct {
	// To is the server.
	To netip.AddrPort

	c   *Client
	nc  net.Conn
	r   *bufio.Reader
	via Transport
	udp []byte
}

// Dial connects to the server to in at most the time d.
func (c *Client) Dial(ctx context.Context, to netip.AddrPort, via Transport, d time.Duration) (*Conn, error) {
	network := "tcp"
	if via == UDP {
		network = "udp"
	}
	network += "4"
	if to.Addr().Is6() {
		network = network[:3] + "6"
	}
	local := ""
	if c.Source.IsValid() {
		local = c.Source.String()
	}
	nc, err := c.Inv.SocketsOf().Dial(ctx, network, local, to.String(), d)
	if err != nil {
		return nil, timeoutError(ctx, err)
	}
	if via == TLS || via == HTTPS {
		if nc, err = c.startTLS(ctx, nc, to, d); err != nil {
			return nil, timeoutError(ctx, err)
		}
	}
	conn := &Conn{To: to, c: c, nc: nc, via: via}
	if via == UDP {
		conn.udp = make([]byte, maxMessage)
	} else {
		conn.r = bufio.NewReader(nc)
	}
	return conn, nil
}

// startTLS starts TLS on nc, and closes nc when that fails.
func (c *Client) startTLS(ctx context.Context, nc net.Conn, to netip.AddrPort, d time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	name := c.Hostname
	if name == "" {
		name = to.Addr().String()
	}
	tc, problems, err := c.Inv.TLSClient(ctx, nc, applet.TLSOptions{ServerName: name, Roots: c.Roots})
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	if c.Verify && len(problems) > 0 {
		_ = tc.Close()
		return nil, &CertError{problems[0]}
	}
	return tc, nil
}

// CertError is the error of a certificate that the client does not trust.
type CertError struct {
	Problem applet.CertProblem
}

// Error returns the text of the fault, as OpenSSL writes it for dig.
func (e *CertError) Error() string {
	switch e.Problem {
	case applet.CertUnknownIssuer:
		return "unable to get local issuer certificate"
	case applet.CertExpired:
		return "certificate has expired"
	case applet.CertNotYetValid:
		return "certificate is not yet valid"
	case applet.CertHostname:
		return "hostname mismatch"
	}
	return "the certificate is not valid"
}

// Close closes the connection.
func (c *Conn) Close() error {
	return c.nc.Close()
}

// Send sends the message b, in at most the time d.
func (c *Conn) Send(ctx context.Context, b []byte, d time.Duration) error {
	if len(b) > maxMessage {
		return fmt.Errorf("a message of %d bytes: %w", len(b), ErrFormat)
	}
	if err := c.nc.SetWriteDeadline(c.c.Inv.Now().Add(d)); err != nil {
		return err
	}
	switch c.via {
	case TCP, TLS:
		b = append(binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(b)), uint16(len(b))), b...)
	case HTTPS, HTTP:
		b = c.request(b)
	}
	_, err := c.nc.Write(b)
	return timeoutError(ctx, err)
}

// request returns the request of HTTP with the message b, as RFC 8484 says.
func (c *Conn) request(b []byte) []byte {
	host := c.c.Hostname
	if host == "" {
		host = c.To.Addr().String()
	}
	std := uint16(443)
	if c.via == HTTP {
		std = 80
	}
	switch {
	case c.To.Port() != std:
		host = net.JoinHostPort(host, strconv.Itoa(int(c.To.Port())))
	case strings.Contains(host, ":"):
		host = "[" + host + "]"
	}
	const fields = "Host: %s\r\nAccept: application/dns-message\r\nUser-Agent: hail\r\n"
	var r bytes.Buffer
	if c.c.Get {
		sep := "?"
		if strings.Contains(c.c.Path, "?") {
			sep = "&"
		}
		fmt.Fprintf(&r, "GET %s%sdns=%s HTTP/1.1\r\n"+fields+"\r\n",
			c.c.Path, sep, base64.RawURLEncoding.EncodeToString(b), host)
		return r.Bytes()
	}
	fmt.Fprintf(&r, "POST %s HTTP/1.1\r\n"+fields+
		"Content-Type: application/dns-message\r\nContent-Length: %d\r\n\r\n", c.c.Path, host, len(b))
	r.Write(b)
	return r.Bytes()
}

// Receive returns the next message from the server, in at most the time d.
// The socket of UDP is connected, so the system drops a packet of another
// address. The caller checks the ID and the question.
func (c *Conn) Receive(ctx context.Context, d time.Duration) ([]byte, error) {
	if d <= 0 {
		return nil, ErrTimeout
	}
	if err := c.nc.SetReadDeadline(c.c.Inv.Now().Add(d)); err != nil {
		return nil, err
	}
	switch c.via {
	case UDP:
		n, err := c.nc.Read(c.udp)
		if err != nil {
			return nil, timeoutError(ctx, err)
		}
		return bytes.Clone(c.udp[:n]), nil
	case HTTPS, HTTP:
		b, err := c.response()
		return b, timeoutError(ctx, err)
	}
	var size [2]byte
	if _, err := io.ReadFull(c.r, size[:]); err != nil {
		return nil, timeoutError(ctx, err)
	}
	b := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(c.r, b); err != nil {
		return nil, timeoutError(ctx, err)
	}
	return b, nil
}

// errHTTP is the error of an answer of HTTP without a message.
var errHTTP = errors.New("failure")

// maxHeader bounds the header of a response of HTTP.
const maxHeader = 64 << 10

// response reads a response of HTTP and returns its message.
func (c *Conn) response() ([]byte, error) {
	lim := &io.LimitedReader{R: c.r, N: maxHeader + 2*maxMessage}
	res, err := http.ReadResponse(bufio.NewReader(lim), nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: the status %d of HTTP", errHTTP, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxMessage+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxMessage {
		return nil, fmt.Errorf("a message of more than %d bytes: %w", maxMessage, ErrFormat)
	}
	return b, nil
}

// timeoutError returns err, or ErrTimeout when err says that the time is
// over, or the error of ctx when ctx ended.
func timeoutError(ctx context.Context, err error) error {
	var ne net.Error
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded),
		errors.As(err, &ne) && ne.Timeout():
		return ErrTimeout
	}
	return err
}

// Reason returns the text that BIND has for the fault err of a connection.
func Reason(err error) string {
	switch {
	case errors.Is(err, ErrTimeout):
		return ErrTimeout.Error()
	case errors.Is(err, errHTTP):
		return errHTTP.Error()
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "end of file"
	}
	s := strings.ToLower(applet.ErrorText(err))
	switch s {
	case "no route to host":
		return "host unreachable"
	case "network is unreachable":
		return "network unreachable"
	case "cannot assign requested address":
		return "address not available"
	case "connection timed out":
		return ErrTimeout.Error()
	case "connection reset by peer":
		return "connection reset"
	}
	return s
}

// Fault is a reason not to take a message as the answer to a query.
type Fault int

// The faults of [Check].
const (
	NoFault Fault = iota
	// ShortMessage is a message without a whole header.
	ShortMessage
	// OtherID is a message with another ID.
	OtherID
	// OtherQuestion is a message with another question.
	OtherQuestion
)

// Check says whether the message m, which can be nil, answers the query q. A
// message without a question passes, because a server that cannot read a query
// sends one.
func Check(q *Query, m *Message) Fault {
	switch {
	case m == nil:
		return ShortMessage
	case m.ID != q.ID:
		return OtherID
	case q.Question == nil || len(m.Question) == 0:
		return NoFault
	}
	for _, g := range m.Question {
		if g.Type != q.Question.Type || g.Class != q.Question.Class || !g.Name.Equal(q.Question.Name) {
			return OtherQuestion
		}
	}
	return NoFault
}

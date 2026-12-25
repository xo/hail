//go:build tinygo || js

package applet

import (
	"context"
	"fmt"
	"net"
)

// TLSClient fails. The package crypto/tls of TinyGo leaves TLS to the
// device of the network of a board, and on a host it sends the data as it
// is, without TLS. A browser speaks TLS itself, and gives a program no
// connection to start it on (D80).
func (inv *Invocation) TLSClient(context.Context, net.Conn, TLSOptions) (net.Conn, []CertProblem, error) {
	return nil, nil, fmt.Errorf("tls: %w", unsupported)
}

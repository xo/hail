//go:build !tinygo

package applet

import (
	"context"
	"io"
	"net"
)

// systemNetwork is the part Network of the system.
type systemNetwork struct{}

// Dial connects with net.Dialer.
func (systemNetwork) Dial(ctx context.Context, network, address string) (io.WriteCloser, error) {
	var d net.Dialer
	return d.DialContext(ctx, network, address)
}

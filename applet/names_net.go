//go:build !tinygo && !js

package applet

import (
	"context"
	"net"
	"strings"
)

// LookupAddr asks the resolver of Go.
func (systemSockets) LookupAddr(ctx context.Context, addr string) (string, error) {
	names, err := net.DefaultResolver.LookupAddr(ctx, addr)
	if len(names) == 0 {
		if err == nil {
			err = &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
		}
		return "", err
	}
	return strings.TrimSuffix(names[0], "."), nil
}

// LookupCNAME asks the resolver of Go.
func (systemSockets) LookupCNAME(ctx context.Context, host string) (string, error) {
	name, err := net.DefaultResolver.LookupCNAME(ctx, host)
	return strings.TrimSuffix(name, "."), err
}

// LookupTXT asks the resolver of Go.
func (systemSockets) LookupTXT(ctx context.Context, name string) ([]string, error) {
	return net.DefaultResolver.LookupTXT(ctx, name)
}

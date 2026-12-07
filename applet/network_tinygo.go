//go:build (tinygo && !linux) || wasip2

package applet

import (
	"context"
	"fmt"
	"io"
)

// systemNetwork is the part Network under TinyGo, whose package net does
// not reach the sockets of the system.
type systemNetwork struct{}

// Dial fails.
func (systemNetwork) Dial(context.Context, string, string) (io.WriteCloser, error) {
	return nil, fmt.Errorf("dial: %w", unsupported)
}

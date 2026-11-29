//go:build (tinygo && !linux) || wasip1 || js

package proc

import (
	"errors"
	"testing"
)

func TestNotSupported(t *testing.T) {
	_, err := Start("/bin/sh", []string{"sh", "-c", "true"}, nil)
	if !errors.Is(err, ErrNotSupported) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Start = %v, want ErrNotSupported", err)
	}
}

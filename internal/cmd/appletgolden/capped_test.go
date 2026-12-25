package main

import (
	"io"
	"strings"
	"testing"
)

// TestCappedCopy copies more than the limit into a capped buffer, as os/exec
// copies the output of a program.
func TestCappedCopy(t *testing.T) {
	c := &capped{limit: 10}
	n, err := io.Copy(c, struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 100))})
	if n != 100 || err != nil {
		t.Errorf("Copy = %d, %v, want 100 bytes and no error", n, err)
	}
	if c.Len() != 10 || !c.over {
		t.Errorf("the buffer holds %d bytes and over is %t, want 10 and true", c.Len(), c.over)
	}
}

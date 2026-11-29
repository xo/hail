package main

import (
	"testing"
	"time"
)

// TestHostedInterruptNewLine checks that the next prompt starts on a line
// of its own after Ctrl-C stops a command, as in bash. Without the new
// line, rline drew the prompt after "^C" and then put the cursor where a
// prompt at the left edge ends, over the end of the prompt.
func TestHostedInterruptNewLine(t *testing.T) {
	h := startHosted(t)
	at := h.waitFor(0, "$ ")
	h.c.Input([]byte("while :; do :; done\r"))
	time.Sleep(100 * time.Millisecond)
	h.c.Input([]byte{0x03})
	at = h.waitFor(at, "^C\r\n")
	h.waitFor(at, "$ ")
	h.c.Close()
	h.wait()
}

package hyperlink

import "testing"

// TestFile checks that no byte of a name ends the link.
func TestFile(t *testing.T) {
	const want = "\x1b]8;;file://a-host/tmp/x%1B%5C%20%C3%A9%25_~.b\x1b\\"
	if got := File("a-host", "/tmp/x\x1b\\ é%_~.b"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

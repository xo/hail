package parallel

import "testing"

// TestSplitCRLF checks the quotes between a carriage return and a newline.
func TestSplitCRLF(t *testing.T) {
	const in = "a\r\nb\r\n\rc\n"
	if got, want := splitCRLF(in, "windows"), "a\r''\nb\r''\n\rc\n"; got != want {
		t.Errorf("windows: got %q, want %q", got, want)
	}
	if got := splitCRLF(in, "linux"); got != in {
		t.Errorf("linux: got %q", got)
	}
}

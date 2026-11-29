package syntax

import "testing"

// TestEscapes tests the escapes of ANSI-C quotes and of echo -e.
func TestEscapes(t *testing.T) {
	for in, want := range map[string]string{
		`a\tb`:      "a\tb",
		`\101\x41`:  "AA",
		`\cA`:       "\x01",
		`\u00e9`:    "é",
		`\'`:        "'",
		`\q`:        `\q`,
		`a\0b`:      "a",
		`\e[0m`:     "\x1b[0m",
		`trailing\`: `trailing\`,
	} {
		if got := ANSIC(in); got != want {
			t.Errorf("ANSIC(%q) = %q, want %q", in, got, want)
		}
	}
	got, stop := EchoEscapes(`\101|\0101|a\cb`)
	if got != `\101|A|a` || !stop {
		t.Errorf("EchoEscapes = %q, %v", got, stop)
	}
}
